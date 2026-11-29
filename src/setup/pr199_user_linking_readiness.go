package setup

import (
	"app/src/model"
	"net/http"
	"sort"
	"strings"

	"gorm.io/gorm"
)

// availableProjectsWithError merges live Kitsu projects with persisted local
// connection rows while preserving the live lookup outcome for callers that
// need to distinguish a successful empty response from an API/auth/network
// failure. It never mutates persisted project state.
func availableProjectsWithError(db *gorm.DB) ([]model.Project, error) {
	local := model.ListProjects(db)
	baseURL, token, ok := adminRuntimeKitsuDataSource(db)
	if !ok {
		return local, nil
	}

	live, err := cachedKitsuProjects(baseURL, token)
	if err != nil {
		return local, err
	}
	if len(live) == 0 {
		return local, nil
	}

	localByID := make(map[string]model.Project, len(local))
	for _, project := range local {
		localByID[strings.TrimSpace(project.KitsuProjectID)] = project
	}

	merged := make([]model.Project, 0, len(live)+len(local))
	for _, liveProject := range live {
		id := strings.TrimSpace(liveProject.ID)
		if id == "" {
			continue
		}
		if project, found := localByID[id]; found {
			merged = append(merged, project)
			delete(localByID, id)
			continue
		}

		preview := model.Project{
			KitsuProjectID:  id,
			Name:            strings.TrimSpace(liveProject.Name),
			ProjectType:     "live",
			ReadOnlyPreview: true,
		}
		merged = append(merged, preview)
	}

	for _, project := range localByID {
		merged = append(merged, project)
	}
	sort.Slice(merged, func(i, j int) bool {
		return strings.ToLower(merged[i].Name) < strings.ToLower(merged[j].Name)
	})
	return merged, nil
}

// canonicalDiscordGuildQuery accepts only Discord snowflake-shaped guild IDs
// from the query string. Invalid user-controlled values are treated as no
// selection and never reach Discord lookup/rendering paths.
func canonicalDiscordGuildQuery(r *http.Request) string {
	if r == nil || r.URL == nil {
		return ""
	}
	guildID := strings.TrimSpace(r.URL.Query().Get("discord_guild_id"))
	if !discordIDRegexp.MatchString(guildID) {
		return ""
	}
	return guildID
}
