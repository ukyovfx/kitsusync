package main

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMigrateApplicationSchemaCreatesPerformanceIndexes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := migrateApplicationSchema(db); err != nil {
		t.Fatalf("initial migrateApplicationSchema: %v", err)
	}
	// Simulate an existing v1.0.0 database where idx_forum_outbox_task_claim
	// was created without the state column.
	if err := db.Exec(`DROP INDEX IF EXISTS idx_forum_outbox_task_claim`).Error; err != nil {
		t.Fatalf("drop idx_forum_outbox_task_claim: %v", err)
	}
	if err := db.Exec(`CREATE INDEX idx_forum_outbox_task_claim ON forum_outbox (task_id, id)`).Error; err != nil {
		t.Fatalf("seed legacy idx_forum_outbox_task_claim: %v", err)
	}

	if err := migrateApplicationSchema(db); err != nil {
		t.Fatalf("migrateApplicationSchema: %v", err)
	}

	indexCols := func(indexName string) []string {
		var rows []struct {
			Seqno int    `gorm:"column:seqno"`
			Name  string `gorm:"column:name"`
		}
		if err := db.Raw("PRAGMA index_info('" + indexName + "')").Scan(&rows).Error; err != nil {
			t.Fatalf("pragma index_info %s: %v", indexName, err)
		}
		cols := make([]string, len(rows))
		for i, r := range rows {
			cols[i] = r.Name
		}
		return cols
	}

	gotOutbox := indexCols("idx_forum_outbox_task_claim")
	wantOutbox := []string{"task_id", "state", "id"}
	if len(gotOutbox) != len(wantOutbox) || gotOutbox[0] != wantOutbox[0] || gotOutbox[1] != wantOutbox[1] || gotOutbox[2] != wantOutbox[2] {
		t.Fatalf("idx_forum_outbox_task_claim columns = %v, want %v", gotOutbox, wantOutbox)
	}

	gotDiag := indexCols("idx_notification_routing_diagnoses_prod_created")
	wantDiag := []string{"production_id", "created_at"}
	if len(gotDiag) != len(wantDiag) || gotDiag[0] != wantDiag[0] || gotDiag[1] != wantDiag[1] {
		t.Fatalf("idx_notification_routing_diagnoses_prod_created columns = %v, want %v", gotDiag, wantDiag)
	}
}
