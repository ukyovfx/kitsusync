package setup

import "testing"

func TestRecordProductionPollTracksVisibilityAndStreak(t *testing.T) {
	stats := &RuntimeStats{}
	stats.RecordProductionPoll("p1", 0)
	stats.RecordProductionPoll("p1", 0)
	if got := stats.TakeStallNotification("p1"); got {
		t.Fatal("stall notification fired before three consecutive zero polls")
	}
	stats.RecordProductionPoll("p1", 0)
	if !stats.TakeStallNotification("p1") {
		t.Fatal("stall notification did not fire after three consecutive zero polls")
	}
	if stats.TakeStallNotification("p1") {
		t.Fatal("stall notification fired twice for the same stall episode")
	}
	// A poll with tasks clears the streak and re-arms the alert.
	stats.RecordProductionPoll("p1", 4)
	if stats.TakeStallNotification("p1") {
		t.Fatal("stall notification fired right after tasks were observed")
	}
	snapshot := stats.ProductionPollStats()
	stat, ok := snapshot["p1"]
	if !ok || stat.TaskCount != 4 || stat.ZeroStreak != 0 || stat.StallNotified {
		t.Fatalf("unexpected production poll stat: %+v ok=%v", stat, ok)
	}
	if stat.LastSuccessAt.IsZero() {
		t.Fatal("last polling success time was not recorded")
	}
}

func TestTakeStallNotificationUnknownProductionIsQuiet(t *testing.T) {
	stats := &RuntimeStats{}
	if stats.TakeStallNotification("never-polled") {
		t.Fatal("unknown production reported a stall")
	}
	if stats.TakeFetchFailureNotification("never-polled") {
		t.Fatal("unknown production reported a fetch failure")
	}
}

func TestReleaseNotificationStopsAfterMaxRetries(t *testing.T) {
	stats := &RuntimeStats{}
	for i := 0; i < 3; i++ {
		stats.RecordProductionPoll("p1", 0)
	}
	taken := 0
	for i := 0; i < MaxOpsAlertRetries+5; i++ {
		if stats.TakeStallNotification("p1") {
			taken++
			stats.ReleaseStallNotification("p1")
		}
	}
	if taken != MaxOpsAlertRetries {
		t.Fatalf("stall alert attempted %d times, want %d", taken, MaxOpsAlertRetries)
	}
	// A poll with tasks ends the episode and resets the budget.
	stats.RecordProductionPoll("p1", 2)
	for i := 0; i < 3; i++ {
		stats.RecordProductionPoll("p1", 0)
	}
	if !stats.TakeStallNotification("p1") {
		t.Fatal("stall alert did not re-arm for a new episode")
	}
}

func TestRecordProductionFetchFailureStreakAndReset(t *testing.T) {
	stats := &RuntimeStats{}
	stats.RecordProductionFetchFailure("p1")
	stats.RecordProductionFetchFailure("p1")
	if stats.TakeFetchFailureNotification("p1") {
		t.Fatal("fetch failure notification fired before three consecutive failures")
	}
	stats.RecordProductionFetchFailure("p1")
	if !stats.TakeFetchFailureNotification("p1") {
		t.Fatal("fetch failure notification did not fire after three consecutive failures")
	}
	if stats.TakeFetchFailureNotification("p1") {
		t.Fatal("fetch failure notification fired twice for the same episode")
	}
	// Further failures in the same episode must not re-fire.
	stats.RecordProductionFetchFailure("p1")
	if stats.TakeFetchFailureNotification("p1") {
		t.Fatal("fetch failure notification re-fired on fourth consecutive failure")
	}
	// A successful fetch (even with 0 tasks) resets the failure streak and re-arms.
	stats.RecordProductionPoll("p1", 0)
	snapshot := stats.ProductionPollStats()
	stat, ok := snapshot["p1"]
	if !ok || stat.FetchFailureStreak != 0 || stat.FetchFailureNotified {
		t.Fatalf("expected fetch failure state reset after successful poll, got %+v ok=%v", stat, ok)
	}
	// After reset, three new consecutive failures fire again once.
	stats.RecordProductionFetchFailure("p1")
	stats.RecordProductionFetchFailure("p1")
	if stats.TakeFetchFailureNotification("p1") {
		t.Fatal("fetch failure notification fired before three failures after reset")
	}
	stats.RecordProductionFetchFailure("p1")
	if !stats.TakeFetchFailureNotification("p1") {
		t.Fatal("fetch failure notification did not re-fire after reset and three new failures")
	}
}
