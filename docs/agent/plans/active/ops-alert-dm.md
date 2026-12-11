# Plan: ops alerts to an admin DM

Owner request 2026-12-11: operations alerts should be deliverable to
the administrator's Discord DM, not only to a channel. The ops-alert
channel is unset in production, so the status page shows undeliverable
alerts as a current problem; the owner prefers DM over dedicating a
channel.

Design (additive; channel and webhook routes unchanged):
- New setting `app.ops_alert_dm_user_id` (Discord user snowflake),
  accessor next to AppOpsAlertChannelID in runtime_credentials.go.
- Connections page: a DM recipient field under the ops-alert channel
  field. Primary form is a select of linked Discord users (from the
  user-linking mappings, label = display name + ID) with a
  not-configured option, auto-submit on change like the channel
  select. If linked users are unavailable, fall back to a free-text
  snowflake input mirroring the channel fallback. If the linking
  mappings are not readable from the setup package, ship the text
  field only and say why in the report.
- Save handler mirrors saveOpsAlertChannelSetting (snowflake
  validation, clear on empty, persistence errors surfaced).
- sendOpsAlert gains a "dm" destination: open the DM channel via the
  existing discord helpers (cached OpenDMChannel + SendDirectMessage)
  and count it in delivered / no-destination logic exactly like the
  channel branch. Failure logging uses destination="dm".
- HasOpsAlertDestination: DM user set + bot token present counts as a
  destination (status-page current-problem logic follows).
- Display row on the connections page shows the DM setting state.
- Locale keys for the new label/invalid message in all 7 catalogs
  (ja/en in i18n_catalog.go, others in locales/*.json, exact JSON
  format preserved). Copy states purpose/state only.
- Tests: delivery branch (dm success, dm failure with other
  destination absent, no-destination), HasOpsAlertDestination with DM,
  save validation/clear, field rendering. Follow the existing
  ops_alert_channel_test.go / ops_alert_delivery_test.go patterns.

Out of scope: multiple DM recipients, removing the channel route,
changing webhook behavior.

## Part 2: remove the operation-pattern box (owner request 2026-12-11)

The 「運用：外部運用」 box on the connections page is unnecessary.
Remove its rendering: renderOperationPatternStatusLine and
renderOperationPatternForm stop being emitted. Keep the underlying
setting, save handler, and behavior branches untouched (an environment
already set to external keeps working; fresh installs keep the current
default). Delete now-unused locale keys only if parity tests allow
(all 7 catalogs together); otherwise leave the keys. Update tests
that assert the box's presence.
