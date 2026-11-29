package main

import (
	"app/src/api/discord"
	"app/src/setup"
	"app/src/utils/config"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"
)

// The morning digest is a daily 09:00 JST DM card per configured reviewer.
// It only records one line per production in the audit trail; the delivery
// ledger remains the source of truth for individual notifications. Markers
// are per recipient so a partial failure retries only the failed destinations.
const (
	digestHourJST            = 9
	digestMaxTasksPerSection = 10
	// digestTitleMaxRunes bounds one digest item's name. Titles are cut by
	// runes — never bytes — so a Japanese name keeps whole characters.
	digestTitleMaxRunes = 40
)

// jst is a fixed UTC+9 zone: Japan has no DST, so a FixedZone is exact.
var jst = time.FixedZone("JST", 9*60*60)

// runMorningDigestIfDue sends the daily digest DMs once per JST day and
// recipient. A failed destination simply keeps its marker unset and retries on
// the next poll.
func runMorningDigestIfDue(conf config.Config, db *gorm.DB) {
	runMorningDigestIfDueAt(conf, db, time.Now())
}

func runMorningDigestIfDueAt(conf config.Config, db *gorm.DB, now time.Time) {
	if db == nil || conf.SilentUpdateDB || !setup.AppMorningDigestEnabled(db) {
		return
	}
	nowJST := now.In(jst)
	if nowJST.Hour() < digestHourJST {
		return
	}
	if _, err := sendForumMorningDigests(conf, db, nowJST, nowJST.Format("2006-01-02")); err != nil {
		slog.Error("Forum morning digest partially failed", "error_class", "forum_digest_send_failed", "err", err)
	}
}

// prefixItems caps the list at max items and trims each item to
// digestTitleMaxRunes. Cutting runes (not bytes) keeps Japanese intact; the
// marker shows the name continues.
func prefixItems(items []string, max int) []string {
	if len(items) > max {
		items = items[:max]
	}
	short := make([]string, 0, len(items))
	for _, item := range items {
		if runes := []rune(item); len(runes) > digestTitleMaxRunes {
			item = string(runes[:digestTitleMaxRunes-1]) + "…"
		}
		short = append(short, item)
	}
	return short
}

// sendDigestDirectMessage delivers one digest payload through the existing bot
// DM transport. Failures surface to the caller; they never abort the digest
// for other productions.
func sendDigestDirectMessage(botToken, recipientID string, payload discord.Payload) error {
	if strings.TrimSpace(botToken) == "" {
		return fmt.Errorf("dm_bot_token_missing")
	}
	channelID, err := discord.OpenDMChannel(botToken, recipientID)
	if err != nil {
		return fmt.Errorf("dm_channel_unavailable: %w", err)
	}
	result := discord.SendDirectMessage(botToken, channelID, payload)
	if result.MessageID == "" {
		return fmt.Errorf("dm_send_failed: %s", result.FailureCategory)
	}
	return nil
}
