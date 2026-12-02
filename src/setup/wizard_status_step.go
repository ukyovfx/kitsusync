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
	b.WriteString(`<section class="section-card glass" aria-labelledby="wizard-statuses-title"><h2 id="wizard-statuses-title">` + esc(tr(lang, "common.task_statuses")) + `</h2>`)
	b.WriteString(`<p class="hint">` + esc(tr(lang, "wizard.assign_kitsu_task_statuses_to_the")) + `</p>`)
	if r != nil && r.URL.Query().Get("msg") == "saved" {
		b.WriteString(`<div class="notice" role="status">` + esc(tr(lang, "wizard.assignment_saved")) + `</div>`)
	}
	if len(block.statuses) == 0 {
		b.WriteString(`<p class="state-explanation" role="alert">` + esc(tr(lang, "status_roles.could_not_load_task_statuses_from")) + `</p>`)
		b.WriteString(`<div class="button-row"><a class="btn-ghost" href="` + esc(setupWizardURL(r, 1, "", "", false)) + `">` + esc(tr(lang, "wizard.back")) + `</a><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot", r)) + `">` + esc(tr(lang, "common.back_to_connections")) + `</a></div></section>`)
		return b.String()
	}
	if statusErr != nil {
		b.WriteString(`<p class="field-help" role="status">` + esc(tr(lang, "status_roles.could_not_read_the_kitsu_status")) + `</p>`)
	}
	if saved {
		b.WriteString(`<p class="state-explanation" role="status" aria-live="polite">` + esc(tr(lang, "wizard.the_assignment_is_already_saved_the")) + `</p>`)
		b.WriteString(renderRoleBoxes(lang, block, false))
		b.WriteString(`<div class="button-row"><a class="btn-ghost" href="` + esc(withLang("/bot/admin/bot/statuses", r)) + `">` + esc(tr(lang, "wizard.edit_assignment")) + `</a><a class="btn" href="` + esc(setupWizardURL(r, wizardStepProduction, "", "", false)) + `">` + esc(tr(lang, "wizard.next")) + `</a></div>`)
	} else {
		b.WriteString(`<form method="post" action="` + esc(withLang("/bot/admin/bot/statuses", r)) + `" class="section-stack">` +
			`<input type="hidden" name="action" value="save_status_roles">` +
			`<input type="hidden" name="return_to" value="` + wizardReturnToSetup + `">` +
			renderRoleBoxes(lang, block, true) +
			`<div class="button-row"><a class="btn-ghost" href="` + esc(setupWizardURL(r, 1, "", "", false)) + `">` + esc(tr(lang, "wizard.back")) + `</a><button type="submit" class="btn">` + esc(tr(lang, "wizard.save_assignment")) + `</button></div></form>` + statusRolesEditorScript)
	}
	b.WriteString(`</section>`)
	return b.String()
}
