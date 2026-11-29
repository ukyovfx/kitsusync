package setup

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// handoffDirectoryMember is the slice of a cached Guild member list body the
// admin fallback needs: the Discord user ID and that member's role IDs.
type handoffDirectoryMember struct {
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	Roles []string `json:"roles"`
}

// handoffDirectoryRole is the slice of a cached Guild role list body the admin
// fallback needs: the role ID and its permission bitfield.
type handoffDirectoryRole struct {
	ID          string `json:"id"`
	Permissions string `json:"permissions"`
}

// GuildAdministratorDiscordIDs resolves the Guild members whose roles carry
// the Discord Administrator permission, so the handoff and forum admin
// fallbacks only reach people who can actually run the server. It returns
// cached member and role snapshots immediately when present (refreshing stale
// entries in the background), fetches live when either snapshot is missing,
// and resolves to nil if a live fetch fails or zero administrators exist.
func GuildAdministratorDiscordIDs(guildID, botToken string) []string {
	guildID = strings.TrimSpace(guildID)
	token := strings.TrimSpace(botToken)
	if !isDiscordSnowflake(guildID) {
		return nil
	}
	membersBody, membersStatus, err := guildMemberListCache.getOrRefresh(guildID, token)
	if err != nil || membersStatus >= http.StatusBadRequest || len(membersBody) == 0 {
		return nil
	}
	rolesBody, rolesStatus, err := guildRoleListCache.getOrRefresh(guildID, token)
	if err != nil || rolesStatus >= http.StatusBadRequest || len(rolesBody) == 0 {
		return nil
	}
	var directoryMembers []handoffDirectoryMember
	if err := json.Unmarshal(membersBody, &directoryMembers); err != nil {
		return nil
	}
	var directoryRoles []handoffDirectoryRole
	if err := json.Unmarshal(rolesBody, &directoryRoles); err != nil {
		return nil
	}
	// Unreadable permission bits degrade to "not judgeable": the role grants
	// no provable admin, so members holding only it fall off.
	permissionBits := make(map[string]uint64, len(directoryRoles))
	for _, role := range directoryRoles {
		id := strings.TrimSpace(role.ID)
		if !isDiscordSnowflake(id) {
			continue
		}
		bits, err := strconv.ParseUint(strings.TrimSpace(role.Permissions), 10, 64)
		if err != nil {
			continue
		}
		permissionBits[id] = bits
	}
	// The @everyone role shares the Guild's ID, so its bits apply to every
	// member before any role check.
	base := permissionBits[guildID]
	seen := make(map[string]struct{}, len(directoryMembers))
	admins := make([]string, 0, len(directoryMembers))
	for _, member := range directoryMembers {
		id := strings.TrimSpace(member.User.ID)
		if !isDiscordSnowflake(id) {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		if base&discordPermissionAdministrator != 0 || memberHoldsAdministrator(member.Roles, permissionBits) {
			seen[id] = struct{}{}
			admins = append(admins, id)
		}
	}
	sort.Strings(admins)
	return admins
}

// memberHoldsAdministrator reports whether one of the member's known roles
// carries the Administrator bit; unknown role IDs (e.g. deleted since the
// snapshot) prove nothing and fall off.
func memberHoldsAdministrator(roleIDs []string, permissionBits map[string]uint64) bool {
	for _, roleID := range roleIDs {
		if permissionBits[roleID]&discordPermissionAdministrator != 0 {
			return true
		}
	}
	return false
}
