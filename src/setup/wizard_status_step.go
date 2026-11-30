package setup

import (
	"app/src/api/kitsu"
	"app/src/model"
	"net/http"
	"strings"

	"gorm.io/gorm"
)

// Wizard step numbers. The task-status step sits between prerequisites and the
// Production step; every later step is one higher than before it was added.
const (
	wizardStepStatuses   = 2
	wizardStepProduction = 3
	wizardStepServer     = 4
	wizardStepPlan       = 5
	wizardStepReview     = 6
	wizardStepExecute    = 7
	wizardStepComplete   = 8
)

// wizardReturnToSetup is the form value that sends the statuses save back to
// the wizard instead of the statuses page. It is the only accepted target.
const wizardReturnToSetup = "setup_wizard"

// studioStatusAssignmentSaved reports whether an operator has saved a status →
// role assignment with at least one speaking role (waiting, retake or done).
// Policies created automatically from status names are not an assignment until
// the operator saves one, so they do not satisfy the step.
func studioStatusAssignmentSaved(db *gorm.DB) bool {
	if db == nil {
		return false
	}
	policies, err := model.LoadStudioStatusPolicies(db)
	if err != nil {
		return false
	}
	for _, policy := range policies {
		if !policy.Manual {
			continue
		}
		switch model.StatusNatureRole(policy.Nature) {
		case model.ForumRoleWFA, model.ForumRoleRetake, model.ForumRoleDone:
			return true
		}
	}
	return false
}

// wizardStatusRoleBlock is the editor's block for the wizard step. Without a
// saved assignment the name template pre-fills it, so the operator starts from
// the same classification the forum tags would otherwise use.
func wizardStatusRoleBlock(db *gorm.DB) (statusRoleBlock, error) {
	block, err := studioStatusRoleBlock(db)
	if studioStatusAssignmentSaved(db) {
		return block, err
	}
	statuses, statusErr := forumStatusLister(db)
	if statusErr != nil {
		return block, statusErr
	}
	for _, status := range statuses {
		block.roleByStatus[status.ID] = ""
	}
	for _, row := range forumTemplateStatusRolesFrom(statuses) {
		block.roleByStatus[row.StatusID] = row.Role
	}
	return block, err
}

// studioForumStatusRoles returns the forum status → role rows for a Production
// that has none saved yet. They come from the studio assignment the statuses
// page edits; without one, the name template fills them (unchanged behavior).
func studioForumStatusRoles(db *gorm.DB, statuses []kitsu.TaskStatus) []model.ProductionForumStatusRole {
	if !studioStatusAssignmentSaved(db) {
		return forumTemplateStatusRolesFrom(statuses)
	}
	block, _ := studioStatusRoleBlock(db)
	var rows []model.ProductionForumStatusRole
	for _, status := range block.statuses {
		if role := block.roleByStatus[status.id]; role != "" {
			rows = append(rows, model.ProductionForumStatusRole{StatusID: status.id, StatusName: status.name, Role: role})
		}
	}
	return rows
}

// renderWizardStatuses renders the task-status step. Until an assignment is
// saved it shows the editor (pre-filled from the name template) and no Next
// button; once saved it shows the current assignment and lets the operator
// continue, with an edit link to the same assignment.
func renderWizardStatuses(lang string, r *http.Request, db *gorm.DB) string {
	block, statusErr := wizardStatusRoleBlock(db)
	saved := studioStatusAssignmentSaved(db)
	var b strings.Builder
	b.WriteString(`<section class="section-card glass" aria-labelledby="wizard-statuses-title"><h2 id="wizard-statuses-title">` + esc(t(lang, "タスクステータス", "Task statuses")) + `</h2>`)
	b.WriteString(`<p class="hint">` + esc(t(lang, "Kitsuのタスクステータスを、フォーラム通知とタグに使う役割（確認待ち・リテイク・完了）へ割り当てます。割り当てないステータスは未割り当てのままで構いません。", "Assign Kitsu task statuses to the roles that drive forum notifications and tags (Waiting, Retake, Done). Statuses may stay unassigned.")) + `</p>`)
	if r != nil && r.URL.Query().Get("msg") == "saved" {
		b.WriteString(`<div class="notice" role="status">` + esc(t(lang, "割り当てを保存しました。", "Assignment saved.")) + `</div>`)
	}
	if len(block.statuses) == 0 {
		b.WriteString(`<p class="state-explanation" role="alert">` + esc(t(lang, "Kitsuからステータス一覧を取得できませんでした。Kitsu接続を確認して再試行してください。", "Could not load task statuses from Kitsu. Check the Kitsu connection and try again.")) + `</p>`)
		b.WriteString(`<div class="button-row"><a class="btn-ghost" href="` + esc(setupWizardURL(r, 1, "", "", false)) + `">` + esc(t(lang, "戻る", "Back")) + `</a><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot", r)) + `">` + esc(t(lang, "接続設定へ戻る", "Back to Connections")) + `</a></div></section>`)
		return b.String()
	}
	if statusErr != nil {
		b.WriteString(`<p class="field-help" role="status">` + esc(t(lang, "Kitsuのステータス一覧を取得できませんでした。保存済みのステータス設定だけを表示しています。", "Could not read the Kitsu status list. Only saved status settings are shown.")) + `</p>`)
	}
	if saved {
		b.WriteString(`<p class="state-explanation" role="status" aria-live="polite">` + esc(t(lang, "割り当て済みです。現在の割り当ては次のとおりです。変更する場合は編集を開いてください。", "The assignment is already saved. The current assignment is shown below; open the editor to change it.")) + `</p>`)
		b.WriteString(renderRoleBoxes(lang, block, false))
		b.WriteString(`<div class="button-row"><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot/statuses", r)) + `">` + esc(t(lang, "割り当てを編集", "Edit assignment")) + `</a><a class="btn" href="` + esc(setupWizardURL(r, wizardStepProduction, "", "", false)) + `">` + esc(t(lang, "次へ", "Next")) + `</a></div>`)
	} else {
		b.WriteString(`<form method="post" action="` + esc(withLang("/bot/admin/bot/statuses", r)) + `" class="section-stack">` +
			`<input type="hidden" name="action" value="save_status_roles">` +
			`<input type="hidden" name="return_to" value="` + wizardReturnToSetup + `">` +
			renderRoleBoxes(lang, block, true) +
			`<div class="button-row"><a class="btn-ghost" href="` + esc(setupWizardURL(r, 1, "", "", false)) + `">` + esc(t(lang, "戻る", "Back")) + `</a><button type="submit" class="btn">` + esc(t(lang, "割り当てを保存", "Save assignment")) + `</button></div></form>` + statusRolesEditorScript)
	}
	b.WriteString(`</section>`)
	return b.String()
}
