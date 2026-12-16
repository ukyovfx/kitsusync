package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"app/src/api/kitsu"
	"app/src/forum"
	"app/src/model"
)

// Owner decision 2026-11-15: the Bot creates the forum and its tags so a
// beginner never has to hand-build them in Discord. The forum is named after
// the Task Type, the same way the lane path names its channels.

// forumAutoTagNames are the tags the Bot creates, in creation order.
var forumAutoTagNames = []struct {
	Role string
	Name string
}{
	{model.ForumRoleWFA, "WFA"},
	{model.ForumRoleRetake, "RETAKE"},
	{model.ForumRoleDone, "DONE"},
	{model.ForumRoleWIP, "WIP"},
}

// forumAutoTag is one tag to create or patch, with the emoji that colors it.
type forumAutoTag struct {
	Name  string
	Emoji string
}

// Owner decision 2026-11-19: Discord forum tags have no color property, so the
// tag emoji carries the color. Each role tag gets the colored circle emoji
// closest to the color of the Kitsu status the saved status_roles maps to it.
var forumTagEmojiCandidates = []struct {
	Emoji   string
	R, G, B int
}{
	{"🔴", 221, 46, 68},
	{"🟠", 244, 144, 12},
	{"🟡", 255, 196, 12},
	{"🟢", 119, 178, 85},
	{"🔵", 85, 172, 238},
	{"🟣", 170, 141, 216},
	{"🟤", 165, 121, 57},
	{"⚫", 0, 0, 0},
	{"⚪", 255, 255, 255},
}

// nearestForumTagEmoji maps a Kitsu status hex color to the closest colored
// circle emoji by RGB distance. It returns "" when the color is missing or
// unreadable, so the tag keeps the no-emoji look.
func nearestForumTagEmoji(color string) string {
	hex := strings.TrimPrefix(strings.TrimSpace(color), "#")
	if len(hex) != 6 {
		return ""
	}
	var rgb [3]int
	for i := range rgb {
		value, err := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
		if err != nil {
			return ""
		}
		rgb[i] = int(value)
	}
	best, bestDistance := "", -1
	for _, candidate := range forumTagEmojiCandidates {
		distance := (candidate.R-rgb[0])*(candidate.R-rgb[0]) + (candidate.G-rgb[1])*(candidate.G-rgb[1]) + (candidate.B-rgb[2])*(candidate.B-rgb[2])
		if bestDistance < 0 || distance < bestDistance {
			best, bestDistance = candidate.Emoji, distance
		}
	}
	return best
}

// forumRoleTagEmojis derives each role's tag emoji from the color of the Kitsu
// status mapped to the role in the saved status_roles (role ← status name is
// what the mapping means) and the Kitsu status list's colors. concept selects
// the status kind of the forum being tagged: a role takes the color of a mapped
// status of that kind first, and falls back to the first mapped status of the
// role. Roles without a readable color get no emoji.
func forumRoleTagEmojis(statusRoles []model.ProductionForumStatusRole, statuses []kitsu.TaskStatus, concept bool) map[string]string {
	colors := make(map[string]string, len(statuses))
	for _, status := range statuses {
		for _, name := range []string{status.Name, status.ShortName} {
			if key := strings.ToLower(strings.TrimSpace(name)); key != "" {
				colors[key] = status.Color
			}
		}
	}
	emojis := make(map[string]string, len(statusRoles))
	for pass := 0; pass < 2; pass++ {
		for _, row := range statusRoles {
			_, rowConcept := forumTemplateStatusClass(row.StatusName)
			if pass == 0 && rowConcept != concept {
				continue
			}
			if _, done := emojis[row.Role]; done {
				continue
			}
			if emoji := nearestForumTagEmoji(colors[strings.ToLower(strings.TrimSpace(row.StatusName))]); emoji != "" {
				emojis[row.Role] = emoji
			}
		}
	}
	return emojis
}

// forumConceptTaskTypeIDs marks the Task Types whose posts are concept tasks
// (Kitsu for_entity "concept"); their forums take their tag colors from the
// concept statuses.
func forumConceptTaskTypeIDs(taskTypes []kitsu.TaskType) map[string]bool {
	concept := make(map[string]bool, len(taskTypes))
	for _, taskType := range taskTypes {
		if taskType.ForEntity == "concept" {
			concept[taskType.ID] = true
		}
	}
	return concept
}

// forumRoleTags builds the tags to create or patch: the standard names in
// creation order, each with its color emoji when one is known.
func forumRoleTags(emojis map[string]string) []forumAutoTag {
	tags := make([]forumAutoTag, 0, len(forumAutoTagNames))
	for _, tag := range forumAutoTagNames {
		tags = append(tags, forumAutoTag{Name: tag.Name, Emoji: emojis[tag.Role]})
	}
	return tags
}

// forumTagPatchList renders the available_tags entries both the create and the
// patch request send: existing tags keep their ID and their exact name (the ID
// is what Discord preserves, so posts already wearing the tag keep it), every
// desired tag carries its color emoji, and new tags arrive with the name only.
func forumTagPatchList(existing []forumTagInfo, desired []forumAutoTag) []map[string]any {
	available := make([]map[string]any, 0, len(existing)+len(desired))
	matched := make([]bool, len(existing))
	for _, want := range desired {
		entry := map[string]any{"name": want.Name}
		for i, tag := range existing {
			if matched[i] || !strings.EqualFold(strings.TrimSpace(tag.Name), want.Name) {
				continue
			}
			entry["id"] = tag.ID
			entry["name"] = tag.Name
			matched[i] = true
			break
		}
		if want.Emoji != "" {
			entry["emoji_name"] = want.Emoji
		}
		available = append(available, entry)
	}
	for i, tag := range existing {
		if !matched[i] {
			available = append(available, map[string]any{"id": tag.ID, "name": tag.Name})
		}
	}
	return available
}

// forumCreateChannel is the Bot API call that creates a forum channel. It is a
// variable so tests can answer without Discord.
var forumCreateChannel = createGuildForumChannel

// forumCategoryCreator is the Bot API call that creates a category channel.
// It is a variable so tests can answer without Discord.
var forumCategoryCreator = CreateCategory

func createGuildForumChannel(guildID, parentID, name string, tags []forumAutoTag, botToken string) (forumChannelInfo, error) {
	payload := map[string]any{"name": name, "type": discordChannelTypeForum}
	if len(tags) > 0 {
		payload["available_tags"] = forumTagPatchList(nil, tags)
	}
	if strings.TrimSpace(parentID) != "" {
		payload["parent_id"] = parentID
	}
	body, status, err := botDo(http.MethodPost, fmt.Sprintf("%s/guilds/%s/channels", discordAPI, url.PathEscape(strings.TrimSpace(guildID))), payload, botToken)
	if err != nil {
		return forumChannelInfo{}, err
	}
	if status >= 400 {
		return forumChannelInfo{}, discordBotAPIError("discord forum channel create failed", status, body)
	}
	var raw struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		AvailableTags []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"available_tags"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.ID == "" {
		return forumChannelInfo{}, fmt.Errorf("discord forum channel create response was invalid")
	}
	forum := forumChannelInfo{ID: raw.ID, Name: raw.Name}
	for _, tag := range raw.AvailableTags {
		forum.Tags = append(forum.Tags, forumTagInfo{ID: tag.ID, Name: tag.Name})
	}
	return forum, nil
}

// forumTagUpdater adds missing tags to an existing forum channel. It is a
// variable so tests can answer without Discord.
var forumTagUpdater = addForumTags

// addForumTags PATCHes the forum's available_tags with its existing tags kept
// (Discord preserves their IDs) plus the missing ones, and refreshes the color
// emoji on the role tags it carries, then returns the tag list Discord reports
// afterwards, so the tags' IDs can be mapped.
func addForumTags(channelID string, existing []forumTagInfo, desired []forumAutoTag, botToken string) ([]forumTagInfo, error) {
	body, status, err := botDo(http.MethodPatch, fmt.Sprintf("%s/channels/%s", discordAPI, url.PathEscape(strings.TrimSpace(channelID))), map[string]any{"available_tags": forumTagPatchList(existing, desired)}, botToken)
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		return nil, discordBotAPIError("discord forum tag update failed", status, body)
	}
	var raw struct {
		AvailableTags []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"available_tags"`
	}
	if json.Unmarshal(body, &raw) != nil {
		return nil, fmt.Errorf("discord forum tag update response was invalid")
	}
	var tags []forumTagInfo
	for _, tag := range raw.AvailableTags {
		tags = append(tags, forumTagInfo{ID: tag.ID, Name: tag.Name})
	}
	return tags, nil
}

// forumTagsNeedUpdate reports whether a forum is missing one of the desired
// role tags, or carries one without the color emoji it should have.
func forumTagsNeedUpdate(existing []forumTagInfo, desired []forumAutoTag) bool {
	for _, want := range desired {
		found := false
		for _, tag := range existing {
			if !strings.EqualFold(strings.TrimSpace(tag.Name), want.Name) {
				continue
			}
			found = true
			if want.Emoji != "" && tag.Emoji != want.Emoji {
				return true
			}
			break
		}
		if !found {
			return true
		}
	}
	return false
}

// forumChannelNameKey normalizes a channel name the way Discord does, so an
// earlier run's forum is found again instead of duplicated.
func forumChannelNameKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), " ", "-")
}

// errForumCreateAction marks a failure of the "create forums" action whose
// message is already written for the operator.
var errForumCreateAction = errors.New("forum create action failed")

// ForumChannelLister adapts the admin page's forum lookup for the startup
// validator.
func ForumChannelLister() func(guildID, botToken string) ([]forum.ForumChannel, error) {
	return func(guildID, botToken string) ([]forum.ForumChannel, error) {
		channels, err := forumChannelLister(guildID, botToken)
		if err != nil {
			return nil, err
		}
		out := make([]forum.ForumChannel, 0, len(channels))
		for _, channel := range channels {
			tags := make([]forum.ForumTag, 0, len(channel.Tags))
			for _, tag := range channel.Tags {
				tags = append(tags, forum.ForumTag{ID: tag.ID, Name: tag.Name})
			}
			out = append(out, forum.ForumChannel{ID: channel.ID, Name: channel.Name, Tags: tags})
		}
		return out, nil
	}
}

// CheckForumPermissions reports missing Bot permissions for forum mode.
func CheckForumPermissions(settings model.ProductionForumSettings, botToken string) []string {
	return checkForumPermissions(settings, botToken)
}

// mergeForumCreateRoutes builds the Task Type list the create action works on:
// the rows the submitted form carried (a row with an empty forum is a row the
// operator pressed the button on, displayed as unassigned), plus every route
// already saved, in page order. Only a form that carried no Task Type rows at
// all — the automatic first run, or a caller that posts none — takes its Task
// Types from the Kitsu list, so a Task Type the operator left unrouted is not
// turned into a forum behind their back.
func mergeForumCreateRoutes(productionID string, saved, submitted []model.ProductionForumRoute, taskTypes []kitsu.TaskType) []model.ProductionForumRoute {
	routes := make([]model.ProductionForumRoute, 0, len(submitted)+len(saved))
	seen := map[string]struct{}{}
	add := func(route model.ProductionForumRoute) {
		if route.TaskTypeID == "" {
			return
		}
		if _, dup := seen[route.TaskTypeID]; dup {
			return
		}
		seen[route.TaskTypeID] = struct{}{}
		route.ProductionID = productionID
		routes = append(routes, route)
	}
	if len(submitted) > 0 {
		for _, route := range submitted {
			add(route)
		}
		for _, route := range saved {
			add(route)
		}
		return routes
	}
	for _, route := range saved {
		add(route)
	}
	for _, taskType := range taskTypes {
		add(model.ProductionForumRoute{TaskTypeID: taskType.ID, TaskTypeName: taskType.Name})
	}
	return routes
}

// forumTaskTypesWithoutForum names the Production's Task Types the routes leave
// without a forum. An unavailable Kitsu list reports nothing, so a temporary
// Kitsu outage never turns into a reported failure.
func forumTaskTypesWithoutForum(taskTypes []kitsu.TaskType, routes []model.ProductionForumRoute) []string {
	routed := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		if strings.TrimSpace(route.ForumChannelID) != "" {
			routed[route.TaskTypeID] = struct{}{}
		}
	}
	var missing []string
	for _, taskType := range taskTypes {
		if _, ok := routed[taskType.ID]; !ok {
			missing = append(missing, taskType.Name)
		}
	}
	return missing
}

// createForumsForTaskTypes creates one forum per routed Task Type and fills the
// tag mapping, then saves the settings. Task Types that already point at a
// forum are left alone, so running it twice does not create duplicates.
// submitted carries the form the operator just pressed the button on, so the
// mapping they typed is what gets created and saved.
func createForumsForTaskTypes(db *gorm.DB, productionID, botToken, fallbackGuildID string, submitted model.ProductionForumSettings) (model.ProductionForumSettings, error) {
	settings, ok, err := model.LoadProductionForumSettings(db, productionID)
	if err != nil {
		return settings, err
	}
	if !ok {
		settings.Config = model.ProductionForumConfig{ProductionID: productionID}
	}
	taskTypes := forumTaskTypeLister(db, productionID)
	settings.Routes = mergeForumCreateRoutes(productionID, settings.Routes, submitted.Routes, taskTypes)
	if len(submitted.StatusRoles) > 0 {
		settings.StatusRoles = submitted.StatusRoles
	}
	if strings.TrimSpace(submitted.Config.GuildID) != "" {
		settings.Config.GuildID = submitted.Config.GuildID
	}
	if strings.TrimSpace(botToken) == "" {
		return settings, fmt.Errorf("%w: DiscordのBotトークンが設定されていません。Bot設定を保存してから実行してください。", errForumCreateAction)
	}
	project := model.FindProjectByKitsuID(db, productionID)
	guildID := strings.TrimSpace(settings.Config.GuildID)
	if guildID == "" && project != nil {
		guildID = strings.TrimSpace(project.DiscordGuildID)
	}
	if guildID == "" {
		guildID = strings.TrimSpace(fallbackGuildID)
	}
	if guildID == "" {
		return settings, fmt.Errorf("%w: DiscordサーバーIDが未設定です。サーバーIDを入力して保存してから実行してください。", errForumCreateAction)
	}
	settings.Config.GuildID = guildID
	// Forums are created under the Production's own Discord category.
	parentID := ""
	projectName := ""
	if project != nil {
		parentID = strings.TrimSpace(project.DiscordCategoryID)
		projectName = project.Name
	}

	// The status → role mapping is decided from the Kitsu status names, so the
	// template fills it in before the tags are created and one press finishes
	// the whole setup — the color emojis included. A failed status list keeps
	// the saved mapping and leaves the tags without emojis.
	statuses, statusErr := forumStatusLister(db)
	if len(settings.StatusRoles) == 0 && statusErr == nil {
		settings.StatusRoles = studioForumStatusRoles(db, statuses)
	}
	// Each forum gets the tag plan of its own task kind: concept forums take
	// their colors from the concept statuses, the others from the entity ones.
	tagPlans := map[bool][]forumAutoTag{
		false: forumRoleTags(forumRoleTagEmojis(settings.StatusRoles, statuses, false)),
		true:  forumRoleTags(forumRoleTagEmojis(settings.StatusRoles, statuses, true)),
	}
	conceptTaskTypes := forumConceptTaskTypeIDs(taskTypes)
	routes := make([]model.ProductionForumRoute, 0, len(settings.Routes))
	tags := make([]model.ProductionForumTag, 0, len(settings.Routes)*len(forumAutoTagNames))
	// routed counts the Task Types this run gave a forum to. A press that
	// created none while Task Types are still waiting for a forum has not done
	// what the button promises, so it must not report success.
	routed := 0
	// Keep the forums already created in the returned settings even when a later
	// one fails, so the operator's retry does not orphan them.
	keepCreated := func() (model.ProductionForumSettings, error) {
		settings.Routes = routes
		settings.Tags = tags
		return settings, nil
	}
	var existingForums map[string]forumChannelInfo
	existingLoaded := false
	// Forums already routed (an earlier save) are never offered for reuse
	// again, and each match is consumed after one route, so Task Types whose
	// normalized names collide do not share one forum.
	usedForums := map[string]struct{}{}
	for _, route := range settings.Routes {
		if id := strings.TrimSpace(route.ForumChannelID); id != "" {
			usedForums[id] = struct{}{}
		}
	}
	for _, route := range settings.Routes {
		if strings.TrimSpace(route.ForumChannelID) == "" {
			tagPlan := tagPlans[conceptTaskTypes[route.TaskTypeID]]
			if !existingLoaded {
				existingLoaded = true
				// A forum of the same name under the same category is reused, so
				// retrying from a partial state never duplicates channels.
				existing, err := forumChannelLister(guildID, botToken)
				if err != nil {
					return settings, fmt.Errorf("%w: Discordのフォーラム一覧を取得できませんでした: %w", errForumCreateAction, err)
				}
				categoryValid := false
				if parentID != "" {
					if body, ok := guildChannelListCache.cachedBody(guildID); ok {
						if channels, err := decodeGuildChannelsBody(body); err == nil {
							categoryValid = discordCategoryExists(channels, parentID)
						}
					}
				}
				if !categoryValid {
					newCategoryID, err := forumCategoryCreator(guildID, KitsuSyncCategoryName(projectName), botToken)
					if err != nil {
						return settings, fmt.Errorf("%w: Discordカテゴリを作成できませんでした: %w", errForumCreateAction, err)
					}
					if err := model.UpdateProjectCategoryID(db, productionID, newCategoryID); err != nil {
						return settings, fmt.Errorf("%w: DiscordカテゴリIDを保存できませんでした: %w", errForumCreateAction, err)
					}
					parentID = newCategoryID
				}
				existingForums = map[string]forumChannelInfo{}
				for _, forum := range existing {
					if forum.ParentID != parentID {
						continue
					}
					if _, used := usedForums[forum.ID]; used {
						continue
					}
					existingForums[forumChannelNameKey(forum.Name)] = forum
				}
			}
			nameKey := forumChannelNameKey(route.TaskTypeName)
			forum, found := existingForums[nameKey]
			if !found {
				var err error
				forum, err = forumCreateChannel(guildID, parentID, route.TaskTypeName, tagPlan, botToken)
				if err != nil {
					created, _ := keepCreated()
					return created, fmt.Errorf("%w: フォーラム「%s」を作成できませんでした: %w", errForumCreateAction, route.TaskTypeName, err)
				}
				guildChannelListCache.invalidate(guildID)
			} else {
				delete(existingForums, nameKey)
				// A reused forum may be missing the role tags a save requires,
				// or carry them without their color emoji; refresh them while
				// keeping its existing tags and their IDs.
				if forumTagsNeedUpdate(forum.Tags, tagPlan) {
					updated, err := forumTagUpdater(forum.ID, forum.Tags, tagPlan, botToken)
					if err != nil {
						created, _ := keepCreated()
						return created, fmt.Errorf("%w: フォーラム「%s」に足りないタグを追加できませんでした: %w", errForumCreateAction, route.TaskTypeName, err)
					}
					guildChannelListCache.invalidate(guildID)
					forum.Tags = updated
				}
			}
			route.ForumChannelID = forum.ID
			route.ForumChannelName = forum.Name
			routed++
			for _, role := range forumRoleOptions {
				if tagID := forumTagIDForRole(forum.Tags, role); tagID != "" {
					tags = append(tags, model.ProductionForumTag{ProductionID: productionID, ForumChannelID: forum.ID, Role: role, TagID: tagID})
				}
			}
		}
		routes = append(routes, route)
	}
	if len(routes) == 0 {
		return settings, fmt.Errorf("%w: タスクタイプが1つも選ばれていません。先にタスクタイプ → フォーラムの行を保存してください。", errForumCreateAction)
	}
	// Task Types of this Production are still without a forum and this run
	// created none: the form the operator pressed did not carry the rows (it was
	// rendered before the Task Types arrived). Report it and keep the
	// needs-check mark instead of showing the success message.
	if missing := forumTaskTypesWithoutForum(taskTypes, routes); routed == 0 && len(missing) > 0 {
		created, _ := keepCreated()
		return created, fmt.Errorf("%w: フォーラムが未作成のタスクタイプがあります（%s）。ページを再読み込みしてから、もう一度フォーラムを作成してください。", errForumCreateAction, strings.Join(missing, "、"))
	}
	// Tags the operator already mapped for an existing forum are kept.
	kept := map[string]struct{}{}
	for _, tag := range tags {
		kept[tag.ForumChannelID+"|"+tag.Role] = struct{}{}
	}
	for _, tag := range settings.Tags {
		if _, done := kept[tag.ForumChannelID+"|"+tag.Role]; done {
			continue
		}
		tags = append(tags, tag)
	}
	settings.Routes = routes
	settings.Tags = tags
	if err := model.SaveProductionForumSettings(db, settings); err != nil {
		return settings, err
	}
	resetUnroutedTaskTypeAlertRetries(productionID, settings.Routes)
	model.DeleteSetting(db, forumAutoCreateCheckKey(productionID))
	RefreshForumPermissionProblems(db, productionID, projectName, settings, botToken)
	return settings, nil
}

// forumPermissionProblems reports each missing Bot permission per routed forum.
// An unknown permission set is reported as a warning, not an error.
var forumRequiredPermissions = []struct {
	Bit  int64
	Name string
	JA   string
}{
	{1 << 10, "View Channel", "チャンネルを見る"},
	{1 << 11, "Send Messages", "メッセージを送信"},
	{1 << 38, "Send Messages in Threads", "スレッドでメッセージを送信"},
	{1 << 34, "Manage Threads", "スレッドを管理"},
	{1 << 14, "Embed Links", "埋め込みリンク"},
	{1 << 16, "Read Message History", "メッセージ履歴を読む"},
}

// forumPermissionGetter returns the Bot's effective permission bitfield in a
// channel within the configured guild (or across the Bot's guilds if guildID
// is empty). It is a variable so tests can answer without Discord.
var forumPermissionGetter = getBotChannelPermissionsInGuild

func getBotUserID(botToken string) (string, error) {
	botBody, status, err := botDo(http.MethodGet, discordAPI+"/users/@me", nil, botToken)
	if err != nil || status != http.StatusOK {
		return "", forumPermissionReadError("Discord Bot identity could not be verified", status, err)
	}
	var bot struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(botBody, &bot) != nil || !isDiscordSnowflake(bot.ID) {
		return "", errors.New("Discord Bot identity response was invalid")
	}
	return strings.TrimSpace(bot.ID), nil
}

// getBotChannelPermissionsInGuild returns the Bot's effective permission bits in
// channelID within guildID without probing unrelated guilds. If guildID is
// empty, it falls back to scanning the Bot's guilds.
func getBotChannelPermissionsInGuild(guildID, channelID, botToken string) (int64, error) {
	guildID = strings.TrimSpace(guildID)
	if guildID == "" {
		return getBotChannelPermissions(channelID, botToken)
	}
	channelID = strings.TrimSpace(channelID)
	if !isDiscordSnowflake(guildID) || !isDiscordSnowflake(channelID) || strings.TrimSpace(botToken) == "" {
		return 0, errors.New("Discord channel permission context is incomplete")
	}
	botID, err := getBotUserID(botToken)
	if err != nil {
		return 0, err
	}
	bits, found, err := botChannelPermissionsInGuild(guildID, channelID, botID, botToken)
	if err != nil {
		return 0, err
	}
	if !found {
		// A routed forum that is absent from the guild channel list is either
		// deleted or unreachable for this Bot. Only a direct read of the
		// channel separates the two.
		if err := verifyForumChannelExists(channelID, botToken); err != nil {
			return 0, err
		}
		return 0, errors.New("Discord channel is not in the configured Guild")
	}
	return bits, nil
}

// getBotChannelPermissions returns the Bot's effective permission bits in a
// channel. Discord has no endpoint that reports them directly, so they are
// computed from the Bot's roles and the channel's permission overwrites.
func getBotChannelPermissions(channelID, botToken string) (int64, error) {
	channelID = strings.TrimSpace(channelID)
	if !isDiscordSnowflake(channelID) || strings.TrimSpace(botToken) == "" {
		return 0, errors.New("Discord channel permission context is incomplete")
	}
	botID, err := getBotUserID(botToken)
	if err != nil {
		return 0, err
	}
	guildBody, status, err := botDo(http.MethodGet, discordAPI+"/users/@me/guilds", nil, botToken)
	if err != nil || status != http.StatusOK {
		return 0, forumPermissionReadError("Discord Bot Guilds could not be verified", status, err)
	}
	var guilds []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(guildBody, &guilds) != nil {
		return 0, errors.New("Discord Bot Guilds response was invalid")
	}
	for _, guild := range guilds {
		guildID := strings.TrimSpace(guild.ID)
		if !isDiscordSnowflake(guildID) {
			continue
		}
		bits, found, err := botChannelPermissionsInGuild(guildID, channelID, botID, botToken)
		if err != nil {
			return 0, err
		}
		if found {
			return bits, nil
		}
	}
	if err := verifyForumChannelExists(channelID, botToken); err != nil {
		return 0, err
	}
	return 0, errors.New("Discord channel is not in a Guild this Bot is in")
}

func botChannelPermissionsInGuild(guildID, channelID, botID, botToken string) (int64, bool, error) {
	roleBody, status, err := botDo(http.MethodGet, discordAPI+"/guilds/"+guildID+"/roles", nil, botToken)
	if err != nil || status != http.StatusOK {
		return 0, false, forumPermissionReadError("Discord Bot roles could not be verified", status, err)
	}
	var roles []DiscordGuildRoleWithPermissions
	if json.Unmarshal(roleBody, &roles) != nil {
		return 0, false, errors.New("Discord Bot roles response was invalid")
	}
	memberBody, status, err := botDo(http.MethodGet, discordAPI+"/guilds/"+guildID+"/members/"+botID, nil, botToken)
	if err != nil {
		return 0, false, forumPermissionReadError("Discord Bot Guild membership could not be verified", status, err)
	}
	if status == http.StatusNotFound {
		return 0, false, nil
	}
	if status != http.StatusOK {
		return 0, false, forumPermissionReadError("Discord Bot Guild membership could not be verified", status, err)
	}
	var member struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		Roles []string `json:"roles"`
	}
	if json.Unmarshal(memberBody, &member) != nil || strings.TrimSpace(member.User.ID) != botID {
		return 0, false, errors.New("Discord Bot Guild membership response was invalid")
	}
	channelBody, status, err := botDo(http.MethodGet, discordAPI+"/guilds/"+guildID+"/channels", nil, botToken)
	if err != nil || status != http.StatusOK {
		return 0, false, forumPermissionReadError("Discord channels could not be verified", status, err)
	}
	var channels []struct {
		ID                   string                        `json:"id"`
		GuildID              string                        `json:"guild_id"`
		Type                 int                           `json:"type"`
		PermissionOverwrites *[]DiscordPermissionOverwrite `json:"permission_overwrites"`
	}
	if json.Unmarshal(channelBody, &channels) != nil {
		return 0, false, errors.New("Discord channel response was invalid")
	}
	for _, candidate := range channels {
		if strings.TrimSpace(candidate.ID) != channelID {
			continue
		}
		overwrites := []DiscordPermissionOverwrite{}
		if candidate.PermissionOverwrites != nil {
			overwrites = *candidate.PermissionOverwrites
		}
		channel := DiscordPermissionChannel{GuildID: strings.TrimSpace(candidate.GuildID), ID: strings.TrimSpace(candidate.ID), Type: candidate.Type, Overwrites: overwrites}
		bits, err := effectiveDiscordChannelPermissionBits(guildID, roles, DiscordPermissionMember{ID: botID, RoleIDs: member.Roles}, channel)
		if err != nil {
			return 0, false, fmt.Errorf("Discord channel permissions could not be calculated: %w", err)
		}
		return int64(bits), true, nil
	}
	return 0, false, nil
}

const forumPermissionProblemsPrefix = "forum.permission_problems."

// ForumPermissionProblem describes missing or unverifiable Bot permissions on
// a routed Discord forum channel for a Production.
type ForumPermissionProblem struct {
	ProductionID   string   `json:"production_id"`
	ProductionName string   `json:"production_name"`
	TaskTypeName   string   `json:"task_type_name"`
	MissingEN      []string `json:"missing_en,omitempty"`
	MissingJA      []string `json:"missing_ja,omitempty"`
	CheckFailed    bool     `json:"check_failed,omitempty"`
	// Transient marks a check that could not run at all (Discord rate limit,
	// network failure, server-side error) and therefore clears on the next
	// check. It is a temporary state, not a permission fault.
	Transient bool `json:"transient,omitempty"`
	// ChannelMissing marks a routed forum Discord reports as deleted (404 with
	// error code 10003 Unknown Channel). It is neither a permission fault nor a
	// temporary state: the forum has to be recreated or re-routed.
	ChannelMissing bool   `json:"channel_missing,omitempty"`
	ErrorDetail    string `json:"error_detail,omitempty"`
}

// transientForumPermissionError marks a Discord read that failed for a reason a
// later check clears. Its message stays the operator-facing text of that read,
// so the stored detail carries no classification wording.
type transientForumPermissionError struct{ message string }

func (e *transientForumPermissionError) Error() string { return e.message }

// forumPermissionReadError keeps message and marks the failure transient when a
// retry can succeed: botDo exhausted its 429 retries, the request never
// completed, or Discord answered with a server-side error.
func forumPermissionReadError(message string, status int, err error) error {
	if err != nil || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError {
		return &transientForumPermissionError{message: message}
	}
	return errors.New(message)
}

// isTransientForumPermissionFailure reports whether a failed permission check
// is a temporary state instead of a permission fault.
func isTransientForumPermissionFailure(err error) bool {
	if errors.Is(err, ErrDiscordRateLimited) {
		return true
	}
	var transient *transientForumPermissionError
	return errors.As(err, &transient)
}

// discordUnknownChannelCode is Discord's JSON error code for a channel that no
// longer exists.
const discordUnknownChannelCode = 10003

// forumChannelMissingError marks a permission check that never ran because the
// routed forum was deleted in Discord. Its message stays the operator-facing
// text of that read, so the stored detail carries no classification wording.
type forumChannelMissingError struct{ message string }

func (e *forumChannelMissingError) Error() string { return e.message }

// isForumChannelMissingFailure reports whether a failed permission check means
// the routed forum no longer exists in Discord, which a later check never
// clears on its own.
func isForumChannelMissingFailure(err error) bool {
	var missing *forumChannelMissingError
	return errors.As(err, &missing)
}

// discordChannelReplyIsMissing reports whether a Discord channel read proves the
// channel was deleted. Only HTTP 404 carrying error code 10003 (Unknown
// Channel) proves it: a 403 means the Bot cannot see the channel, which is a
// permission fault, and any other reply leaves the channel unverified.
func discordChannelReplyIsMissing(status int, body []byte) bool {
	if status != http.StatusNotFound {
		return false
	}
	var parsed struct {
		Code int `json:"code"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return false
	}
	return parsed.Code == discordUnknownChannelCode
}

// verifyForumChannelExists asks Discord for channelID itself, the authority on
// whether a routed forum still exists. It reports the deletion as a
// forumChannelMissingError and an uncompleted read as transient; a nil error
// means the read did not prove the channel is gone.
func verifyForumChannelExists(channelID, botToken string) error {
	body, status, err := botDo(http.MethodGet, discordAPI+"/channels/"+url.PathEscape(strings.TrimSpace(channelID)), nil, botToken)
	if err != nil {
		return forumPermissionReadError("Discord forum channel could not be verified", status, err)
	}
	if discordChannelReplyIsMissing(status, body) {
		return &forumChannelMissingError{message: "Discord forum channel was not found"}
	}
	return nil
}

func checkForumPermissionIssues(productionID, productionName string, settings model.ProductionForumSettings, botToken string) []ForumPermissionProblem {
	if strings.TrimSpace(botToken) == "" {
		return nil
	}
	seen := map[string]struct{}{}
	var problems []ForumPermissionProblem
	for _, route := range settings.Routes {
		if _, done := seen[route.ForumChannelID]; done {
			continue
		}
		seen[route.ForumChannelID] = struct{}{}
		bits, err := forumPermissionGetter(settings.Config.GuildID, route.ForumChannelID, botToken)
		if err != nil {
			transient := isTransientForumPermissionFailure(err)
			channelMissing := isForumChannelMissingFailure(err)
			slog.Warn("Forum permission check failed", "production_id", safeLogField(productionID), "task_type", safeLogField(route.TaskTypeName), "transient", transient, "channel_missing", channelMissing, "err", safeLogField(err.Error()))
			problem := ForumPermissionProblem{
				ProductionID:   productionID,
				ProductionName: productionName,
				TaskTypeName:   route.TaskTypeName,
				CheckFailed:    true,
				Transient:      transient,
				ChannelMissing: channelMissing,
			}
			// The missing-channel error only restates Discord's verdict, so the
			// banner reads the flag instead of printing the detail twice.
			if !channelMissing {
				problem.ErrorDetail = safeLogField(err.Error())
			}
			problems = append(problems, problem)
			continue
		}
		var missingEN, missingJA []string
		for _, permission := range forumRequiredPermissions {
			if bits&permission.Bit == 0 {
				missingEN = append(missingEN, permission.Name)
				missingJA = append(missingJA, permission.JA)
			}
		}
		if len(missingEN) > 0 {
			problems = append(problems, ForumPermissionProblem{
				ProductionID:   productionID,
				ProductionName: productionName,
				TaskTypeName:   route.TaskTypeName,
				MissingEN:      missingEN,
				MissingJA:      missingJA,
			})
		}
	}
	return problems
}

// RefreshForumPermissionProblems checks forum permissions for a Production,
// persists any problems for the System Status page, and returns problem lines.
func RefreshForumPermissionProblems(db *gorm.DB, productionID, productionName string, settings model.ProductionForumSettings, botToken string) []string {
	issues := checkForumPermissionIssues(productionID, productionName, settings, botToken)
	if db != nil && strings.TrimSpace(productionID) != "" {
		key := forumPermissionProblemsPrefix + strings.TrimSpace(productionID)
		if len(issues) == 0 {
			model.DeleteSetting(db, key)
		} else if encoded, err := json.Marshal(issues); err == nil {
			model.SetSetting(db, key, string(encoded))
		}
	}
	lines := make([]string, 0, len(issues))
	for _, issue := range issues {
		if issue.CheckFailed && issue.ChannelMissing {
			lines = append(lines, fmt.Sprintf("フォーラム %s が見つかりません（削除された可能性があります）", issue.TaskTypeName))
		} else if issue.CheckFailed && issue.Transient {
			lines = append(lines, fmt.Sprintf("フォーラム %s の権限を一時的に確認できませんでした（次回の確認で解消する可能性があります）", issue.TaskTypeName))
		} else if issue.CheckFailed {
			lines = append(lines, fmt.Sprintf("フォーラム %s の権限を確認できませんでした", issue.TaskTypeName))
		} else if len(issue.MissingJA) > 0 {
			lines = append(lines, fmt.Sprintf("フォーラム %s でBotに権限が足りません: %s", issue.TaskTypeName, strings.Join(issue.MissingJA, "、")))
		}
	}
	return lines
}

// LoadAllForumPermissionProblems returns stored forum permission problems for
// all active Productions.
func LoadAllForumPermissionProblems(db *gorm.DB) []ForumPermissionProblem {
	if db == nil {
		return nil
	}
	var out []ForumPermissionProblem
	for _, project := range model.ListProjects(db) {
		if project.ValidationOnly || strings.TrimSpace(project.KitsuProjectID) == "" {
			continue
		}
		raw := strings.TrimSpace(model.GetSetting(db, forumPermissionProblemsPrefix+strings.TrimSpace(project.KitsuProjectID)))
		if raw == "" {
			continue
		}
		var items []ForumPermissionProblem
		if json.Unmarshal([]byte(raw), &items) == nil {
			for i := range items {
				if items[i].ProductionID == "" {
					items[i].ProductionID = project.KitsuProjectID
				}
				if items[i].ProductionName == "" {
					items[i].ProductionName = project.Name
				}
			}
			out = append(out, items...)
		}
	}
	return out
}

// checkForumPermissions returns Japanese problems for the routed forums.
func checkForumPermissions(settings model.ProductionForumSettings, botToken string) []string {
	if strings.TrimSpace(botToken) == "" {
		return nil
	}
	seen := map[string]struct{}{}
	var problems []string
	for _, route := range settings.Routes {
		if _, done := seen[route.ForumChannelID]; done {
			continue
		}
		seen[route.ForumChannelID] = struct{}{}
		bits, err := forumPermissionGetter(settings.Config.GuildID, route.ForumChannelID, botToken)
		if err != nil {
			if isForumChannelMissingFailure(err) {
				problems = append(problems, fmt.Sprintf("フォーラム %s が見つかりません（削除された可能性があります）", route.TaskTypeName))
			} else if isTransientForumPermissionFailure(err) {
				problems = append(problems, fmt.Sprintf("フォーラム %s の権限を一時的に確認できませんでした（次回の確認で解消する可能性があります）", route.TaskTypeName))
			} else {
				problems = append(problems, fmt.Sprintf("フォーラム %s の権限を確認できませんでした: %v", route.TaskTypeName, err))
			}
			continue
		}
		var missing []string
		for _, permission := range forumRequiredPermissions {
			if bits&permission.Bit == 0 {
				missing = append(missing, permission.JA)
			}
		}
		if len(missing) > 0 {
			problems = append(problems, fmt.Sprintf("フォーラム %s でBotに権限が足りません: %s", route.TaskTypeName, strings.Join(missing, "、")))
		}
	}
	return problems
}
