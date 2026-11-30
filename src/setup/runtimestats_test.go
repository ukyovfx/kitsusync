package setup

import (
	"testing"
	"time"
)

func TestRuntimeMonitoringCycleRunsProbesConcurrentlyWithSharedTimestamp(t *testing.T) {
	stats := &RuntimeStats{}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	probe := func() (bool, string) {
		entered <- struct{}{}
		<-release
		return true, "success"
	}
	done := make(chan struct{})
	go func() {
		recordAPIMonitoringCycle(stats, []runtimeAPIProbe{{service: "kitsu", run: probe}, {service: "discord", run: probe}})
		close(done)
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("API probes did not begin concurrently")
		}
	}
	if snapshot := stats.Snapshot(); len(snapshot.APIObservations) != 0 {
		t.Fatal("monitoring cycle exposed one service before its peer probe completed")
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitoring cycle did not finish")
	}
	snapshot := stats.Snapshot()
	kitsu, discord := snapshot.APIObservations["kitsu"], snapshot.APIObservations["discord"]
	if len(kitsu) != 1 || len(discord) != 1 || !kitsu[0].At.Equal(discord[0].At) {
		t.Fatalf("probe cycle timestamps differ: kitsu=%#v discord=%#v", kitsu, discord)
	}
}

func TestRuntimeStatsBoundsAPIObservationsAndKeepsSecretsOut(t *testing.T) {
	stats := &RuntimeStats{StartTime: time.Now(), apiObservations: make(map[string][]APIObservation)}
	for i := 0; i < maxAPIObservations+5; i++ {
		stats.RecordAPIObservation("kitsu", time.Now(), i%2 == 0, "success")
	}
	snapshot := stats.Snapshot()
	if got := len(snapshot.APIObservations["kitsu"]); got != maxAPIObservations {
		t.Fatalf("observation history length = %d, want %d", got, maxAPIObservations)
	}
	if len(snapshot.APIObservations["kitsu"][0].Classification) == 0 {
		t.Fatal("observation classification was not retained")
	}
}

func newKeyedRuntimeStats() *RuntimeStats {
	return &RuntimeStats{
		StartTime:       time.Now(),
		webhookFailures: make(map[string]int64),
		webhookLastErr:  make(map[string]string),
		webhookLastSend: make(map[string]time.Time),
	}
}

// TestRecordSendTracksForumFailureUntilProductionSucceeds proves a forum
// failure keyed by Production shows in the health list and clears on success.
func TestRecordSendTracksForumFailureUntilProductionSucceeds(t *testing.T) {
	stats := newKeyedRuntimeStats()
	key := "forum:production-synthetic"
	stats.RecordSend(0, 1, key, "missing_destination")
	list := stats.WebhookHealthList()
	if len(list) != 1 || list[0].URL != key || list[0].FailureCount != 1 || list[0].LastError != "missing_destination" {
		t.Fatalf("health list = %+v, want one failure for %s", list, key)
	}
	stats.RecordSend(1, 0, key, "")
	if list := stats.WebhookHealthList(); len(list) != 0 {
		t.Fatalf("health list after a successful send = %+v, want empty", list)
	}
}

// TestRecordSendEmptyKeyCountsTotalsWithoutBogusEntry proves a send with no
// destination key still moves the totals but creates no per-key entry.
func TestRecordSendEmptyKeyCountsTotalsWithoutBogusEntry(t *testing.T) {
	stats := newKeyedRuntimeStats()
	stats.RecordSend(1, 0, "", "")
	stats.RecordSend(0, 1, "", "boom")
	if list := stats.WebhookHealthList(); len(list) != 0 {
		t.Fatalf("health list = %+v, want no entries for an empty key", list)
	}
	if len(stats.webhookLastSend) != 0 || len(stats.webhookFailures) != 0 {
		t.Fatalf("per-key state created for an empty key: sends=%v failures=%v", stats.webhookLastSend, stats.webhookFailures)
	}
	if snapshot := stats.Snapshot(); snapshot.SendSuccessTotal != 1 || snapshot.SendFailureTotal != 1 {
		t.Fatalf("totals = (%d success, %d failure), want (1, 1)", snapshot.SendSuccessTotal, snapshot.SendFailureTotal)
	}
}

func TestRecordSendTotalsReachSnapshot(t *testing.T) {
	stats := &RuntimeStats{StartTime: time.Now()}
	before := stats.Snapshot()
	stats.RecordSend(2, 0, "", "")
	stats.RecordSend(0, 1, "", "boom")
	after := stats.Snapshot()
	if got := after.SendSuccessTotal - before.SendSuccessTotal; got != 2 {
		t.Fatalf("SendSuccessTotal delta = %d, want 2", got)
	}
	if got := after.SendFailureTotal - before.SendFailureTotal; got != 1 {
		t.Fatalf("SendFailureTotal delta = %d, want 1", got)
	}
	if after.LastSendTime.IsZero() {
		t.Fatal("LastSendTime was not set")
	}
}
