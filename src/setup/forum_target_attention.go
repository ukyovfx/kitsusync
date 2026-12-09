package setup

import (
	"app/src/model"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	// ForumTargetProblemsSettingPrefix stores startup ValidateForumTargets problems per Production.
	ForumTargetProblemsSettingPrefix = "forum.target_problems."
	// DigestUndeliveredSettingPrefix stores morning digest deliveries discarded past the catch-up deadline.
	DigestUndeliveredSettingPrefix = "digest.undelivered."
)

// ForumTargetProblemRecord is the persisted JSON payload for ValidateForumTargets results.
type ForumTargetProblemRecord struct {
	Problems  []string `json:"problems"`
	CheckedAt string   `json:"checked_at,omitempty"`
}

// ForumTargetProblem describes stored forum target validation problems for one Production.
type ForumTargetProblem struct {
	ProductionID   string
	ProductionName string
	Problems       []string
	CheckedAt      string
}

// DigestUndeliveredRecord is the persisted JSON payload for a day's discarded digest recipients.
type DigestUndeliveredRecord struct {
	ProductionID   string `json:"production_id,omitempty"`
	ProductionName string `json:"production_name,omitempty"`
	Date           string `json:"date"`
	UnsentCount    int    `json:"unsent_count"`
}

// LoadAllForumTargetProblems returns stored ValidateForumTargets problems for all active Productions.
func LoadAllForumTargetProblems(db *gorm.DB) []ForumTargetProblem {
	if db == nil {
		return nil
	}
	var out []ForumTargetProblem
	for _, project := range model.ListProjects(db) {
		pid := strings.TrimSpace(project.KitsuProjectID)
		if project.ValidationOnly || pid == "" {
			continue
		}
		raw := strings.TrimSpace(model.GetSetting(db, ForumTargetProblemsSettingPrefix+pid))
		if raw == "" {
			continue
		}
		var rec ForumTargetProblemRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			var list []string
			if listErr := json.Unmarshal([]byte(raw), &list); listErr != nil {
				continue
			}
			rec.Problems = list
		}
		if len(rec.Problems) == 0 {
			continue
		}
		out = append(out, ForumTargetProblem{
			ProductionID:   pid,
			ProductionName: project.Name,
			Problems:       rec.Problems,
			CheckedAt:      rec.CheckedAt,
		})
	}
	return out
}

// LoadTodayDigestUndelivered returns digest undelivered records for the given JST date (YYYY-MM-DD).
func LoadTodayDigestUndelivered(db *gorm.DB, today string) []DigestUndeliveredRecord {
	if db == nil || strings.TrimSpace(today) == "" {
		return nil
	}
	var out []DigestUndeliveredRecord
	for _, project := range model.ListProjects(db) {
		pid := strings.TrimSpace(project.KitsuProjectID)
		if project.ValidationOnly || pid == "" {
			continue
		}
		raw := strings.TrimSpace(model.GetSetting(db, DigestUndeliveredSettingPrefix+pid))
		if raw == "" {
			continue
		}
		var rec DigestUndeliveredRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			continue
		}
		if rec.Date != today || rec.UnsentCount <= 0 {
			continue
		}
		if rec.ProductionID == "" {
			rec.ProductionID = pid
		}
		if rec.ProductionName == "" {
			rec.ProductionName = project.Name
		}
		out = append(out, rec)
	}
	return out
}

func currentJSTDateString() string {
	jst := time.FixedZone("JST", 9*60*60)
	return time.Now().In(jst).Format("2006-01-02")
}

func renderForumValidationSection(lang string, r *http.Request, db *gorm.DB) string {
	groups := LoadAllForumTargetProblems(db)
	if len(groups) == 0 {
		return ""
	}
	var rows strings.Builder
	for _, group := range groups {
		name := strings.TrimSpace(group.ProductionName)
		if name == "" {
			name = group.ProductionID
		}
		forumURL := withLang("/bot/admin/forum?project="+url.QueryEscape(group.ProductionID), r)
		for _, prob := range group.Problems {
			rows.WriteString(`<div class="current-problem-row"><span class="dot" aria-hidden="true"></span><div class="body"><strong>` + esc(name) + `</strong>: ` + esc(prob) + `</div><a class="linkbtn" href="` + esc(forumURL) + `">` + esc(tr(lang, "diagnostics.forum_settings")) + `</a></div>`)
		}
	}
	return `<section class="section-card glass forum-validation-problems" aria-labelledby="forum-validation-title"><div class="page-heading"><div><h2 id="forum-validation-title">` + esc(tr(lang, "health.forum_validation_title")) + `</h2><p class="hint">` + esc(tr(lang, "health.forum_validation_hint")) + `</p></div></div>` + rows.String() + `</section>`
}

func renderDigestUndeliveredSection(lang string, r *http.Request, db *gorm.DB) string {
	items := LoadTodayDigestUndelivered(db, currentJSTDateString())
	if len(items) == 0 {
		return ""
	}
	var rows strings.Builder
	for _, item := range items {
		name := strings.TrimSpace(item.ProductionName)
		if name == "" {
			name = item.ProductionID
		}
		detail := fmt.Sprintf("%s: %s", name, trf(lang, "health.digest_undelivered_count", item.UnsentCount))
		rows.WriteString(`<div class="current-problem-row"><span class="dot" aria-hidden="true"></span><div class="body">` + esc(detail) + `</div></div>`)
	}
	return `<section class="section-card glass digest-undelivered" aria-labelledby="digest-undelivered-title"><div class="page-heading"><div><h2 id="digest-undelivered-title">` + esc(tr(lang, "health.digest_undelivered_title")) + `</h2><p class="hint">` + esc(tr(lang, "health.digest_undelivered_hint")) + `</p></div></div>` + rows.String() + `</section>`
}

func renderHealthAttentionSections(lang string, r *http.Request, db *gorm.DB) string {
	return renderForumValidationSection(lang, r, db) + renderDigestUndeliveredSection(lang, r, db)
}

func injectHealthAttentionSections(htmlBody, extra string) string {
	if extra == "" {
		return htmlBody
	}
	const marker = `</div><script data-system-status-refresh>`
	if strings.Contains(htmlBody, marker) {
		return strings.Replace(htmlBody, marker, extra+marker, 1)
	}
	if strings.Contains(htmlBody, `</main>`) {
		return strings.Replace(htmlBody, `</main>`, extra+`</main>`, 1)
	}
	return htmlBody + extra
}

type healthResponseBuffer struct {
	header http.Header
	code   int
	body   strings.Builder
}

func newHealthResponseBuffer() *healthResponseBuffer {
	return &healthResponseBuffer{header: make(http.Header), code: http.StatusOK}
}

func (b *healthResponseBuffer) Header() http.Header         { return b.header }
func (b *healthResponseBuffer) WriteHeader(statusCode int)  { b.code = statusCode }
func (b *healthResponseBuffer) Write(p []byte) (int, error) { return b.body.Write(p) }
