package model

import (
	"encoding/json"
	"strings"

	"gorm.io/gorm"
)

// SettingTeamHiddenPersonIDs is the settings key storing the studio-wide list
// of Kitsu person IDs hidden from the Production Team tab display.
const SettingTeamHiddenPersonIDs = "team.hidden_person_ids"

// HiddenTeamPersonIDs returns the deduplicated list of hidden Kitsu person IDs.
// Invalid or missing JSON is treated as an empty list.
func HiddenTeamPersonIDs(db *gorm.DB) []string {
	if db == nil {
		return nil
	}
	raw := strings.TrimSpace(GetSetting(db, SettingTeamHiddenPersonIDs))
	if raw == "" {
		return nil
	}
	var decoded []string
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil
	}
	seen := make(map[string]struct{}, len(decoded))
	ids := make([]string, 0, len(decoded))
	for _, id := range decoded {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

// HiddenTeamPersonIDSet returns a lookup set of hidden Kitsu person IDs.
func HiddenTeamPersonIDSet(db *gorm.DB) map[string]bool {
	ids := HiddenTeamPersonIDs(db)
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// AddHiddenTeamPersonID adds personID to the hidden team person list if not already present.
func AddHiddenTeamPersonID(db *gorm.DB, personID string) error {
	personID = strings.TrimSpace(personID)
	if db == nil || personID == "" {
		return nil
	}
	ids := HiddenTeamPersonIDs(db)
	for _, existing := range ids {
		if existing == personID {
			return nil
		}
	}
	ids = append(ids, personID)
	encoded, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return SetSettingWithError(db, SettingTeamHiddenPersonIDs, string(encoded))
}

// RemoveHiddenTeamPersonID removes personID from the hidden team person list.
// Removing an absent or empty ID is a no-op.
func RemoveHiddenTeamPersonID(db *gorm.DB, personID string) error {
	personID = strings.TrimSpace(personID)
	if db == nil || personID == "" {
		return nil
	}
	ids := HiddenTeamPersonIDs(db)
	filtered := make([]string, 0, len(ids))
	found := false
	for _, existing := range ids {
		if existing == personID {
			found = true
			continue
		}
		filtered = append(filtered, existing)
	}
	if !found {
		return nil
	}
	encoded, err := json.Marshal(filtered)
	if err != nil {
		return err
	}
	return SetSettingWithError(db, SettingTeamHiddenPersonIDs, string(encoded))
}
