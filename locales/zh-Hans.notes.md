# Simplified Chinese (`zh-Hans`) Translation Notes

## 1. EN vs JA Disagreements (Followed EN)
Per translation rules, when English (`en`) and Japanese (`ja`) sources differed, the English text was used as the source of truth:
- `wizard.plan_blocked`: EN says `"This plan requires review and cannot be executed."` (`"此计划需要审核，无法执行。"`), whereas JA mentions resolving duplicate channel names or ownership info.
- `setup_result.cleanup_started`: EN says `"database transaction failed after Discord provisioning; attempting Discord cleanup"` (`"Discord 配置完成后数据库事务失败；正在尝试清理 Discord 资源"`), whereas JA only mentions starting Discord resource cleanup.
- `setup_result.no_guild`, `setup_result.unsupported_type`, `setup_result.already_configured`, `setup_result.completed`, `setup_result.partial_failure`, `copy.kitsu_production`, `copy.production_type`, `copy.select_production_type`, `copy.production_id`: EN uses `"project"` / `"Project ID"` (`"项目"` / `"项目 ID"`), whereas JA uses `"プロダクション"` (`"Production"`).
- `copy.bot_connection_checking`: EN says `"Bot account setup..."` (`"正在设置 Bot 账号..."`), whereas JA says checking Bot connection.
- `wizard.execute_hint`: EN says `"Execution is available only after explicit confirmation on the review screen."` (`"仅在确认页面明确确认后方可执行。"`), whereas the later `init()` JA override says safely applying consented changes.
- `notifications.handoff_error_unknown`: EN uses `"kitsusync"`, normalized to `"KitsuSync"` in the Simplified Chinese text to match the fixed-term casing.

## 2. Phrases Without an EN Source in Code
- `notifications.handoff_episode_refired`: In `src/handoff_notify.go`, `event.EpisodeLabel = fmt.Sprintf("再確定（%d回目）", count)` has only a Japanese literal and no English branch. Translated from JA as `"再次确认（第 %d 次）"`, preserving the `%d` placeholder.

## 3. Ambiguous / Context-Dependent Keys
- `copy.step3`: EN says `"Step 3: Assign Discord Server / Guild"` (`"步骤 3：分配 Discord 服务器"`). Combined `"Server / Guild"` into `"Discord 服务器"` for natural Simplified Chinese UI wording, consistent with `channel_plan.*`.
- `workflow.template`: EN says `"Current cg template comparison"` (`"当前 CG 模板对比"`). `"cg"` was capitalized as `"CG"` for standard Chinese technical formatting.
- `tpl/chs/description.tpl`: Kept `[Kitsu]` and `[Drive]` link labels untranslated, matching both `tpl/eng/description.tpl` and `tpl/rich/description.tpl`.

## 4. Glossary Decisions
- **Fixed terms (kept as-is)**: `KitsuSync`, `Kitsu`, `AYON`, `Discord`, `Zou`, `Web Publisher`
- **Status names (kept as-is where English short forms are used)**: `WFA`, `Retake` / `RETAKE`, `Done`, `Todo`, `WIP`, `READY`
- **Bot / Webhook**: `Bot` / `Discord Bot`, `Webhook` (kept as standard technical terms in Chinese)
- **Production / Project**: `项目` (used consistently for `Production` and `project`)
- **Task Type**: `任务类型`
- **Discord Guild / Server**: `Discord 服务器`
- **Handoff / Asset handoffs**: `交接` / `素材交接`
- **Morning digest**: `晨间摘要`
- **Assignee / Reviewer**: `负责人` / `审核人`
- **Token**: `令牌`
- **Check without sending**: `仅检查不发送`
- **Stale**: `已过期` / `过期引用`
