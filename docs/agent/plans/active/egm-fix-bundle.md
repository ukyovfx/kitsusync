# EGM fix bundle (owner-approved 2026-12-09)

Source: ~/workspace/research_notes/kitsusync-egm-review-20261209/final.md
Owner decisions 2026-12-09 22:03 JST:
- Session-key persistence: APPROVED (kill logout-on-restart).
- Ops alerts: NOT on the morning digest. Destination = dedicated Discord channel.
- 7 locales: keep as-is (copy upkeep is Muse's job).
- UI reductions: acceptable in principle; this bundle keeps them minimal.
- "Fix what should be fixed": GO for the fix bundle.

## Items (one release)
1. Destructive-flow contract tests (CI): POST the phrase the rendered form shows.
2. Ops alerts (stall / fetch failure / missing production): deliver to a dedicated
   Discord channel setting; when unset, surface "no alert destination" as a
   current problem on the health/overview surface instead of log-only.
3. First-login Kitsu URL: field on the login/setup surface; env becomes override.
4. Hide the "undeclared" state from the operation-pattern UI (select stays).
5. Digest heartbeat: one trace line when the digest runs with zero items.
6. Persist the admin session digest key in the data directory (0600,
   load-or-create); sessions survive restarts.

## Order
M1: item 6 + item 1 (auth/destructive area). M2: items 2 + 5 (notify).
M3: items 3 + 4 (first-run UI). Each verified by diff + focused tests + CI.

## Gate added 2026-12-09 22:10 JST
UI/screen reductions (§2 of the EGM final): DO NOT implement any reduction
until the concrete cut list has been shown to the owner and approved.
The fix items in §1 are not reductions and proceed as planned.
Locale re-audit also commissioned 2026-12-09 (native-naturalness of all 7
packs); audit first, copy fixes after owner sees findings.

## M3 Investigation & Status (2026-12-09)
- **Item 3 (Part A — First-login Kitsu URL): STOPPED — Judgment Required**
  - Finding: Persisted `kitsu.hostname` setting (`model.GetSetting(db, "kitsu.hostname")`) and precedence (`KITSU_HOSTNAME` env > `conf.toml` via `SetAppManagedKitsuHostname` > persisted `kitsu.hostname` via `DiscoverKitsuHost`) already exist.
  - Conflict: All `/bot/setup`, `/bot/admin/*`, and `/api/setup/*` routes require an authenticated session (`RequireSession`), so an unauthenticated first-time admin only lands on `/bot/login`. However, commit `b533298` (`TestLoginPageNeverOffersAuthorityOverride` and `TestLoginHandlerSetupRequiredRejectsCallerSelectedFakeZou` in `src/setup/middleware_test.go`) explicitly forbids accepting a Kitsu URL on `/bot/login` to prevent unauthenticated SSRF and fake-Zou credential-bypass/session-minting.
  - Judgment needed: Choose between (a) keeping the `b533298` invariant and introducing an out-of-band bootstrap secret/one-time setup token, or (b) explicitly relaxing `TestLoginPageNeverOffersAuthorityOverride` / `TestLoginHandlerSetupRequiredRejectsCallerSelectedFakeZou` only when no Kitsu URL is configured anywhere.
- **Item 4 (Part B — Hide "undeclared" state): IMPLEMENTED**
  - `renderOperationPatternStatusLine` in `src/setup/admin.go` now renders `admin.operation_effective_external_receiver` (effective external button receiver route) instead of `運用：未宣言` / `Operation: Undeclared` when `AppOperationPattern(db) == ""`.
  - `renderOperationPatternForm` `<select>` keeps all three options.
- **Session-key persistence trade-off (M5 F5)**: Persisting `session-digest.key` means a session whose DB row fails to delete on logout remains valid across process restarts until expiry; `LogoutHandler` logs delete failures at `Error` level with session context (no token values), and no separate revocation list is maintained.
