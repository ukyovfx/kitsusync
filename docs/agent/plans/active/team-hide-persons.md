# Team page: hide-persons exclusion (approved by owner 2026-12-02, started 2026-12-03)

## Problem
The production Team tab (renderCurrentProductionTeam in src/setup/ia_views.go) lists every
Kitsu project-team member except persons with is_bot=true and the runtime bot account email.
Service accounts created as ordinary persons (is_bot=false), e.g. the Web Publisher account
(webpublisher@rigoo.jp, manager/artist, AYON_SYNC_TEST team member), therefore appear as team
members. Kitsu data alone cannot mark them as service accounts.

## Design (EGM-lite, owner-approved scope)
- A studio-wide exclusion list of Kitsu person IDs stored in the settings table under the key
  `team.hidden_person_ids` (JSON array of strings). Managed from the Team tab itself.
- Display-only: the list affects ONLY display surfaces — the production Team tab rendering and the
  System Status current-problems unlinked-member count (the banner counts real team members, so it
  skips hidden persons the same way it skips is_bot persons and the runtime bot email). Recipient
  resolution, supervisor summaries, digests, handoff logic, and the /bot/admin/users page are
  unchanged.
- Rendering changes in renderCurrentProductionTeam:
  - Rows for hidden persons are omitted from the main table.
  - Below the table, a collapsed-by-default <details> section (heading: 表示しない人 /
    "Hidden people") contains:
    - the hidden persons who belong to this production's team, each with a restore button
      (POST action=unhide_team_person, field team_unhide_kitsu_id);
    - an add form: a <select> of the currently visible team members (same bot/bot-email
      filtering as the rows) + a hide button (POST action=hide_team_person, field
      team_hide_kitsu_id).
  - The section uses its own form(s), independent of the team-link form's editable state.
- POST handling in the projects handler in src/setup/admin.go next to save_team_links:
  actions hide_team_person / unhide_team_person update the setting (dedupe on add; removing an
  absent ID is a no-op) and redirect back to the same production Team tab.
- Strings use the same inline userText(ja, en) pattern as the rest of
  renderCurrentProductionTeam. No i18n catalog keys are added.
- Accepted limitation: a hidden person who leaves the team keeps an inert list entry; they can
  be restored from any production team they belong to. No name is stored in the setting.

## UI guardrails (from docs/CURRENT-IA-UI-SPEC.md and owner decisions)
- No new cards; one collapsed details section; flat ghost buttons like the existing Unlink
  button; squared controls consistent with the page.

## Verification
- Focused tests: setting add/remove helpers; render test that a hidden person is absent from
  the table and present in the hidden section; POST handler test following existing admin test
  patterns where the harness allows.
- go build ./src/... and go vet ./src/...; full suite is CI's job.
- Browser-rendered check on the throwaway instance before reporting (repo UI rule).

## Release
Merges to master when CI is green and Muse has verified content (standing owner rule).
Ships with the next release batch, not a dedicated bump (owner release-cadence rule).
