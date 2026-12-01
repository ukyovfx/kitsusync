package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"app/src/api/discord"
	"app/src/api/kitsu"
	"app/src/model"
	"app/src/setup"
)

// Discord interaction types and response types used by the handoff reply
// endpoint. See the Discord developer docs for the full tables.
const (
	interactionTypePing             = 1
	interactionTypeMessageComponent = 3

	interactionResponsePong           = 1
	interactionResponseMessage        = 4
	interactionResponseDeferredUpdate = 6
	interactionResponseUpdateMessage  = 7

	interactionEphemeralFlag = 64

	// handoffReplierMarkerPrefix starts the attribution line of a
	// ghostwritten reply comment, mirroring the kitsusync-submitter marker
	// the Web Publisher writes into its comments (see forum/planner.go).
	// Zou records the bot account as the comment's author, so the human who
	// actually answered is named on this line instead.
	handoffReplierMarkerPrefix = "kitsusync-replier:"
)

// discordInteraction is the subset of Discord's interaction callback body
// the handoff reply flow reads.
type discordInteraction struct {
	ID            string `json:"id"`
	ApplicationID string `json:"application_id"`
	// Token authorizes follow-up webhook calls for this one interaction.
	// It is a credential: never log it.
	Token     string `json:"token"`
	Type      int    `json:"type"`
	GuildID   string `json:"guild_id"`
	ChannelID string `json:"channel_id"`
	Data      *struct {
		CustomID string `json:"custom_id"`
	} `json:"data"`
	Member *struct {
		User discordInteractionUser `json:"user"`
	} `json:"member"`
	User    *discordInteractionUser `json:"user"`
	Message *struct {
		Content    string              `json:"content"`
		Embeds     []discord.Embed     `json:"embeds"`
		Components []discord.ActionRow `json:"components"`
	} `json:"message"`
}

type discordInteractionUser struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name"`
}

// clicker returns the Discord user who pressed, from the guild member when
// present and from the top-level user in DMs.
func (in discordInteraction) clicker() discordInteractionUser {
	if in.Member != nil && strings.TrimSpace(in.Member.User.ID) != "" {
		return in.Member.User
	}
	if in.User != nil {
		return *in.User
	}
	return discordInteractionUser{}
}

type interactionResponse struct {
	Type int                    `json:"type"`
	Data map[string]interface{} `json:"data,omitempty"`
}

// verifyDiscordInteractionSignature checks Discord's Ed25519 signature over
// timestamp+body against the application's public key (hex).
func verifyDiscordInteractionSignature(publicKeyHex, signatureHex, timestamp string, body []byte) bool {
	unixTS, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	delta := time.Now().UTC().Sub(time.Unix(unixTS, 0).UTC())
	if delta < -5*time.Minute || delta > 5*time.Minute {
		return false
	}
	publicKey, err := hex.DecodeString(strings.TrimSpace(publicKeyHex))
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return false
	}
	signature, err := hex.DecodeString(strings.TrimSpace(signatureHex))
	if err != nil || len(signature) != ed25519.SignatureSize {
		return false
	}
	message := make([]byte, 0, len(timestamp)+len(body))
	message = append(message, timestamp...)
	message = append(message, body...)
	return ed25519.Verify(ed25519.PublicKey(publicKey), message, signature)
}

// handoffInteractionsHandler serves POST /interactions, the callback
// Discord invokes for the handoff OK button. It is deliberately not behind
// the admin session: Discord's servers call it, and the Ed25519 signature
// is the authentication. Per ruling I (2026-11-23) the only component this
// endpoint serves is the OK （受け取り確認） button — there is no Retake
// button and no modal.
func handoffInteractionsHandler(db *gorm.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "unreadable request body", http.StatusBadRequest)
			return
		}
		publicKey := setup.DiscordApplicationPublicKey(db)
		if publicKey == "" || !verifyDiscordInteractionSignature(publicKey,
			r.Header.Get("X-Signature-Ed25519"), r.Header.Get("X-Signature-Timestamp"), body) {
			// Fail closed: without the key nothing can be verified, and a
			// bad signature is not a press kitsusync may act on.
			http.Error(w, "invalid request signature", http.StatusUnauthorized)
			return
		}
		var interaction discordInteraction
		if err := json.Unmarshal(body, &interaction); err != nil {
			http.Error(w, "invalid interaction payload", http.StatusBadRequest)
			return
		}
		switch interaction.Type {
		case interactionTypePing:
			if err := model.SetSettingWithError(db, setup.DiscordInteractionsLastPingAtSettingKey, strconv.FormatInt(time.Now().UTC().Unix(), 10)); err != nil {
				slog.Warn("handoff interaction ping timestamp write failed", "err", err)
			}
			writeInteractionResponse(w, interactionResponse{Type: interactionResponsePong})
		case interactionTypeMessageComponent:
			handleHandoffButton(db, w, interaction)
		default:
			http.Error(w, "unsupported interaction type", http.StatusBadRequest)
		}
	}
}

func writeInteractionResponse(w http.ResponseWriter, response interactionResponse) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		slog.Warn("handoff interaction response write failed", "err", err)
	}
}

// ephemeralInteractionMessage answers only the pressing user.
func ephemeralInteractionMessage(w http.ResponseWriter, text string) {
	writeInteractionResponse(w, interactionResponse{
		Type: interactionResponseMessage,
		Data: map[string]interface{}{"content": text, "flags": interactionEphemeralFlag},
	})
}

// parseHandoffButtonCustomID splits handoff:ok:<event row ID> (core v2 §5:
// buttons are keyed by the episode-era event ID, not the delivery comment).
func parseHandoffButtonCustomID(customID string) (uint, bool) {
	parts := strings.SplitN(strings.TrimSpace(customID), ":", 3)
	if len(parts) != 3 || parts[0] != "handoff" || parts[1] != "ok" {
		return 0, false
	}
	id, err := strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 0)
	if err != nil || id == 0 {
		return 0, false
	}
	return uint(id), true
}

// handoffForInteraction resolves the event a press refers to and checks the
// press may act on it: the event must exist, still wait for a reply, and be
// addressed to the pressing user. A non-empty refusal is the ephemeral text
// to show the presser; the caller sends it and stops.
func handoffForInteraction(db *gorm.DB, interaction discordInteraction, eventID uint) (model.HandoffEvent, string, string) {
	event, err := model.FindHandoffEventByID(db, eventID)
	if err != nil {
		return model.HandoffEvent{}, "ja", handoffInteractionText("ja", "not_found")
	}
	lang := productionLanguage(db, event.ProductionID)
	if event.State != model.HandoffEventPending && event.State != model.HandoffEventNotified && event.State != model.HandoffEventReplyUnknown {
		return model.HandoffEvent{}, lang, handoffInteractionText(lang, "already_answered")
	}
	// Right after a restart the person identities are empty until the first
	// poll finishes; judging the presser against that empty map would refuse a
	// real recipient whose user map matches by name/email only. Read the
	// persons live instead, and refuse as unverified (not as "not a
	// recipient") when even that fails.
	if !pollPersonIdentitiesLoaded() {
		ctx, cancel := context.WithTimeout(context.Background(), handoffIdentityLookupTimeout)
		identities, err := loadPersonIdentitiesLive(ctx)
		cancel()
		if err != nil {
			slog.Warn("handoff recipient identity lookup failed", "event_id", event.ID, "error_class", fmt.Sprintf("%T", err))
			return model.HandoffEvent{}, lang, handoffInteractionText(lang, "recipient_unverified")
		}
		setPollPersonIdentities(identities)
	}
	clicker := interaction.clicker()
	for _, recipientID := range handoffRecipients(db, event) {
		if recipientID == strings.TrimSpace(clicker.ID) {
			return event, lang, ""
		}
	}
	return model.HandoffEvent{}, lang, handoffInteractionText(lang, "not_recipient")
}

// handleHandoffButton answers an OK press.
func handleHandoffButton(db *gorm.DB, w http.ResponseWriter, interaction discordInteraction) {
	if interaction.Data == nil {
		http.Error(w, "invalid interaction payload", http.StatusBadRequest)
		return
	}
	eventID, ok := parseHandoffButtonCustomID(interaction.Data.CustomID)
	if !ok {
		http.Error(w, "unknown component", http.StatusBadRequest)
		return
	}
	event, lang, refusal := handoffForInteraction(db, interaction, eventID)
	if refusal != "" {
		ephemeralInteractionMessage(w, refusal)
		return
	}
	answerHandoff(db, w, interaction, event, lang)
}

// Bounds of the detached reply work. The Kitsu read+write must outlive the
// HTTP request (Discord wants its first answer within 3 seconds), so it runs
// under its own timeout instead of r.Context().
const (
	handoffReplyWriteTimeout     = 2 * time.Minute
	handoffIdentityLookupTimeout = 2 * time.Second
	handoffWebhookTimeout        = 10 * time.Second
)

// handoffReplyWork lets tests wait for the detached reply work.
var handoffReplyWork sync.WaitGroup

// answerHandoff claims the reply and acknowledges the press at once with a
// deferred update (type 6); the Kitsu write and the message update then run
// detached. The claim (MarkHandoffReplied's CAS) comes first, as the model
// intends: a double press never writes a second comment.
func answerHandoff(db *gorm.DB, w http.ResponseWriter, interaction discordInteraction, event model.HandoffEvent, lang string) {
	claimed, err := model.MarkHandoffReplied(db, event.ID, model.HandoffEventAnswered)
	if err != nil {
		slog.Warn("handoff reply claim failed", "event_id", event.ID, "err", err)
		ephemeralInteractionMessage(w, handoffInteractionText(lang, "failed"))
		return
	}
	if !claimed {
		ephemeralInteractionMessage(w, handoffInteractionText(lang, "already_answered"))
		return
	}
	writeInteractionResponse(w, interactionResponse{Type: interactionResponseDeferredUpdate})
	handoffReplyWork.Add(1)
	go func() {
		defer handoffReplyWork.Done()
		completeHandoffReply(db, interaction, event, lang)
	}()
}

// completeHandoffReply ghostwrites the reply to Kitsu and updates the pressed
// message through the interaction webhook. When the write definitely failed
// the claim is returned, so the receiver can press again. When the outcome is
// unknown (the POST was sent but its result was lost) the event is NOT
// returned to its earlier state: it becomes reply_unknown, and a re-press
// first looks for this event's marker comment before writing again.
func completeHandoffReply(db *gorm.DB, interaction discordInteraction, event model.HandoffEvent, lang string) {
	ctx, cancel := context.WithTimeout(context.Background(), handoffReplyWriteTimeout)
	defer cancel()
	replierName := handoffReplierName(db, interaction)
	text := handoffReplyCommentText(event, replierName, lang)
	audit := func(status string, success bool) {
		model.WriteAuditLog(db, model.AuditLog{
			TaskID:     event.SourceTaskID,
			ProjectID:  event.ProductionID,
			EntityName: event.EntityName,
			TaskType:   event.SourceTaskTypeName,
			NewStatus:  fmt.Sprintf("%s: event %d", status, event.ID),
			Success:    success,
			ActorKind:  model.AuditActorHuman,
			ActorName:  replierName,
		})
	}
	followup := func(key string) {
		if err := sendHandoffInteractionFollowup(context.Background(), interaction.ApplicationID, interaction.Token, handoffInteractionText(lang, key)); err != nil {
			slog.Warn("handoff interaction follow-up failed", "event_id", event.ID, "err", err)
		}
	}
	markUnknown := func(reason string, err error) {
		slog.Warn("handoff reply comment outcome unknown", "event_id", event.ID, "reason", reason, "err", err)
		if setErr := model.SetHandoffReplyState(db, event.ID, model.HandoffEventReplyUnknown); setErr != nil {
			slog.Warn("handoff reply unknown-state write failed", "event_id", event.ID, "err", setErr)
		}
		audit("handoff reply comment outcome unknown", false)
		followup("unknown")
	}

	alreadyWritten := false
	if event.State == model.HandoffEventReplyUnknown {
		// An earlier press may have landed its comment. Never write a second.
		found, err := findHandoffReplyComment(ctx, event)
		if err != nil {
			markUnknown("marker check failed", err)
			return
		}
		alreadyWritten = found
	}
	if !alreadyWritten {
		if err := writeHandoffReplyComment(ctx, event, text); err != nil {
			var unknown *handoffReplyOutcomeUnknownError
			if errors.As(err, &unknown) {
				markUnknown("post sent without a confirmed result", err)
				return
			}
			slog.Warn("handoff reply comment write failed", "event_id", event.ID, "err", err)
			if revertErr := model.SetHandoffReplyState(db, event.ID, event.State); revertErr != nil {
				slog.Warn("handoff reply claim revert failed", "event_id", event.ID, "err", revertErr)
			}
			audit("handoff reply comment write failed", false)
			followup("failed")
			return
		}
	}
	audit("handoff replied answered", true)
	data := map[string]interface{}{
		"components":       handoffAnsweredRows(interaction, event.ID, lang),
		"allowed_mentions": map[string]interface{}{"parse": []string{}},
	}
	if interaction.Message != nil {
		data["content"] = interaction.Message.Content
		if interaction.Message.Embeds != nil {
			data["embeds"] = interaction.Message.Embeds
		}
	}
	if err := editHandoffInteractionMessage(context.Background(), interaction.ApplicationID, interaction.Token, data); err != nil {
		slog.Warn("handoff interaction message update failed", "event_id", event.ID, "err", err)
	}
}

// errHandoffSourceStatusUnknown marks a source task whose current status
// could not be read; the ghostwrite must not guess a status.
var errHandoffSourceStatusUnknown = errors.New("handoff source task status unknown")

// handoffReplyOutcomeUnknownError wraps a failure of the comment POST itself:
// the request may have been accepted even though no result came back.
type handoffReplyOutcomeUnknownError struct{ err error }

func (e *handoffReplyOutcomeUnknownError) Error() string { return e.err.Error() }
func (e *handoffReplyOutcomeUnknownError) Unwrap() error { return e.err }

// writeHandoffReplyComment posts the ghostwritten reply on the SOURCE task
// (core v2 §5): the thread the source artist reads lives there. The comment
// carries the source task's CURRENT status only — episode-era handoffs
// have no delivery comment to fall back to — so writing it never moves the
// task: kitsusync reports, Kitsu decides. A failure before the POST is
// returned as is (nothing was written); a failure of the POST is wrapped in
// handoffReplyOutcomeUnknownError.
var writeHandoffReplyComment = func(ctx context.Context, event model.HandoffEvent, text string) error {
	task, err := kitsu.GetTaskWithContext(ctx, event.SourceTaskID)
	if err != nil {
		return err
	}
	statusID := strings.TrimSpace(task.TaskStatusID)
	if statusID == "" {
		return errHandoffSourceStatusUnknown
	}
	if _, err = kitsu.PostTaskCommentWithContext(ctx, event.SourceTaskID, text, statusID); err != nil {
		return &handoffReplyOutcomeUnknownError{err: err}
	}
	return nil
}

// findHandoffReplyComment reports whether the source task already carries the
// reply comment of this event (its replier marker line).
var findHandoffReplyComment = func(ctx context.Context, event model.HandoffEvent) (bool, error) {
	comments, err := kitsu.GetTaskCommentsWithContext(ctx, event.SourceTaskID)
	if err != nil {
		return false, err
	}
	for _, comment := range comments.Each {
		if handoffCommentHasReplyMarker(comment.Text, event.ID) {
			return true, nil
		}
	}
	return false, nil
}

// handoffReplyEventTag is the part of the marker line that names the event, so
// the marker identifies this event's reply and not just any reply by the same
// person.
func handoffReplyEventTag(eventID uint) string {
	return fmt.Sprintf("[event %d]", eventID)
}

func handoffCommentHasReplyMarker(commentText string, eventID uint) bool {
	for _, line := range strings.Split(commentText, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, handoffReplierMarkerPrefix) && strings.HasSuffix(line, handoffReplyEventTag(eventID)) {
			return true
		}
	}
	return false
}

// handoffReplyCommentText builds the ghostwritten comment. The reply itself
// comes first; the replier marker closes it, the same shape the Web
// Publisher's submitter marker uses. The marker always carries the event tag
// (even without a replier name) so a re-press can recognize its own comment.
func handoffReplyCommentText(event model.HandoffEvent, replierName, lang string) string {
	body := discord.NotificationText(lang, "notifications.handoff_reply_comment", "OK — received.", "OK（受け取りを確認しました）")
	marker := handoffReplierMarkerPrefix
	if name := strings.TrimSpace(replierName); name != "" {
		marker += " " + name
	}
	return body + "\n" + marker + " " + handoffReplyEventTag(event.ID)
}

// handoffDiscordAPIBase is the Discord REST root used for interaction
// webhook calls; tests point it at a fake.
var handoffDiscordAPIBase = "https://discord.com/api/v10"

// editHandoffInteractionMessage updates the pressed (original) message after
// a deferred acknowledgement.
var editHandoffInteractionMessage = func(ctx context.Context, applicationID, token string, data map[string]interface{}) error {
	return callInteractionWebhook(ctx, http.MethodPatch, applicationID, token, "/messages/@original", data)
}

// sendHandoffInteractionFollowup tells only the presser what happened.
var sendHandoffInteractionFollowup = func(ctx context.Context, applicationID, token, text string) error {
	return callInteractionWebhook(ctx, http.MethodPost, applicationID, token, "", map[string]interface{}{
		"content": text,
		"flags":   interactionEphemeralFlag,
	})
}

var interactionWebhookID = regexp.MustCompile(`^[0-9A-Za-z._-]+$`)

func callInteractionWebhook(ctx context.Context, method, applicationID, token, suffix string, body map[string]interface{}) error {
	if !interactionWebhookID.MatchString(applicationID) || !interactionWebhookID.MatchString(token) {
		return errors.New("interaction webhook identity missing")
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, handoffWebhookTimeout)
	defer cancel()
	target := handoffDiscordAPIBase + "/webhooks/" + applicationID + "/" + token + suffix
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
	if err != nil {
		return errors.New("interaction webhook request invalid")
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		// The URL carries the interaction token; keep it out of the error.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("interaction webhook %s failed: %w", method, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("interaction webhook %s returned status %d", method, resp.StatusCode)
	}
	return nil
}

// loadPersonIdentitiesLive reads the person directory from Kitsu for the
// cold-start case where no poll has filled the identity map yet.
var loadPersonIdentitiesLive = func(ctx context.Context) (map[string]kitsuPersonIdentity, error) {
	persons, err := kitsu.GetPersonsWithContext(ctx)
	if err != nil {
		return nil, err
	}
	return personIdentities(persons), nil
}

// handoffReplierName names the pressing human for the ghostwrite marker:
// the Kitsu name recorded in the user map when there is one, then the
// Discord display name, then the username.
func handoffReplierName(db *gorm.DB, interaction discordInteraction) string {
	clicker := interaction.clicker()
	if db != nil && strings.TrimSpace(clicker.ID) != "" {
		query := db.Where("discord_id = ?", strings.TrimSpace(clicker.ID))
		if strings.TrimSpace(interaction.GuildID) != "" {
			query = query.Where("discord_guild_id = ?", strings.TrimSpace(interaction.GuildID))
		}
		var userMap model.UserMap
		if err := query.First(&userMap).Error; err == nil && strings.TrimSpace(userMap.KitsuName) != "" {
			return singleLine(userMap.KitsuName)
		}
	}
	if name := strings.TrimSpace(clicker.GlobalName); name != "" {
		return singleLine(name)
	}
	return singleLine(clicker.Username)
}

// singleLine keeps a display name from breaking the marker line's shape.
func singleLine(value string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(value))
}

// handoffAnsweredRows returns the pressed message's rows with the answered
// event's OK button disabled and marked （回答済み）. Rows of other handoffs
// on the same message (a digest carries up to five) stay live.
func handoffAnsweredRows(interaction discordInteraction, eventID uint, lang string) []discord.ActionRow {
	if interaction.Message == nil {
		return []discord.ActionRow{}
	}
	rows := make([]discord.ActionRow, len(interaction.Message.Components))
	copy(rows, interaction.Message.Components)
	suffix := discord.NotificationText(lang, "notifications.handoff_answered_suffix", " (answered)", "（回答済み）")
	target := handoffReplyCustomID(eventID)
	for i, row := range rows {
		matched := false
		components := make([]discord.Button, len(row.Components))
		copy(components, row.Components)
		for j, button := range components {
			if button.CustomID != target {
				continue
			}
			matched = true
			components[j].Disabled = true
			components[j].Label += suffix
		}
		if matched {
			rows[i].Components = components
		}
	}
	return rows
}

// handoffInteractionText localizes the endpoint's own messages.
func handoffInteractionText(lang, key string) string {
	var english, japanese string
	switch key {
	case "not_found":
		english, japanese = "This handoff could not be found.", "この受け渡しが見つかりませんでした。"
	case "already_answered":
		english, japanese = "This handoff has already been answered.", "この受け渡しはすでに回答済みです。"
	case "not_recipient":
		english, japanese = "This handoff is not addressed to you.", "この受け渡しの宛先ではありません。"
	case "unknown":
		english = "Kitsu did not confirm the reply. Press again: kitsusync checks for an existing reply first, so it is never written twice."
		japanese = "Kitsuへの書き込み結果を確認できませんでした。もう一度押してください（既に書き込まれていないか確認してから書くので、二重にはなりません）。"
	case "recipient_unverified":
		english, japanese = "Could not verify who this handoff is addressed to. Please try again shortly.", "宛先を確認できませんでした。しばらくしてからもう一度押してください。"
	case "failed":
		english, japanese = "Writing the reply to Kitsu failed. Please press again.", "Kitsuへの書き込みに失敗しました。もう一度押してください。"
	default:
		return ""
	}
	return discord.NotificationText(lang, "notifications.handoff_error_"+key, english, japanese)
}
