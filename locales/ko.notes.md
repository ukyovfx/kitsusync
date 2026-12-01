# Korean (`ko`) Language Pack Notes

## 1. EN vs JA Disagreements (Followed EN)
Per translation rules, the English (`en`) text was used as the source of truth whenever EN and JA diverged:
- `wizard.plan_blocked`: EN says `"This plan requires review and cannot be executed."` whereas JA specifies resolving duplicate channel names or ownership info. Followed EN.
- `wizard.execute_hint`: EN states execution is available only after explicit confirmation on the review screen; JA describes safely applying confirmed changes. Followed EN.
- `wizard.complete_message`: EN says `"Channel settings were saved for %s."` whereas JA says connection settings (`接続設定`). Followed EN.
- `setup_result.cleanup_started`: EN includes the cause (`"database transaction failed after Discord provisioning; attempting Discord cleanup"`), whereas JA omits the DB failure clause. Followed EN.
- `connections.persistence_now` / `connections.persistence_restart`: EN explicitly refers to `"Token changes"` / `"saved token"`, whereas JA refers generally to settings (`変更` / `保存済みの設定`). Followed EN.
- `production_routing.pause` / `production_routing.resume`: EN refers to `"notifications"` while JA refers to `"routing"` (`ルーティング`). Followed EN.
- `production_routing.dry_run`: EN says `"Check without sending"`; JA says `"dry-run を確認"`. Followed EN.
- `copy.bot_connection_checking`: EN says `"Bot account setup..."`; JA says `"Bot接続を確認中..."`. Followed EN.
- `copy.kitsu_production`, `copy.production_type`, `copy.select_production_type`, `copy.production_id`: EN uses `"project"` / `"Project"`; JA uses `"プロダクション"` / `"Production"`. Followed EN (`프로젝트`).
- `copy.step3`: EN says `"Step 3: Assign Discord Server / Guild"`; JA says `"Step 3: Discordサーバーを選択"`. Followed EN.

## 2. Phrases Without an EN Source
- `notifications.handoff_episode_refired` (`src/handoff_notify.go` L86): `fmt.Sprintf("再確定（%d回目）", count)` has no English branch in code. Translated from Japanese as `"재확정 (%d회차)"`.

## 3. Ambiguous Keys / Context Notes
- `notifications.handoff_error_unknown` (`src/handoff_interactions.go` L587): EN uses lowercase `kitsusync`; normalized to `KitsuSync` in Korean per the fixed-term rule.
- `notifications.handoff_reply_ok` / `notifications.handoff_reply_ok_answered` / `notifications.handoff_reply_comment`: Translated `"OK"` as `"확인"` for natural Korean UI copy (instead of leaving `"OK"`).
- `workflow.template`: EN `"Current cg template comparison"` translated as `"현재 CG 템플릿 비교"`.

## 4. Glossary Choices
- **Fixed terms (untranslated):** `KitsuSync`, `Kitsu`, `AYON`, `Discord`, `Zou`, `Web Publisher`
- **Status short forms (untranslated where EN uses short forms):** `WFA`, `Retake` / `RETAKE`, `Done` / `DONE`, `Todo` / `TODO`, `WIP`, `READY`
- **Production:** `프로덕션` (and `프로젝트` where EN uses `project`)
- **Task Type:** `태스크 유형`
- **Handoff:** `에셋 전달` (short form: `전달`)
- **Guild / Server:** `길드` / `서버`
- **Bot:** `봇`
- **Webhook:** `웹훅`
- **Morning digest:** `아침 다이제스트`
- **Check without sending:** `전송하지 않고 확인`
- **Assignee / Assignees:** `담당자`
- **Submitter:** `제출자`
