# Traditional Chinese (`zh-Hant`) Translation Notes

## 1. Glossary Decisions

### Fixed Terms (kept untranslated)
- **Brand / System names**: `KitsuSync`, `Kitsu`, `AYON`, `Discord`, `Zou`, `Web Publisher`, `kitsusync` (lowercase in `notifications.handoff_reply_unconfirmed`, matching EN).
- **Status short forms**: `WFA`, `RETAKE` (kept as-is where the EN source uses the short form).
- **Technical / UI tokens**: `Webhook`, `ID`, `OK`, `CG` (`workflow.template`), `Alt` (`wizard.row_move_hint`), `Drive` (Google Drive link label in `tpl/cht/description.tpl`, matching `tpl/rich/description.tpl`).

### Domain & UI Terms
| English | Traditional Chinese (`zh-Hant`) | Notes |
| --- | --- | --- |
| Production / Project | 專案 | Unified as `專案` across UI and setup messages for natural studio terminology; `Production ID` / `Project ID` → `專案 ID`. |
| Task Type | 任務類型 | Translated consistently (e.g., `wizard.task_type`, `channel_plan.task_type`). |
| Discord Guild / Server | Discord 伺服器 / 伺服器 | Translated `Guild` as `伺服器` for consistency with `Discord server`. |
| Channel | 頻道 | `text channel` → `文字頻道`. |
| Category | 分類 | `Discord category` → `Discord 分類`. |
| Bot | 機器人 | `Bot Connection` → `機器人連線`, `Bot token` → `機器人權杖`. |
| Token | 權杖 | `BOT TOKEN` → `機器人權杖`. |
| Assignee | 負責人 | `Unassigned` → `未指派`. |
| Handoff | 素材交接 / 交接項目 | `Asset handoffs` → `素材交接`; specific handoff item → `交接項目`. |
| Check without sending | 僅檢查不發送 | Used for both `ia.check_without_sending` and `production_routing.dry_run`. |
| Morning digest | 每日晨報 | `📋 Morning digest — %s` → `📋 每日晨報 — %s`. |
| Comment / Comment by | 留言 / 留言者 | Used in notification card labels. |

## 2. EN vs JA Disagreements (EN Followed)
- `setup_result.cleanup_started`: EN states `"database transaction failed after Discord provisioning; attempting Discord cleanup"`, whereas JA only states `"Discord リソースのクリーンアップを開始しました"`. Translated from EN.
- `wizard.plan_blocked`: EN states `"This plan requires review and cannot be executed."`, whereas JA describes duplicate channel names / ownership conflicts. Translated from EN.
- `wizard.execute_hint`: EN states `"Execution is available only after explicit confirmation on the review screen."`, whereas JA in `init()` states `"内容確認で同意した内容を安全に反映しています。"`. Translated from EN.
- `wizard.complete_message`: EN states `"Channel settings were saved for %s."`, whereas JA in `init()` states `"%s の接続設定を保存しました。"`. Translated from EN (`"已儲存 %s 的頻道設定。"`).
- `copy.production_id`, `copy.kitsu_production`, `copy.production_type`, `copy.select_production_type`: EN uses `Project` while JA uses `Production`. Both map cleanly to `專案`.
- `notifications.transition_ready_done`: EN states `"Completed without additional work"`, whereas JA states `"作業完了・承認されました"`. Translated from EN (`"已完成（無需額外作業）"`).

## 3. Ambiguities & Scope Notes
- `workflow.template` (`"Current cg template comparison"`): `cg` was capitalized to `CG` (`目前 CG 範本比較`) to match standard Traditional Chinese typography.
- `notifications.*` keys cover inline ja/en phrases from `src/api/discord/forum_signal.go`, `src/notification_digest_forum.go`, `src/handoff_notify.go`, `src/handoff_interactions.go`, `src/api/discord/discord.go`, and `src/api/discord/notification_foundation.go`.
- In `src/api/discord/forum_signal.go`, `handoffSignalLines` appends `" — " + product` to `"🔁 Handoff received"` when `product != ""`, and `"Version: "` before `version`; `notifications.handoff_received` and `notifications.handoff_version` store the base phrases without trailing dynamic values.
