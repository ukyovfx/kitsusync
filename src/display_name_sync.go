package main

import (
	"app/src/api/kitsu"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"
	"context"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"
)

const displayNameSyncInterval = time.Hour

type displayNameSyncDeps struct {
	now              func() time.Time
	listGuildMembers func(guildID, botToken string) ([]setup.DiscordGuildMember, error)
	getProjectTeam   func(ctx context.Context, projectID string) ([]kitsu.Person, error)
	updatePersonName func(ctx context.Context, personID, firstName, lastName string) (kitsu.Person, error)
}

func defaultDisplayNameSyncDeps() displayNameSyncDeps {
	return displayNameSyncDeps{
		now:              time.Now,
		listGuildMembers: setup.ListGuildMembers,
		getProjectTeam:   kitsu.GetProjectTeamWithContext,
		updatePersonName: kitsu.UpdatePersonNameWithContext,
	}
}

// runDisplayNameSyncIfDue periodically syncs Kitsu display names from live
// Discord guild member display names for each linked production. Errors are
// logged with error_class and never fail or block the poll loop.
func runDisplayNameSyncIfDue(ctx context.Context, conf config.Config, db *gorm.DB) {
	runDisplayNameSyncWithDeps(ctx, conf, db, defaultDisplayNameSyncDeps())
}

func runDisplayNameSyncWithDeps(ctx context.Context, conf config.Config, db *gorm.DB, deps displayNameSyncDeps) {
	if db == nil || !model.DisplayNameSyncEnabled(db) {
		return
	}
	botToken, _, _ := getDiscordSettings(db, conf)
	if strings.TrimSpace(botToken) == "" {
		return
	}

	userMaps := model.ListUserMap(db)
	userMapByKitsuID := make(map[string]model.UserMap, len(userMaps))
	for _, um := range userMaps {
		kitsuID := strings.TrimSpace(um.KitsuID)
		discordID := strings.TrimSpace(um.DiscordID)
		if kitsuID == "" || discordID == "" {
			continue
		}
		userMapByKitsuID[kitsuID] = um
	}
	if len(userMapByKitsuID) == 0 {
		return
	}

	nowFn := deps.now
	if nowFn == nil {
		nowFn = time.Now
	}

	for _, project := range model.ListProjects(db) {
		if ctx.Err() != nil {
			return
		}
		projectID := strings.TrimSpace(project.KitsuProjectID)
		guildID := strings.TrimSpace(project.DiscordGuildID)
		if projectID == "" || project.ValidationOnly || guildID == "" {
			continue
		}

		now := nowFn()
		if lastRun, ok := model.DisplayNameSyncLastRunAt(db, projectID); ok && now.Sub(lastRun) < displayNameSyncInterval {
			continue
		}
		if err := model.SaveDisplayNameSyncLastRunAt(db, projectID, now); err != nil {
			slog.Warn("Display name sync watermark save failed", "error_class", "display_name_sync_watermark_failed", "project_id", projectID, "err", err)
		}

		members, err := deps.listGuildMembers(guildID, botToken)
		if err != nil {
			slog.Warn("Display name sync guild read failed", "error_class", "display_name_sync_guild_read_failed", "project_id", projectID, "guild_id", guildID, "err", err)
			continue
		}
		discordNamesByID := make(map[string]string, len(members))
		for _, member := range members {
			if member.User.Bot {
				continue
			}
			discordID := strings.TrimSpace(member.User.ID)
			if discordID == "" {
				continue
			}
			if name := resolveDiscordDisplayName(member); name != "" {
				discordNamesByID[discordID] = name
			}
		}

		team, err := deps.getProjectTeam(ctx, projectID)
		if err != nil {
			slog.Warn("Display name sync team read failed", "error_class", "display_name_sync_team_read_failed", "project_id", projectID, "err", err)
			continue
		}

		for _, person := range team {
			if ctx.Err() != nil {
				return
			}
			personID := strings.TrimSpace(person.ID)
			if personID == "" || person.IsBot {
				continue
			}
			um, linked := userMapByKitsuID[personID]
			if !linked {
				continue
			}
			discordName, inGuild := discordNamesByID[strings.TrimSpace(um.DiscordID)]
			if !inGuild || discordName == "" {
				continue
			}

			if strings.TrimSpace(um.DiscordDisplayName) != discordName || strings.TrimSpace(um.DiscordGuildID) != guildID {
				if err := model.UpdateUserMapDiscordIdentity(db, um.ID, guildID, discordName); err != nil {
					slog.Warn("Display name sync user_map refresh failed", "error_class", "display_name_sync_usermap_update_failed", "user_map_id", um.ID, "err", err)
				}
			}

			if kitsuPersonFullName(person) == discordName {
				continue
			}
			// A member the owner excluded keeps the name Kitsu already holds,
			// including members restored to their original name.
			if model.DisplayNameSyncMemberExcluded(db, personID) {
				continue
			}
			// Record the original name before the first overwrite so the owner
			// can restore it later; a second sync never replaces that record.
			if err := model.RecordDisplayNameSyncOriginalName(db, personID, model.DisplayNameSyncOriginalName{
				FirstName: person.FirstName,
				LastName:  person.LastName,
			}); err != nil {
				slog.Warn("Display name sync original name record failed", "error_class", "display_name_sync_original_record_failed", "project_id", projectID, "person_id", personID, "err", err)
				continue
			}

			if _, err := deps.updatePersonName(ctx, personID, discordName, ""); err != nil {
				slog.Warn("Display name sync Kitsu update failed", "error_class", "display_name_sync_kitsu_update_failed", "project_id", projectID, "person_id", personID, "err", err)
				continue
			}
			slog.Info("Synced Kitsu display name from Discord", "project_id", projectID, "person_id", personID)
		}
	}
}

func resolveDiscordDisplayName(member setup.DiscordGuildMember) string {
	for _, candidate := range []string{member.Nick, member.User.GlobalName, member.User.Username} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func kitsuPersonFullName(person kitsu.Person) string {
	first := strings.TrimSpace(person.FirstName)
	last := strings.TrimSpace(person.LastName)
	if first != "" || last != "" {
		return strings.TrimSpace(first + " " + last)
	}
	return strings.TrimSpace(person.FullName)
}
