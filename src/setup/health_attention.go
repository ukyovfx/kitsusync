package setup

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"app/src/model"
)

// livenessThreshold is how long the system status tolerates silence from the
// poll loop before it asks for a review: ten poll intervals, but never less
// than ten minutes, so a short interval does not cry wolf during a restart.
func livenessThreshold(pollInterval time.Duration) time.Duration {
	threshold := 10 * pollInterval
	if threshold < 10*time.Minute {
		threshold = 10 * time.Minute
	}
	return threshold
}

// pollStale reports whether the last successful poll is older than the
// liveness threshold. A poll that has never succeeded is not stale; the
// status shows it as never run instead.
func pollStale(lastPoll, now time.Time, pollInterval time.Duration) bool {
	if lastPoll.IsZero() {
		return false
	}
	return now.Sub(lastPoll) > livenessThreshold(pollInterval)
}

// lastKitsuFetchSuccess returns the newest successful Kitsu API observation.
func lastKitsuFetchSuccess(stats RuntimeSnapshot) (time.Time, bool) {
	var latest time.Time
	found := false
	for _, observation := range stats.APIObservations["kitsu"] {
		if !observation.Success {
			continue
		}
		if !found || observation.At.After(latest) {
			latest = observation.At
			found = true
		}
	}
	return latest, found
}

// livenessRow renders one last-success row of the liveness table.
func livenessRow(lang, label string, at time.Time, known bool, pillClass, pillLabel string) string {
	when := tr(lang, "health.never")
	if known {
		when = time.Since(at).Round(time.Second).String() + " " + tr(lang, "health.ago")
	}
	return fmt.Sprintf(`<tr><th scope="row" class="mobile-card-lead"><span class="mobile-card-lead-label" data-label="%s">%s</span></th><td data-label="%s"><span class="status-pill %s" role="status">%s</span></td><td data-label="%s">%s</td></tr>`,
		esc(tr(lang, "health.stage")), esc(label), esc(tr(lang, "health.state")), esc(pillClass), esc(pillLabel), esc(tr(lang, "health.last_success")), esc(when))
}

// renderLivenessSection shows when the poll loop, the Kitsu fetch and the
// Discord send last succeeded. A poll success older than the liveness
// threshold is marked as needing review: a silent poller is exactly the
// failure this page exists to catch.
func renderLivenessSection(lang string, stats RuntimeSnapshot, pollInterval time.Duration) string {
	stale := pollStale(stats.LastPollTime, time.Now(), pollInterval)
	pollPillClass, pollPillLabel := "ok", tr(lang, "health.ok")
	if stats.LastPollTime.IsZero() {
		pollPillClass, pollPillLabel = "warning", tr(lang, "health.never_run")
	} else if stale {
		pollPillClass, pollPillLabel = "bad", tr(lang, "status.needs_review")
	}
	kitsuAt, kitsuKnown := lastKitsuFetchSuccess(stats)
	kitsuPillClass, kitsuPillLabel := "ok", tr(lang, "health.ok")
	if !kitsuKnown {
		kitsuPillClass, kitsuPillLabel = "warning", tr(lang, "health.unconfirmed")
	}
	sendKnown := !stats.LastSendSuccessTime.IsZero()
	sendPillClass, sendPillLabel := "ok", tr(lang, "health.ok")
	if !sendKnown {
		sendPillClass, sendPillLabel = "warning", tr(lang, "health.never_run")
	}
	rows := strings.Join([]string{
		livenessRow(lang, tr(lang, "health.polling"), stats.LastPollTime, !stats.LastPollTime.IsZero(), pollPillClass, pollPillLabel),
		livenessRow(lang, tr(lang, "health.kitsu_fetch"), kitsuAt, kitsuKnown, kitsuPillClass, kitsuPillLabel),
		livenessRow(lang, tr(lang, "health.discord_send"), stats.LastSendSuccessTime, sendKnown, sendPillClass, sendPillLabel),
	}, "")
	headerPill := ""
	if stale {
		headerPill = `<span class="status-pill bad" role="status">` + esc(tr(lang, "status.needs_review")) + `</span>`
	}
	table := `<table class="data-table mobile-card-table health-status-table" aria-label="` + esc(tr(lang, "health.last_success_times")) + `"><thead><tr><th scope="col">` + esc(tr(lang, "health.stage")) + `</th><th scope="col">` + esc(tr(lang, "health.state")) + `</th><th scope="col">` + esc(tr(lang, "health.last_success")) + `</th></tr></thead><tbody>` + rows + `</tbody></table>`
	return `<section class="section-card glass liveness" aria-labelledby="liveness-title"><div class="page-heading"><div><h2 id="liveness-title">` + esc(tr(lang, "health.liveness")) + `</h2><p class="hint">` + esc(tr(lang, "health.when_polling_the_kitsu_fetch_and")) + `</p></div>` + headerPill + `</div>` + table + `</section>`
}

// renderHandoffAttentionSection lists the handoff outcomes an operator
// should look at: handoffs that fell back to the Production's admins because
// the receiving task had no assignee. (The suspicious-shelf check was
// abolished with the publish detector, redesign core v2: route mistakes are
// now caught by the save-time validation and the decision log.)
// It renders nothing when there is nothing to review.
func renderHandoffAttentionSection(lang string, db *gorm.DB) string {
	if db == nil {
		return ""
	}
	fallbackCount, err := model.CountFallbackHandoffEvents(db)
	if err != nil || fallbackCount == 0 {
		return ""
	}
	var body strings.Builder
	body.WriteString(`<p class="hint">` + esc(trf(lang, "health.handoffs_sent_to_the_admins_because", fallbackCount)) + `</p>`)
	if recent, err := model.FallbackHandoffEvents(db, 5); err == nil && len(recent) > 0 {
		var items []string
		for _, event := range recent {
			label := event.EntityName + " (" + event.SourceTaskTypeName
			if strings.TrimSpace(event.ProductType) != "" {
				label += " × " + event.ProductType
			}
			label += " → " + event.NotifyTaskTypeName + ")"
			items = append(items, `<li>`+esc(label)+`</li>`)
		}
		body.WriteString(`<ul class="handoff-fallback-list">` + strings.Join(items, "") + `</ul>`)
	}
	return `<section class="section-card glass handoff-attention" aria-labelledby="handoff-attention-title"><div class="page-heading"><div><h2 id="handoff-attention-title">` + esc(tr(lang, "health.handoff_items_to_review")) + `</h2><p class="hint">` + esc(tr(lang, "health.handoffs_that_fell_back_to_the")) + `</p></div></div>` + body.String() + `</section>`
}
