package setup

import (
	"sync"
	"time"
)

const maxAPIObservations = 20

// APIObservation is a redacted, in-memory record of one external API health check.
// It deliberately contains no URL, credential, request, or response data.
type APIObservation struct {
	At             time.Time
	Duration       time.Duration
	Success        bool
	Classification string
}

// RuntimeStats tracks live operational metrics updated each polling cycle.
// Resets on app restart — acceptable for small-team self-hosted deployments.
type RuntimeStats struct {
	mu sync.RWMutex

	StartTime time.Time

	PollCount         int64
	LastPollTime      time.Time
	LastPollTaskCount int
	LastPollDuration  time.Duration
	LastPollErr       string

	SendSuccessTotal int64
	SendFailureTotal int64
	LastSendTime     time.Time
	// LastSendSuccessTime ignores failed attempts, so the system status can
	// show the last time Discord actually accepted a message.
	LastSendSuccessTime time.Time

	webhookFailures map[string]int64
	webhookLastErr  map[string]string
	webhookLastSend map[string]time.Time
	apiObservations map[string][]APIObservation
	productionPolls map[string]*ProductionPollStat
	// unroutedTypeAlerts bounds the retries of the unrouted Task Type ops
	// alerts, keyed by the persistent settings marker.
	unroutedTypeAlerts map[string]*unroutedTaskTypeAlertState
}

// Stats is the singleton runtime stats instance used by main.go and the health handler.
var Stats = &RuntimeStats{
	StartTime:       time.Now(),
	webhookFailures: make(map[string]int64),
	webhookLastErr:  make(map[string]string),
	webhookLastSend: make(map[string]time.Time),
	apiObservations: make(map[string][]APIObservation),
}

// RecordAPIObservation adds one bounded, secret-safe observation for a service.
func (s *RuntimeStats) RecordAPIObservation(service string, started time.Time, success bool, classification string) {
	finished := time.Now()
	s.RecordAPIObservationAt(service, finished, finished.Sub(started), success, classification)
}

// RecordAPIObservationAt stores a probe duration at the shared monitoring-cycle timestamp.
func (s *RuntimeStats) RecordAPIObservationAt(service string, sampledAt time.Time, duration time.Duration, success bool, classification string) {
	s.RecordAPIObservationBatch(map[string]APIObservation{
		service: {At: sampledAt, Duration: duration, Success: success, Classification: classification},
	})
}

// RecordAPIObservationBatch appends one complete monitoring cycle atomically.
func (s *RuntimeStats) RecordAPIObservationBatch(observations map[string]APIObservation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.apiObservations == nil {
		s.apiObservations = make(map[string][]APIObservation)
	}
	for service, observation := range observations {
		if service == "" {
			continue
		}
		items := append(s.apiObservations[service], observation)
		if len(items) > maxAPIObservations {
			items = items[len(items)-maxAPIObservations:]
		}
		s.apiObservations[service] = items
	}
}

// ProductionPollStat is the per-production polling visibility snapshot.
// TaskCount is the raw number of tasks the bot observed for the production in
// the most recent successful poll, before any age filtering.
type ProductionPollStat struct {
	LastSuccessAt        time.Time
	TaskCount            int
	ZeroStreak           int
	StallNotified        bool
	FetchFailureStreak   int
	FetchFailureNotified bool
	// StallNotifyFailures and FetchFailureNotifyFailures count failed deliveries
	// within the current episode so re-arming stops at MaxOpsAlertRetries.
	StallNotifyFailures        int
	FetchFailureNotifyFailures int
}

// MaxOpsAlertRetries caps how many times a failed one-shot ops alert is
// re-armed within one episode, so a dead destination is not retried (and
// warned about) on every poll indefinitely.
const MaxOpsAlertRetries = 10

// unroutedTaskTypeAlertState is the in-memory delivery state of the one-shot
// alert for one unrouted Task Type. The persistent "already told" marker lives
// in the settings table and defines the episode; this only bounds retries and
// keeps a missing destination from being warned about on every poll.
type unroutedTaskTypeAlertState struct {
	deliveryFailures    int
	noDestinationWarned bool
}

// unroutedTaskTypeAlert locks the map for key, creating its state on first use.
func (s *RuntimeStats) unroutedTaskTypeAlert(key string) *unroutedTaskTypeAlertState {
	if s.unroutedTypeAlerts == nil {
		s.unroutedTypeAlerts = make(map[string]*unroutedTaskTypeAlertState)
	}
	state, ok := s.unroutedTypeAlerts[key]
	if !ok {
		state = &unroutedTaskTypeAlertState{}
		s.unroutedTypeAlerts[key] = state
	}
	return state
}

// AllowUnroutedTaskTypeAttempt reports whether the unrouted Task Type alert may
// be sent again. It stops after MaxOpsAlertRetries failed deliveries, like the
// stall and fetch-failure alerts give up on a dead destination.
func (s *RuntimeStats) AllowUnroutedTaskTypeAttempt(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unroutedTaskTypeAlert(key).deliveryFailures < MaxOpsAlertRetries
}

// RecordUnroutedTaskTypeDeliveryFailure counts one failed delivery, so the
// retry on the next poll stays bounded.
func (s *RuntimeStats) RecordUnroutedTaskTypeDeliveryFailure(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unroutedTaskTypeAlert(key).deliveryFailures++
}

// ClearUnroutedTaskTypeDeliveryFailures resets the failure count after a
// delivery was accepted, so a later episode (the route is removed again) starts
// with the full retry budget.
func (s *RuntimeStats) ClearUnroutedTaskTypeDeliveryFailures(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.unroutedTaskTypeAlert(key)
	state.deliveryFailures = 0
	state.noDestinationWarned = false
}

// TakeUnroutedTaskTypeNoDestinationWarning reports, once per Task Type, whether
// the missing-destination warning should be logged. There is nothing to retry
// without a destination, so the warning is not repeated every poll — the same
// rule the stall and fetch-failure alerts follow.
func (s *RuntimeStats) TakeUnroutedTaskTypeNoDestinationWarning(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.unroutedTaskTypeAlert(key)
	if state.noDestinationWarned {
		return false
	}
	state.noDestinationWarned = true
	return true
}

// RecordProductionPoll updates per-production polling visibility after one
// successful poll cycle. A zero count advances the consecutive-zero streak;
// a non-zero count clears both the streak and any prior stall notification.
// Any successful fetch clears the consecutive fetch-failure streak and re-arms
// its alert.
func (s *RuntimeStats) RecordProductionPoll(productionID string, taskCount int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.productionPolls == nil {
		s.productionPolls = make(map[string]*ProductionPollStat)
	}
	stat, ok := s.productionPolls[productionID]
	if !ok {
		stat = &ProductionPollStat{}
		s.productionPolls[productionID] = stat
	}
	stat.LastSuccessAt = time.Now()
	stat.TaskCount = taskCount
	stat.FetchFailureStreak = 0
	stat.FetchFailureNotified = false
	stat.FetchFailureNotifyFailures = 0
	if taskCount > 0 {
		stat.ZeroStreak = 0
		stat.StallNotified = false
		stat.StallNotifyFailures = 0
	} else {
		stat.ZeroStreak++
	}
}

// RecordProductionFetchFailure records a per-production Kitsu fetch failure
// (tasks or entities) without modifying the last successful visibility snapshot.
func (s *RuntimeStats) RecordProductionFetchFailure(productionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.productionPolls == nil {
		s.productionPolls = make(map[string]*ProductionPollStat)
	}
	stat, ok := s.productionPolls[productionID]
	if !ok {
		stat = &ProductionPollStat{}
		s.productionPolls[productionID] = stat
	}
	stat.FetchFailureStreak++
}

// TakeStallNotification reports — exactly once per stall episode — whether a
// production has been open with three consecutive zero-task polls. The flag
// clears only when the production reports tasks again.
func (s *RuntimeStats) TakeStallNotification(productionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	stat, ok := s.productionPolls[productionID]
	if !ok {
		return false
	}
	if stat.ZeroStreak >= 3 && !stat.StallNotified {
		stat.StallNotified = true
		return true
	}
	return false
}

// ReleaseStallNotification re-arms the one-shot stall alert after its delivery
// failed, so the next poll tries again. TakeStallNotification already consumed
// the flag; leaving it set would mean a failed delivery is never retried until
// the production reports tasks again. After MaxOpsAlertRetries failed
// deliveries in one episode the flag stays set and the alert is given up.
func (s *RuntimeStats) ReleaseStallNotification(productionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if stat, ok := s.productionPolls[productionID]; ok {
		stat.StallNotifyFailures++
		if stat.StallNotifyFailures < MaxOpsAlertRetries {
			stat.StallNotified = false
		}
	}
}

// TakeFetchFailureNotification reports — exactly once per failure episode —
// whether a production has failed to fetch three consecutive times (the same
// threshold as TakeStallNotification). The flag clears only after a successful
// fetch via RecordProductionPoll.
func (s *RuntimeStats) TakeFetchFailureNotification(productionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	stat, ok := s.productionPolls[productionID]
	if !ok {
		return false
	}
	if stat.FetchFailureStreak >= 3 && !stat.FetchFailureNotified {
		stat.FetchFailureNotified = true
		return true
	}
	return false
}

// ReleaseFetchFailureNotification re-arms the one-shot fetch-failure alert
// after its delivery failed, so the next poll tries again (see
// ReleaseStallNotification).
func (s *RuntimeStats) ReleaseFetchFailureNotification(productionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if stat, ok := s.productionPolls[productionID]; ok {
		stat.FetchFailureNotifyFailures++
		if stat.FetchFailureNotifyFailures < MaxOpsAlertRetries {
			stat.FetchFailureNotified = false
		}
	}
}

// ProductionPollStats returns a copy of the per-production polling snapshot.
func (s *RuntimeStats) ProductionPollStats() map[string]ProductionPollStat {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]ProductionPollStat, len(s.productionPolls))
	for id, stat := range s.productionPolls {
		out[id] = *stat
	}
	return out
}

// RecordPoll updates polling stats after one cycle completes successfully.
func (s *RuntimeStats) RecordPoll(taskCount int) {
	s.RecordPollWithDuration(taskCount, 0)
}

// RecordPollWithDuration records a successful poll and its measured duration.
func (s *RuntimeStats) RecordPollWithDuration(taskCount int, duration time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.PollCount++
	s.LastPollTime = time.Now()
	s.LastPollTaskCount = taskCount
	s.LastPollDuration = duration
	s.LastPollErr = ""
}

// RecordPollError records a failed poll cycle without updating the success counters.
func (s *RuntimeStats) RecordPollError(errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.LastPollErr = errMsg
}

// LastPollError returns the error message from the most recent failed poll cycle.
// Returns "" if the last poll succeeded or no poll has run yet.
func (s *RuntimeStats) LastPollError() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.LastPollErr
}

// RecordSend updates Discord send stats for one send batch. webhookURL is the
// per-destination key: a webhook URL, or forum.HealthKeyPrefix plus the
// Production ID for forum sends. An empty key counts toward totals only.
// A successful send to a destination clears its failure counter.
func (s *RuntimeStats) RecordSend(sentCount, failedCount int, webhookURL, errSummary string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.SendSuccessTotal += int64(sentCount)
	s.SendFailureTotal += int64(failedCount)
	if sentCount > 0 || failedCount > 0 {
		s.LastSendTime = time.Now()
	}
	if sentCount > 0 {
		s.LastSendSuccessTime = time.Now()
	}
	if webhookURL == "" {
		return
	}
	if failedCount > 0 {
		s.webhookFailures[webhookURL] += int64(failedCount)
		if errSummary != "" {
			s.webhookLastErr[webhookURL] = errSummary
		}
	}
	if sentCount > 0 {
		delete(s.webhookFailures, webhookURL)
		delete(s.webhookLastErr, webhookURL)
		s.webhookLastSend[webhookURL] = time.Now()
	}
}

// WebhookInactive returns true if the webhook URL has not sent any message for
// at least threshold duration AND the app has been running at least that long.
func (s *RuntimeStats) WebhookInactive(webhookURL string, threshold time.Duration) bool {
	if time.Since(s.StartTime) < threshold {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	lastSend, ok := s.webhookLastSend[webhookURL]
	if !ok {
		return true
	}
	return time.Since(lastSend) > threshold
}

// WebhookHealthEntry describes failure state for one webhook URL since startup.
type WebhookHealthEntry struct {
	URL          string
	FailureCount int64
	LastError    string
}

// WebhookHealthList returns webhook URLs that have recorded failures since startup.
func (s *RuntimeStats) WebhookHealthList() []WebhookHealthEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var list []WebhookHealthEntry
	for url, count := range s.webhookFailures {
		if count > 0 {
			list = append(list, WebhookHealthEntry{
				URL:          url,
				FailureCount: count,
				LastError:    s.webhookLastErr[url],
			})
		}
	}
	return list
}

// WebhookLastSend returns the time of the last successful send for a given webhook URL.
// Returns zero time if no successful send has been recorded since startup.
func (s *RuntimeStats) WebhookLastSend(webhookURL string) time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.webhookLastSend[webhookURL]
}

// RuntimeSnapshot is a point-in-time copy of all runtime metrics.
type RuntimeSnapshot struct {
	StartTime         time.Time
	PollCount         int64
	LastPollTime      time.Time
	LastPollTaskCount int
	LastPollDuration  time.Duration
	LastPollErr       string
	SendSuccessTotal  int64
	SendFailureTotal  int64
	LastSendTime      time.Time
	// LastSendSuccessTime is the last send Discord accepted.
	LastSendSuccessTime time.Time
	APIObservations     map[string][]APIObservation
}

// Snapshot returns a safe copy of current metrics.
func (s *RuntimeStats) Snapshot() RuntimeSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	observations := make(map[string][]APIObservation, len(s.apiObservations))
	for service, items := range s.apiObservations {
		observations[service] = append([]APIObservation(nil), items...)
	}
	return RuntimeSnapshot{
		StartTime:           s.StartTime,
		PollCount:           s.PollCount,
		LastPollTime:        s.LastPollTime,
		LastPollTaskCount:   s.LastPollTaskCount,
		LastPollDuration:    s.LastPollDuration,
		LastPollErr:         s.LastPollErr,
		SendSuccessTotal:    s.SendSuccessTotal,
		SendFailureTotal:    s.SendFailureTotal,
		LastSendTime:        s.LastSendTime,
		LastSendSuccessTime: s.LastSendSuccessTime,
		APIObservations:     observations,
	}
}
