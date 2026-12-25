# Changelog

All notable changes to this project should be recorded here.

## 1.7.3

- Internal cleanup only: removed unused code, helpers, i18n keys, and CSS (about 1,600 lines). No behavior change.

## 1.7.2

- Handoff notifications no longer stay silent when the persisted transition watermark is ahead of the transitions table; it is clamped to the current maximum and the repair is saved.

## 1.7.1

- WFA admin fallback mentions only linked production-team guild administrators; unlinked Discord users are never mentioned.
- Thread creation posts a single card carrying status, comment quote, and mentions.
- Later signals edit the thread starter card so the forum list preview shows the latest status.

## 1.7.0

- Kitsu display names sync from Discord hourly (server nick, then global name, then username). Global and per-member opt-out in admin; original names are recorded before the first overwrite and can be restored from admin.

## 1.6.3

- The forum thread creation card now mentions the signal recipients (WFA reviewers, RETAKE/DONE assignees), so a status flip inside the aggregation window no longer swallows the reviewer mention.
- The dedupe marker in forum card footers is no longer visible.

## 1.6.2

- A deleted Discord forum now reads as missing (possibly deleted), distinct from permission and rate-limit failures.
- Connection cards align in height; saved tokens show masked again.

## 1.6.1

- Forum create result shows only the forums the press created.
- Current-problems banner ignores service accounts and finishing stages; rate-limited forum checks read as temporary.
- Bot connection page refined; alert channel is a select, DM target shows usernames.
- Task status adds on select; less explanatory text across the admin UI.

## 1.6.0

### Changed

- Task types added mid-production now work with the forum settings create button: the button acts on the Task Types ticked on the page, so a new type gets a forum on an already-saved Production (per-row opt-in). An unticked row keeps no forum, a press with rows listed but none ticked creates nothing and says so, and a form with no Task Type row still falls back to the live Kitsu list.
- The current-problems banner lists unrouted task types, missing handoff routes, and unlinked Discord members. An unrouted Task Type is counted per Production rather than once per name, and a route row with an empty forum counts as routed, the same rule the poller uses.
- An unrouted Task Type that is actually in use raises one operations notice, sent in all seven notification languages. Task Types that were already unrouted on the first poll after upgrading are baselined silently, so an existing environment is not told about all of them at once, and at most three notices go out per poll.
- WFA reviewers resolve in three tiers: explicit per-type reviewers, then department supervisors, then Guild administrators. When explicit reviewers are set, department supervisors are no longer also mentioned; remove the explicit targets to get the lower tiers back.
- The morning digest takes the same third tier whenever no user reviewer resolves, so a Task Type reviewed only by Discord roles now reaches the Guild administrators instead of sending to nobody. A failed administrator lookup is logged with an error class instead of being dropped silently.

### Fixed

- A delivered unrouted-Task-Type notice whose marker cannot be written is logged, and the retry budget is no longer reset, so a failing settings write cannot re-send the notice on every poll.
- Operations alerts are sent with mention parsing disabled, so a Kitsu Task Type or Production name containing `@everyone`, `@here` or role syntax no longer pings the channel or the DM recipient.
- The unrouted-Task-Type baseline is recorded only by a poll that saw every Production. A poll that could not fetch one of them defers the baseline instead, so the Task Types it could not see are not reported as new — all at once — once that Production is readable again.
- Routing a Task Type clears the retry count of its unrouted notice along with the "already told" marker, so a notice given up after repeated delivery failures is sent again when the route is removed later.

## 1.5.4

### Fixed

- One task's planning failure no longer stops the whole poll: the remaining tasks, the row flush, and the outbox drain still run, and the failure is counted and logged.
- Operations alerts re-arm after a failed delivery (with a retry cap) instead of being lost for the episode; with no destination configured they stay one-shot as before.
- A status transition into a status the studio policies cannot classify now leaves a suppressed decision record instead of vanishing silently, and policy load errors are logged.
- A digest recipient whose DM keeps failing is skipped after 3 attempts that day instead of being retried on every poll until noon.

### Changed

- The example configuration now polls every 30 seconds (`pollIntervalSeconds = 30`) instead of every minute, halving the typical status-change-to-notification delay. Existing configurations keep their current cadence.

## 1.5.3

### Added

- Operations alerts can now be delivered to an administrator's Discord DM instead of only a channel. The connections page gains an ops-alert DM recipient select (linked Discord users, with a free-text fallback); the channel and webhook routes keep working as before, and any one destination accepting the alert counts as delivered.

### Changed

- The operation-pattern box (the "Operation: external/internal" band in view mode and its select form in edit mode) is removed from the connections page. The underlying setting and behavior are unchanged, so an environment already set to external operation keeps working.

### Fixed

- Saving Discord connection settings now validates every ID field before persisting, so one invalid field can no longer leave a partially applied save behind.

## 1.5.2

### Changed

- The morning digest now lists one item per line under each section header (WFA, Retake, handoff), with a blank line between sections, instead of joining items with commas on one wrapped line. Zero-count sections stay a single header line.
- A handoff no longer notifies a receiving assignee who is also an assignee of the source task: handing work to yourself sends no forum mention, no immediate DM, and no morning-digest entry. Other receiving assignees are still notified, and a receiver with no assignees still follows the configured no-assignee fallback.
- WFA signals no longer mention the task's own assignees, in the forum post or the morning digest. If no reviewer remains, the post goes out without mentions instead of falling back to administrators.
- A comment that mentions a reviewer in the same detection window as a WFA status change no longer re-mentions people the WFA signal already mentioned.
- Rapid status flapping is coalesced: intermediate transitions of a flap episode no longer each send a signal, and the settled final status is delivered exactly once. Every coalesced transition is recorded with its reason.
- A handoff that was already delivered immediately no longer reappears in the same morning's digest. Handoffs still waiting for the digest as their delivery channel are always listed.
- Handoffs now wait through the same 30-second aggregation window as status signals, and a queued handoff is cancelled if the source task leaves its done status inside the window, so undoing a Done no longer delivers a stale "materials ready" notice.

### Fixed

- Built with Go 1.26.12, fixing the standard-library vulnerabilities GO-2026-7051 (excessive CPU in net/http IDNA processing) and GO-2026-7052 (excessive CPU in net/http/httputil ReverseProxy trailer forwarding).

## 1.5.1

### Added

- The system status page now shows forum target validation results (missing forums, tag problems, and the reason when the check itself failed) and any morning-digest deliveries that were discarded unsent after the catch-up deadline, instead of keeping both in the log only.
- The /health response body now includes the runtime mode (configured, degraded, or setup_required), so external monitoring can read the state while the status code keeps its liveness meaning.

### Fixed

- Saving in the admin UI no longer shows the success notice when the save actually failed; a failed save now shows a failure notice.
- If the Kitsu token stops working while the app is running, /ready now reports the degraded state immediately and recovers after the next successful poll, instead of claiming ready until a restart.
- User-mapping write failures are no longer silently discarded: admin actions report the failure, and background paths log it with an error class.
- Discord rate limiting during setup operations is now shared across calls, so hitting a 429 also slows subsequent calls instead of each one retrying into the limit on its own.
- The "production missing in Kitsu" operations notice is now marked as sent only after it was actually delivered; a failed attempt is retried (at most every 30 minutes) instead of never being sent again.

## 1.5.0

### Changed

- Admin sessions now survive application restarts. The session key is stored in the data directory, so applying an update no longer logs every administrator out. A corrupt key file is replaced automatically; if the key cannot be stored, sessions fall back to lasting for the current process only.
- The operation-pattern status line on the Bot page now shows the button-receiver route that is actually in effect, instead of presenting the undeclared state as a choice.

### Added

- Operations alerts (task stall, Kitsu fetch failure, production missing in Kitsu) can be delivered to a dedicated Discord channel, configured next to the operations webhook on the connections page. The webhook continues to work as before. When alerts cannot be delivered — no destination set, or a channel set without a bot token — the system status page shows it as a current problem instead of leaving it in the log only.
- The morning digest leaves a one-line record on days when it ran and found nothing to send, so a quiet morning can be told apart from a digest that never ran.

### Fixed

- On a first install, the login page now states plainly when Kitsu cannot be reached with the configured URL, instead of failing without an explanation. The login page still never accepts a Kitsu URL from the visitor.

## 1.4.2

### Fixed

- Disconnecting a production from the danger zone always failed. The form asks for the disconnect phrase, but the server compared the input against the delete phrase, so the two never matched in any language and every attempt ended in an error with the production still registered. The server now checks the phrase the form actually shows. A regression test covers the disconnect through the handler with the UI phrase in Japanese and English.

## 1.4.1

### Changed - settings placement and saving

- The morning digest toggle moved from the Bot connection page to the top
  of each Production's notifications tab, labelled as a setting that
  applies to all productions. Like the notification language picker, it
  saves as soon as it is changed.
- The operation pattern select on the Bot page also saves on change. Both
  settings lose their separate save buttons.

## 1.4.0

### Added - productions deleted in Kitsu are detected

- The poller now cross-checks registered productions against Kitsu's full
  project list. A production that no longer exists in Kitsu is marked as
  missing in the overview, header, production list and connected counts, is
  announced once to the operations channel, and is skipped by stall and
  fetch-failure handling until it reappears. Nothing is disconnected or
  deleted automatically.
- Startup validation no longer treats a deleted production as a token
  failure: the app starts and notifies for the remaining productions
  instead of pausing in setup-required mode after a restart.

### Changed - admin sessions last 30 days and renew while in use

- Admin login sessions now last 30 days instead of 8 hours and renew
  automatically once less than half the lifetime remains, so an operator who
  keeps working is not logged out mid-day. The recent-authentication window
  for bot-token changes and destructive actions is now 12 hours instead of
  10 minutes. A transient session-store error no longer logs the operator
  out; the still-valid cached session is used for that request.

### Fixed - settings and wizard layout

- The Discord notification language section is compact and saves on change;
  the explanatory text and Save button are gone.
- The actions on an unconnected production page now stack under the
  explanation instead of floating beside it.
- The setup wizard's step indicator holds one aligned row in every shipped
  language; long labels wrap inside their own column instead of pushing
  steps onto a second row.

## 1.3.1

### Added - hide specific persons on the Production Team tab

- The Production Team tab can now hide specific Kitsu persons through a
  studio-wide "Hidden people" list, managed in a collapsed section under
  the team table. This is for service accounts that exist as ordinary
  Kitsu persons (for example a publish service account) and cannot be
  told apart from Kitsu data alone. The list is display-only:
  notification recipients, the morning digest and handoff logic are
  unchanged, and validation-only / read-only preview projects show the
  hidden people without controls.

## 1.3.0

### Fixed - pipeline-audit findings M1-M9

- M1: A task status's nature is no longer decided by its English name alone,
  so renaming a status in Kitsu no longer silently changes where its
  notifications go. Statuses whose nature cannot be determined are listed as
  a warning on the health page.
- M2: Zou responses are decoded tolerantly. Previously a single field with an
  unexpected type stopped the whole poll.
- M3: Kitsu reads are per Production instead of reading everything on every
  poll, and response sizes are monitored (previously polling stopped
  entirely once a response exceeded 64 MiB). The per-project entities read
  now uses the route Zou actually provides.
- M4: When fetching a Production's tasks keeps failing, one alert per
  failure streak is sent to the ops channel (previously the failure was
  silent and that Production's notifications simply stopped). This now also
  covers the case where every Production fails at once.
- M5: The handoff watcher persists its progress (watermark), so handoffs
  from a failed watch cycle are retried instead of being lost permanently.
- M6: Forum thread creation recovers once Discord tag or forum settings
  drift is corrected, by re-queueing the failed creations when the forum
  settings are saved. Permanent failures are shown on the health page.
- M7: When a queued thread creation is cleaned up and the thread is later
  recreated, the ledger title is used. Previously the recreation name was
  empty and thread creation failed permanently.
- M8: Tasks that were deleted or moved in Kitsu stop appearing in the
  morning digest after the next successful poll. Ledger rows and forum
  threads themselves are never deleted.
- M9: Notifications dropped because they had no recipient are counted and
  shown on the health page. Previously the decision log recorded them as
  "queued", hiding the drop.

## 1.2.2

### Fixed - forum planner deadlock when a task is first observed in a trigger status

- `Planner.createTask` now renders the forum card before opening its SQLite
  transaction, and `queueStatusSignalIn`'s quote lookup now uses the active
  transaction handle instead of the root DB pool. Previously, a task first
  observed in a trigger status could self-deadlock on SQLite's
  single-connection pool (`MaxOpenConns(1)`), wedging the poll loop and
  starving DB-backed pages at startup.

## 1.2.1

### Fixed - /health no longer starves during long polls

- `/health` now pings a dedicated SQLite connection handle instead of the
  app's single-connection main pool (`MaxOpenConns(1)`). Deployments no
  longer time out on Docker health checks and roll back when Discord rate
  limiting stretches a notification poll.

## 1.2.0

### Added - seven UI languages and per-production notification language

- The admin UI is available in Japanese, English, Korean, Simplified Chinese,
  Traditional Chinese, French and Spanish, chosen from a pull-down in the
  header. Discord notifications and the morning digest follow each
  Production's language.
- A Production's notification language can now be changed after setup, from
  the notifications tab. Previously it could only be set in the connection
  wizard.
- Line-breaking rules are applied per language so labels and headings do not
  break awkwardly.
- Note: the Korean, Chinese, French and Spanish packs are AI translations,
  verified mechanically for key and placeholder parity.

### Added - kitsusync-ctl installer

- `scripts/kitsusync-ctl.sh` provides install / update / uninstall / status
  for the Compose route, with a dry-run mode, a data backup before update,
  and printed rollback instructions.

### Fixed - old tasks enter the forum baseline

- Tasks older than the ignore window were only partially registered, so a
  later update could fire a stale notification, and handoffs for
  long-untouched downstream tasks were missed. Old tasks now run through the
  full enrichment; only comment loading is skipped.

### Fixed - handoff fallback when no assignee resolves

- When a receiving task had assignees but none of them resolved to a linked
  Discord account, the handoff was silently dropped. The configured
  no-assignee handling now applies in that case as well.

### Fixed - forum delivery failures are tracked

- Forum delivery failures are recorded per Production and shown on the
  legacy health view; forum Productions are excluded from the legacy
  unresolved-delivery list.

### Fixed - WFA signal cards trim publish notes

- WFA signal cards no longer quote the machine-readable product table from
  publish notes verbatim; the note text is normalized before it is shown.

### Security - redirect and request validation hardened

- Admin redirects now pass through a single validated local-redirect helper,
  and the Kitsu bot-token check builds its request URL from validated
  components instead of a raw string.

## 1.1.0

### Fixed - production strong delete now removes forum resources

- Deleting a forum-era Production removed nothing on Discord: the strong delete
  built its candidates only from legacy webhook rows, so the forum channels and
  the Production category were never touched and the connection stayed. The
  delete now also inventories the Production's forum route channels, verifies
  each one is a forum channel in the Production's guild and is not routed by
  another Production, and deletes it before the category and connection cleanup.
- A skipped or failed legacy webhook candidate no longer holds the connection
  cleanup once every forum candidate and the category are deleted; it stays in
  the result's skipped and failed lists. A failed or unverifiable forum
  candidate still holds the cleanup.
- The result page no longer says resources were removed when nothing was
  deleted. It states that nothing was removed and lists the reasons (JA + EN).

### Changed - task statuses are a required first-time setup step

- The first-time connection wizard has a 「タスクステータス」 step before the
  Production step. The Production step and every later step stay blocked until
  an operator saves a status → role assignment with at least one waiting,
  retake or done role. Statuses may stay unassigned. Policies derived
  automatically from status names do not count as an assignment.
- The step edits the same studio status assignment as the statuses page (no
  new store). It is pre-filled from the status name template, and once saved it
  shows the current assignment with an edit link.
- A Production with no saved forum status roles is seeded from the saved studio
  assignment, so forum tag colors follow it. Without a saved assignment the name
  template is used, as before.

### Fixed - forum tag colors per task type

- Concept task types (Kitsu `for_entity` concept) take their forum tag colors
  from the concept statuses (Approved, and similar). Entity task types keep the
  entity statuses. Previously one color won for every forum when DONE and
  APPROVED both mapped to the done role. A role with no status of the forum's
  kind falls back to its first mapped status.

### Changed - login copy

- The login page and the login failure message say studio manager
  (スタジオマネージャー / studio manager) instead of the raw manager/admin
  role names.

### Docs - Kitsu bot team membership

- The Operator Guide and studio setup guide present adding the KitsuSync bot to
  each served Production's team as sufficient. The Admin role is described as
  the safer choice when several Productions are served.

### Fixed - forum-migration gaps in setup, teardown, and dashboards

- The legacy `/bot/setup` delete refuses a Production that has forum settings
  (no Discord or database change) and points the operator to the Production
  page's delete. The legacy delete of a lane-only Production is unchanged. Its
  re-auth page now says the linked webhook channels and the category are
  deleted, not every channel (JA + EN).
- Disconnect and connection cleanup of a forum Production no longer stays
  blocked by lane-era residue. In the same transaction it clears that
  Production's channel tombstones and its unsent journal rows (pending,
  retryable, unknown). In-flight sends still block. Delivered rows are kept.
  Lane-only Productions keep the existing blocking rules.
- Teardown also removes channel tombstones (`DeleteProductionOperationalState`),
  and the post-teardown and wizard guard checks count forum configuration,
  routes, status roles, and tags as operational state.
- Setup diagnostics judge a forum Production by its forum routes. Setup
  completeness, the next action, and the incomplete reasons no longer require
  webhook rows for it, and their copy does not mention webhooks.
- The Discord check and its fix-it copy no longer require Manage Webhooks. Forum
  delivery needs Manage Channels, Create Public Threads, and Send Messages in
  Threads.
- The admin dashboard (Channels / Webhooks columns and the Unassigned chip), the
  `/api/setup/status` summary, and the user-mapping task-type list count or list
  a forum Production's routes (forum channels, route rows, and routed Task Type
  names). The mapping list falls back to the Kitsu task-type list when a
  Production has no routes. Lane-only Productions are unchanged.

## Unreleased

### Changed - forum mention aggregation window

- The forum mention aggregation window is 30 seconds instead of 3 minutes, so
  a status change pings about 30s after the window opens instead of 3 minutes.
  Flap (round-trip) detection keeps its own 3-minute window.

### Fixed - notification routing editor

- The routing editor's inline script failed to parse (unbalanced brace), so no
  change was ever detected and 「変更を適用」 stayed disabled; lane changes
  could not be saved. The script is fixed and a regression test now asserts
  every rendered script block keeps its braces balanced.
- The lane select now renders the saved `destination_kind`, and a lane-only
  apply round-trip is regression-tested (render saved lane → apply → re-render
  persisted lane).
- New routes default to the DM lane (design-v2 standard), and a production
  level bulk action 「標準レーンを適用（全行 DM）」 presets every row to DM
  before applying.

### Security — pentest rounds 1–3 and static audit fixes

- Login rate limiting: the limit identifier now trusts `X-Forwarded-For` /
  `X-Real-IP` only from loopback proxies; client-supplied headers from direct
  connections no longer rotate the limit (regression-tested). (Verified
  already present on master; covered by existing tests.)
- Discord embed text: title-like fields are sanitized before send — Unicode
  control/bidirectional-override/zero-width characters (e.g. U+202E) are
  stripped and masked markdown links (`[text](url)`) are neutralized to
  `text (url)`. Kitsu source data is never modified.
- Discord 429 handling: a hard rate-limit window is shared process-wide so a
  rate-limited destination fails fast (retryable, ledger-resumed next poll)
  instead of serially stalling the whole delivery batch with inline sleeps.
- Kitsu endpoint scheme: new connections over plain `http` to public hosts are
  rejected (`insecure_http_rejected`). Loopback, `host.docker.internal`,
  private addresses and CGNAT/Tailscale ranges stay allowed; a validation lab
  can override with `KITSUSYNC_ALLOW_INSECURE_KITSU_HTTP=1`.
- Legacy setup page (`/bot/setup?legacy=1`): Kitsu project names/IDs are now
  HTML-escaped like every other screen (stored XSS via `<script>` and
  `data-name` attribute breakout fixed).
- Delivery ledger: `unknown` rows (send outcome not observed — send timeout or
  process death) auto-resolve to terminal after 10 minutes so a task's later
  notifications are no longer blocked forever. The resolved row is never
  re-dispatched, preserving the zero-duplicate-send fail-safe.

### Fixed - Phase 2 review findings (Codex P2 x14, Muse x1)

- Digest membership now comes from the task observation table, so tasks
  silently accepted by the initial checkpoint appear in the morning digest.
- 「昨日の完了」 is judged by when the task completed (status-change time
  recorded at observation), not by when the observation row was last touched.
- Stall notices and digest cards use per-production / per-recipient daily
  markers: a partial failure retries only the failed destinations and the
  second production's stall notice is no longer suppressed by the first.
- Flap detection counts status round-trips only; comment-only ledger rows no
  longer inflate the count.
- Bulk summaries neutralize mention syntax, send with `allowed_mentions`
  parse `[]`, cap the body length at Discord's limit, re-resolve and verify
  the destination webhook before sending, and treat Unknown sends as consumed
  with an explicit `aggregated_bulk_unknown` ledger trace (no blind retry, no
  double post).
- Bulk summaries follow the channel-as-queue lifecycle: a summary's WFA
  entries are edited out as they resolve and the summary is deleted once
  nothing waits. Stale buffered transitions (task already left the state) are
  consumed without the wasted post.
- Lifecycle cleanup claims left in-flight by a restart are released at
  startup, mirroring the delivery quarantine.
- Silent-update mode no longer sends mention DMs; a failed mention DM no
  longer consumes the daily quota; mention matching requires the complete
  name (@ゆい no longer matches @ゆいと).
- The digest card lists entity names (sh002-style) recorded with the
  observation instead of task-ID fragments.

### Added - Phase 2 lifecycle, aggregation and digest (design-v2)

- Channel-as-queue lifecycle: a production's waiting-for-check (WFA) post is
  deleted when the task leaves WFA, and a new post appears if the task returns
  to WFA. Deletion only happens after webhook ownership is re-verified, and
  404 responses count as already-deleted.
- 3-minute aggregation window per task and destination: rapid state round-trips
  collapse into one delivery of the final state. When a window closes with more
  than 10 transitions for one destination, a single summary message is sent
  instead of individual posts. Tasks that round-trip 4+ times per hour are
  downgraded to digest-only delivery and recorded in the ledger.
- Morning digest: once per day at 09:00 JST, each configured reviewer receives
  a DM card with counts for checking-waiting, retakes, stalled (WFA over 24h)
  and yesterday's completions. Stalled work also raises a one-line notice to
  the production's first reviewer once per day.
- Comment mention DMs: new comments that mention a user (matched through the
  user map) are delivered as DMs, capped at 5 per person per day with the
  excess counted in the digest. When the comments endpoint is not readable
  (403), mention DMs are disabled and the capability state is recorded.
- Delivery metrics: the ledger is aggregated per lane/disposition/failure
  class and logged when the shape changes (no UI).

### Added — Phase 1 notification routing lanes (design-v2)

- Production notification routes now carry a destination lane kind
  (`channel` / `dm` / `record_only`). Existing channel routes keep working
  unchanged; the lane kind is an additive column with `channel` as default.
- DM delivery for the four direct-address events: WFA → designated reviewer
  (resolved through the existing ReviewerTarget / CheckerMap chains), RETAKE →
  assignee, assignment change → new assignee, approval (DONE) → assignee. DMs
  are opened through the Discord Bot API using the existing encrypted runtime
  bot token (`discord.runtime_bot_token_encrypted`); channel-destined
  notifications keep the existing webhook path.
- Fallback order for DM-lane notifications: DM → work channel with mention →
  production global channel → stuck record in the delivery ledger. Temporary
  failures (429/5xx) stay on the current lane and honor `retry_after`.
- Per-production polling visibility on the admin health screen: whether the
  bot still observes each production, its task count, and the last polling
  success time; zero-task or never-polled productions are shown as warnings.
- Open-production liveness monitor: three consecutive zero-task polls raise a
  one-shot notice to the operations channel; it does not repeat until tasks
  are visible again.
- Delivery journal records the lane kind and resolved destination for every
  send (item 6 of the Phase 1 brief).

## 1.0.0

First public stable release. The 0.9.x line was internal development;
external feedback and fixes are tracked from this release on.

- The morning digest can now be turned off on the Bot settings page
  (new setting `app.morning_digest_enabled`; unset or "on" keeps the
  previous behavior, "off" stops the 09:00 JST digest).
- Operator Guide added, and the README, Quick Start, and studio setup
  documentation corrected for first-time adopters (forum notification
  model throughout; a Compose-route update and rollback procedure;
  backup guidance). A ready-made bot icon ships at
  `docs/images/bot-icon.png` and may be used freely as a KitsuSync bot's
  avatar.
- TROUBLESHOOTING rewritten for the bot/forum notification model (it
  previously described the retired webhook routing).

Admin UI latency and poll-loop performance fixes:

- Removed the dead duplicate connection-status check on the admin dashboard
  (`/bot/admin`) and switched dashboard Discord status display to read from
  the existing 20 s background probe observations instead of making a
  synchronous Discord API call on every load.
- Stopped fetching per-project Kitsu task types for unconnected projects in
  the shared project list loader (`availableProjectsWithError`).
- Routed `/bot/admin/users` Discord guild and member lookups through the
  in-memory guild directory cache with stale-while-revalidate background
  refresh.
- Added short-TTL (60 s) in-memory caching with stale-while-revalidate
  background refresh for Kitsu lists read by admin GET handlers (projects,
  per-project task types, project team/participants, task statuses, and
  persons), invalidated immediately when Kitsu connection settings are saved;
  setup wizard endpoints remain live.
- Batched per-cycle `forum_tasks` updates into a single SQLite transaction
  in the forum planner, eliminated the duplicate `GET /api/data/task-status`
  request in each poll cycle, and replaced nested linear scans in
  `MakeKitsuResponseContext` with per-cycle map lookups.
- Administrator fallback (`GuildAdministratorDiscordIDs`) now fetches the guild member and role directories live when its cache is empty instead of resolving nobody.
- Fixed `idx_forum_outbox_task_claim` to cover `(task_id, state, id)` and
  added composite index `(production_id, created_at)` on
  `notification_routing_diagnoses` via AutoMigrate.
- Wired `ResolveAdmins` and `TaskTypeName` into `forum.Recipients` in `src/main.go`
  so WFA signals with no resolved reviewers fall back to guild administrators
  and record the task type name in `status.review.admin_fallback` decisions.
- Fixed guild member roles being dropped when caching the guild directory (`DiscordGuildMember` omitted `roles` during `guildMemberListBody` round-trip), which emptied the administrator fallback; roles are now preserved.

Audit fix batch (2026-11-30 audit):

- Handoff OK button: the press is acknowledged at once with a deferred update
  (type 6), and the Kitsu write runs detached with its own timeout instead of
  inside the HTTP request, then edits the message through the interaction
  webhook. A comment POST whose outcome is lost moves the event to the new
  `reply_unknown` state instead of returning the claim; a re-press first looks
  for the event's `kitsusync-replier:` marker comment, so a reply is never
  written twice.
- The person-identity map shared by the poll loop and the button handler is
  now guarded by a read/write lock, and the handler reads the persons live
  when the map is still empty after a restart.
- New operator setting `app.trusted_proxy_cidrs` (comma-separated CIDRs): peers
  inside these ranges, like loopback, may supply `X-Real-IP` /
  `X-Forwarded-For` / `X-Forwarded-Proto`, so the login rate limit is per client
  behind a Docker bridge proxy. Empty keeps the previous loopback-only
  behavior. The login log records how the client address was classified
  (`loopback` / `trusted_proxy` / `direct`).
- Kitsu-derived names placed in masked Discord links (digest task titles,
  handoff entity / product / author names) are sanitized and have `[` `]` `\`
  escaped, so a crafted name can no longer form a link to another URL.
- Forum: the thread's first message and every signal carry a footer marker
  (`kitsusync-task:<task id>` / `kitsusync-send:<outbox id>`). A resend after
  the nonce window first looks for its marker in the thread and skips the post
  if it is already there; a retried thread create adopts a same-named thread
  only when its first message carries the task's marker.
- `POST /api/setup/test-kitsu` saves the tested credentials only when the host
  is the already-configured connection target; any other host is verified and
  discarded, and the response reports `saved` / `test_only`.
- Admin CSRF: a state-changing request with neither `Origin` nor `Referer` is
  rejected. The CSP gains `script-src 'self' 'unsafe-inline'` (no external
  script origins; inline scripts stay because the pages use many inline
  scripts and event-handler attributes).
- Guild member / role cache: a snapshot is bound to the hash of the bot token it
  was fetched with, and invalidation bumps a generation so a fetch started
  before it cannot write its result back.
- Task `UpdatedAt` parsing accepts fractional seconds (RFC3339Nano); a value
  that cannot be parsed no longer drops the task into the baseline: it stays
  eligible for notification and a warning with an `error_class` is logged.
- Removed the unused `./dump` directory creation at startup.

## v0.9.11

- WFA notification recipients restored to the department-supervisor chain:
  the task's reviewer first, then Kitsu Supervisors (position) who belong to
  the task type's department, then the admin. No all-supervisors fallback.

## v0.9.10

- Hotfix: admin sign-in through the public URL no longer fails with 403; the
  CSRF origin check now also honors the configured public origin.

## v0.9.9

- Security and audit hardening: trusted-proxy gate for forwarded headers,
  security response headers, project webhook URLs encrypted at rest, Discord
  webhook URL validation, and audit/decision write-failure logging.
- Setup and health screens surface more state (wiring dependencies, WFA
  recipient basis, baseline semantics, public-route reachability, guild
  picker, product invite URL).
- Login CSRF protection and error-message sanitization.

For versions between v0.5.4 and v0.9.9, see the GitHub Releases page and
the git tags.

## v0.5.4

First release that ships the verified release-ZIP deployment coordinator
(`kitsusync-release-apply`, PR #272).

### Added

- Global user linking can save every changed row in one submit; unchanged rows
  are not sent, and each submitted row keeps the existing single-row validation.
  The Discord directory is read once per save, and every row is resolved before
  any row is written, so a rejected row cannot leave a partial apply behind.

### Changed

- Opening the Connections settings page and ordinary edits (hostname, Guild,
  display settings) no longer require re-authentication. A step-up is asked for
  only when a credential (token or password) is actually submitted or removed.
- Removing a task type from the production-connection channel plan now updates
  the page in place instead of reloading the whole wizard. The add-task-type
  prompt stays in place and the removed type is preselected for re-adding.
- Go 1.26.11 (from 1.26.10) for GO-2026-6859 in `net/http`.

### Fixed

- Connecting a Production no longer floods Discord with notifications for tasks
  that were already waiting (for example in WFA). The state at connection time —
  including each task's latest comment — is checkpointed silently, so only later
  changes notify. A poll that races the connection stays silent for that
  Production until the checkpoint has finished.
- Unlinking a Kitsu user from Discord now asks for confirmation before it is
  submitted; the bulk Save button is addressed explicitly, so it no longer
  collides with the per-row Unlink buttons.
- The race-detector job no longer fails on the initial-connection checkpoint
  test: the checkpoint now runs to completion inside the connection request
  instead of in a goroutine that outlived the test.

## v0.5.3

### Fixed

- Comments-list fetch failures no longer abort the whole polling round. On Zou 1.1.1 the `GET /api/data/comments` LIST endpoint requires admin privileges and returns 403 for the non-admin bot token, so every poll discarded all its data and no notifications fired at all. `MakeKitsuResponse` now logs a distinguished warning (`error_class: kitsu_comments_fetch_failed`) and continues the round with comment data treated as unavailable; all other endpoint failures still fail the poll. During a comments-unavailable round, comment notifications are suppressed and each task's stored delivered-comment checkpoint (ID/UpdatedAt) is preserved unchanged, so the next successful comments round produces a correct diff with no false delete-all or all-new wave.

## v0.5.2

### Fixed

- Kitsu API base URL normalization: `kitsuBase()` now guarantees exactly one trailing slash on every configuration path (KITSU_API_BASE_URL, KITSU_HOSTNAME, and the config file). Previously a KITSU_HOSTNAME without a trailing slash produced invalid request URLs such as `http://host:8080api/data/tasks`, so every production poll failed with `invalid URL`.

## v0.5.1

### Added

- Production-aware WFA Reviewer resolution from the live Kitsu Production Team, with additive Discord User and Role overrides.
- A redesigned Production Detail operator surface for Overview, Notifications, Team, and Settings.
- Durable notification-delivery tracking and recovery diagnostics for retries, uncertain outcomes, and route changes.
- A static reactive plus-grid authenticated background, a silk Login background, and aligned System Status monitoring charts.

### Changed

- User Linking displays verified Discord identity while keeping immutable Discord User IDs as the mapping identity.
- Staging candidate deployment and release artifacts use exact-source provenance and isolated deployment verification.
- Tag CI passes the validated immutable release tag into source-image provenance verification, matching the deployment-bundle provenance gate.

### Validation note

- Real Discord message and mention delivery was not exercised as part of this release acceptance. No live Discord E2E is claimed.

## v0.5.0 (tagged, not published)

- The immutable `v0.5.0` tag points to `78c6fe86b002ec320ad03ea3b56fd7d1e38b6a2d`, but no GitHub Release or deployment bundle was published for it.
- Tag CI failed because the source-image provenance step did not receive `RELEASE_TAG`; the accepted v0.5.0 product changes are carried forward in v0.5.1.

## v0.4.4

### Added

- Production-level Discord notification language selection during setup and from Production notifications settings.
- Compact status-aware Discord cards with transition-aware Japanese and English messages, safe mentions, optional links/previews, and deterministic truncation.
- Persistent opaque admin sessions in the existing SQLite runtime database, with no service credentials stored in session records.
- Test Notification uses the same bounded notification-card renderer as normal delivery, including safe Kitsu Task and Google Drive task links when available.
- UI/UX visual consolidation across the admin surfaces, including responsive/mobile navigation and consistent Connections/User Linking workflows.
- System Status redesign with adaptive live sparklines, external Y labels, hover/focus inspection, and keyboard sample navigation.
- Setup Wizard Discord `#` channel-name prefix presentation and cleanup of obsolete UI implementation paths.

### Changed

- Normal notification cards use Kitsu status colors as their embed accent, keep Task Type as plain text, and omit the duplicate Status metadata field.
- WFA mentions the configured Checker, RETAKE mentions the assignee, and DONE remains unmentioned by default; recipient deduplication and AllowedMentions remain bounded and exact.
- Discord setup requires the `bot` OAuth2 scope plus `Manage Channels` and `Manage Webhooks`; Administrator is not required. Presence Intent and Message Content Intent remain off, while Server Members Intent is required when User Linking enumerates Guild members.

### Remaining release gate

- Controlled Discord E2E, real notification-card verification, and human Discord visual approval remain pending. No Discord E2E completion is claimed by this candidate.

## v0.4.3

### Fixed

- Fresh deployments no longer fall back to a placeholder Kitsu hostname during administrator login.
- Kitsu endpoint resolution now validates explicit, saved, supported local, and operator-supplied endpoints in a deterministic order.

### Changed

- When supported local Kitsu discovery is unavailable, the fresh-login page provides a validated Kitsu base URL field and saves it only after successful manager/admin authentication.
- Discovery diagnostics identify the safe endpoint source without exposing credentials or tokens.

## v0.4.2

### Added

- Status-aware WFA, RETAKE, and DONE Discord notification cards with transition-aware Japanese and English messages.
- User Linking-based mentions with Production-scoped Checker and assignee resolution.
- Deterministic card fixtures and focused coverage for links, previews, comments, truncation, and safe mention behavior.

### Changed

- Discord embed accents now follow the Kitsu Task Status color, with a neutral fallback for missing or invalid colors.
- Task Type is rendered as plain text and the duplicate Status metadata field is removed.
- WFA mentions the configured Checker, RETAKE mentions the assignee, and DONE has no mention by default.
- Kitsu and Google Drive links, preview images, and comment/assignee details are included only when safely available.
- Recipient IDs are validated, deduplicated, bounded, and used consistently for visible mentions and AllowedMentions.

## v0.4.1

### Changed

- Documentation and release metadata now identify the current candidate as v0.4.1 while preserving the historical v0.4.0 entry.
- Documentation asset cache identity is refreshed so updated operator guidance is served after deployment.

### Fixed

- Clean-clone and runtime documentation loading now avoid reusing an older same-origin docs asset.

## v0.4.0

### Changed

- `/bot/setup` is now the main operator setup and project routing surface
- Guided Setup, Manual Setup, and Setup Status were removed from the normal operator flow
- Discord Guild ID became project-level and is required for new classic project setup
- Bot Settings now focuses on shared bot/runtime prerequisites instead of project destination setup
- Discord Bot Token updates from Bot Settings now persist across restarts instead of applying only to the current process
- Production notification routing is managed by stable Production + Task Type identities and supports staged reorder, destination changes, and fail-closed stale-resource handling
- Current Production routing diagnostics verify the linked Guild, managed channels, ownership, and required Discord permissions before mutation
- Public operator documentation and route inventory now match the current seven-step setup and Production-scoped User Linking flow

### Added

- Historical release detail: [`docs/releases/RELEASE_NOTES_v0.4.0.md`](docs/releases/RELEASE_NOTES_v0.4.0.md)
- Deterministic JP/EN Discord notification rendering with safe mention and audit behavior
- Current IA routing editor regression coverage and Discord permission/readiness diagnostics

### Fixed

- Bot Settings token rotation no longer appears lost after normal container recreate/redeploy when the live DB is preserved
- Fully validated Kitsu/Discord/routing state now reports `overall_notification_readiness: "ready"` instead of remaining in a Discord-pending state
- Routing deletion confirmation no longer blocks the surrounding staged-save form through nested native form validation
- Restored the documented read-only `/bot/docs` and `/bot/docs/site.jsx` aliases and included the static docs assets in the runtime image

## v0.1.0

### Added

- OSS onboarding files: `.env.example`, `conf.toml.example`, `CONTRIBUTING.md`, `SECURITY.md`
- GitHub issue templates for bug reports, feature requests, and security redirect guidance
- Pull request template, CODEOWNERS, label guidance, and release checklist
- First public-ready release notes for the v0.1.0 release
- Historical screenshot guidance is preserved in `docs/archive/screenshots/README.md`.

### Changed

- README rewritten for clearer onboarding, setup flow, debug vs production guidance, and v0.1.0 release presentation
- Notification routing now emits explicit observability logs for route dispatch, send result, and drop visibility
- Setup flow now reports partial failure clearly and attempts best-effort rollback
- SQLite startup now configures WAL, busy timeout, and graceful shutdown logging
- README now presents the project as a release-ready OSS with clearer hero section and release focus
- Release checklist now reflects the v0.1.0 sanity checks and verification flow

### Fixed

- Setup no longer reports false success after Discord channel or webhook provisioning failures
- Unmatched notifications no longer disappear silently when no fallback webhook is configured
- Initial repository onboarding path is now understandable without prior operator context

### Security

- Auth cookie handling hardened for trusted reverse proxy deployments
- Runtime credentials separated from admin login credentials
- FileBrowser restricted to an explicit debug profile with secrets excluded from mounts
