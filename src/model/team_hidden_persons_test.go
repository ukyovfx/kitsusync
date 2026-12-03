package model

import (
	"reflect"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func teamHiddenPersonsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Setting{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestHiddenTeamPersonIDsLifecycle(t *testing.T) {
	db := teamHiddenPersonsTestDB(t)

	// Invalid JSON returns empty list without error.
	SetSetting(db, SettingTeamHiddenPersonIDs, "{not-valid-json")
	if got := HiddenTeamPersonIDs(db); len(got) != 0 {
		t.Fatalf("expected empty list for invalid JSON, got %v", got)
	}

	// Add, dedupe, and ignore empty IDs.
	if err := AddHiddenTeamPersonID(db, "  "); err != nil {
		t.Fatalf("unexpected error on empty add: %v", err)
	}
	if err := AddHiddenTeamPersonID(db, "person-1"); err != nil {
		t.Fatalf("add person-1: %v", err)
	}
	if err := AddHiddenTeamPersonID(db, "person-2"); err != nil {
		t.Fatalf("add person-2: %v", err)
	}
	if err := AddHiddenTeamPersonID(db, " person-1 "); err != nil {
		t.Fatalf("dedupe person-1: %v", err)
	}
	want := []string{"person-1", "person-2"}
	if got := HiddenTeamPersonIDs(db); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// Remove absent ID is a no-op.
	if err := RemoveHiddenTeamPersonID(db, "person-missing"); err != nil {
		t.Fatalf("remove absent: %v", err)
	}
	if got := HiddenTeamPersonIDs(db); !reflect.DeepEqual(got, want) {
		t.Fatalf("after absent remove: got %v, want %v", got, want)
	}

	// Remove existing IDs.
	if err := RemoveHiddenTeamPersonID(db, "person-1"); err != nil {
		t.Fatalf("remove person-1: %v", err)
	}
	if got := HiddenTeamPersonIDs(db); !reflect.DeepEqual(got, []string{"person-2"}) {
		t.Fatalf("after remove person-1: got %v", got)
	}
	if err := RemoveHiddenTeamPersonID(db, "person-2"); err != nil {
		t.Fatalf("remove person-2: %v", err)
	}
	if got := HiddenTeamPersonIDs(db); len(got) != 0 {
		t.Fatalf("expected empty list after removing all, got %v", got)
	}
}
