# Detect productions deleted in Kitsu and stop showing them as connected

## Goal
Detect registered (non-ValidationOnly) productions that have been deleted in Kitsu (absent from both `/api/data/projects/open` and `/api/data/projects/`), persist that state in the `settings` table without schema changes, notify the operations channel once on transition, skip fetch-failure and stall handling for missing productions, and surface the missing state in the admin UI instead of showing them as connected.

## Design
1. **Model (`src/model/model.go`)**:
   - Key: `kitsu.production_missing.<projectID>` (`SettingProductionMissingPrefix`).
   - Value: RFC3339 UTC timestamp of first detection.
   - Helpers: `ProductionMissingSettingKey(projectID)`, `ProductionMissingInKitsu(db, projectID) bool`.
   - Clearing uses existing `model.DeleteSetting(db, key)`.

2. **Poll detection (`src/main.go`)**:
   - `MakeKitsuResponseContext`: after fetching `GetOpenProjectsWithContext` and filtering to `registeredProjectIDsFromContext(ctx)`, compute registered IDs absent from the open list.
   - Only when at least one registered ID is absent from open, fetch `kitsu.GetProjectsWithContext(ctx)` once.
   - IDs absent from both open and full lists are recorded in package-level `lastPollMissingProjects`; open IDs are recorded in `lastPollOpenProjects` (both reset at the start of `runOnePollContext`).
   - `runOnePollContext`: in the per-production loop (skipping `ValidationOnly` and empty `KitsuProjectID`):
     - If in `lastPollMissingProjects`: call `handleProductionMissing` (writes setting and sends one-shot `notifyProductionMissing` only on transition when setting was not already set) and `continue` before fetch-failure and stall handling.
     - Else if seen in `lastPollOpenProjects` (or `lastPollProductionTaskCounts > 0`) and previously marked missing: delete the setting key.

3. **Display (`src/setup/ia_views.go`)**:
   - `renderCurrentProductionOverview`: when missing (and not `ValidationOnly`/`ReadOnlyPreview`), set production-connection row to `danger` + `production.missing_in_kitsu` and add issue `production.missing_in_kitsu_issue` with tab `settings`.
   - `renderIASelectedProduction`: when missing (and not `ValidationOnly`/`ReadOnlyPreview`), set header pill to `danger` + `production.missing_in_kitsu`.
   - `renderIAProductionList`: when missing (and not `ValidationOnly`/`ReadOnlyPreview`), override row pill to `danger` + `production.missing_in_kitsu`.
   - `productionConnectionCountsWithDB` / `connectedProductionCountWithDB`: exclude missing productions from `Connected` count for callers that have `db` (`renderIADashboardWithRuntime`, `renderIAProductionList`, `pipelineRoutingDetails`, `renderDashboardMenuRefined`), keeping `productionConnectionCounts` signature intact.

4. **Locales**:
   - Added `production.missing_in_kitsu` and `production.missing_in_kitsu_issue` to `src/setup/i18n_catalog.go` (`ja`, `en`) and `locales/{ko,zh-Hans,zh-Hant,fr,es}.json`.

## Fail-safe rules
- If `kitsu.GetProjectsWithContext(ctx)` errors, log a warning (`kitsu_all_projects_fetch_failed`) and mark **nothing** missing for that poll.
- Closed productions (absent from open list, present in full list) are **not** marked missing.
- `ValidationOnly` and `ReadOnlyPreview` productions are excluded from missing detection and UI overrides.
- If a missing production reappears in the open list, its missing setting is cleared automatically.
- No automatic disconnection or deletion of local production records, Discord channels, or forum settings.

## Verification checklist
- [x] `go vet ./src/...`
- [x] Focused poll-level tests (missing in both lists -> setting written + ops notice once + stall not taken; closed in full list -> not missing; full-list fetch error -> nothing marked missing; reappearance in open list -> setting cleared)
- [x] Focused UI render tests (overview danger row + issue, header pill, list pill, connected count)
- [x] `TestLocalePackParity`
- [x] Full `./src/` (main) and `./src/model/...` test suites
- [ ] Full `./src/setup/...` suite (run locally if within timeout, otherwise left to CI)
- [x] `docker compose config -q`
