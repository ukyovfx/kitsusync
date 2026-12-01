# Spanish (`es`) Language Pack Notes

## 1. Missing English Source
- **`notifications.handoff_episode_refired`**: No English source string exists in the codebase; only the Japanese string `再確定（%d回目）` appears in `src/handoff_notify.go`. Translated from Japanese as `"Reconfirmado (%d.ª vez)"` while preserving `%d`.

## 2. EN vs. JA Disagreements (Followed EN)
- **`wizard.plan_blocked`**: EN says `"This plan requires review and cannot be executed."`, whereas JA says to resolve channel name duplicates or ownership info (`チャンネル名の重複または所有情報を解決してください。競合が残っているため、次へ進めません。`). Followed EN (`"Este plan requiere revisión y no se puede ejecutar."`).
- **`setup_result.cleanup_started`**: EN says `"database transaction failed after Discord provisioning; attempting Discord cleanup"`, whereas JA says `"Discord リソースのクリーンアップを開始しました"` ("Discord resource cleanup started"). Followed EN.
- **`copy.kitsu_production` / `copy.production_type` / `copy.select_production_type` / `copy.production_id`**: EN uses `"Project"` (`"Kitsu project"`, `"Project type"`, `"Select project type"`, `"Project ID"`), while JA uses `"Production"` / `"プロダクション"`. Followed EN (`"Proyecto"`).
- **`copy.bot_connection_checking`**: EN says `"Bot account setup..."`, whereas JA says `"Bot接続を確認中..."` ("Checking Bot connection..."). Followed EN.
- **`wizard.execute_hint`**: EN says `"Execution is available only after explicit confirmation on the review screen."`, whereas the `init()` override in JA says `"内容確認で同意した内容を安全に反映しています。"` ("Safely applying what was agreed on the review screen."). Followed EN.
- **`wizard.complete_message`**: EN says `"Channel settings were saved for %s."`, whereas the `init()` override in JA says `"%s の接続設定を保存しました。"` ("Connection settings saved for %s."). Followed EN.
- **`notifications.transition_ready_to_done`**: EN says `"Completed without additional work"`, whereas JA says `"作業完了・承認されました"` ("Work completed and approved"). Followed EN.

## 3. Ambiguous Keys & Context Decisions
- **`workflow.template`** (`"Current cg template comparison"`): `"cg template"` appears to refer to a CG production/pipeline template; translated literally as `"Comparación actual de plantilla cg"`.
- **`copy.japanese`** (`"Japanese"`): Translated as `"Japonés"` (the language option name in the UI).
- **`notifications.handoff_card_line`** (`"%s: %s ← from %s's %s"`): Kept the 4 `%s` placeholders in their exact positional order (`EntityName`, `product`, `SourceAuthorName`, `SourceTaskTypeName`) as `"%s: %s ← de %s (%s)"`.
- **`notifications.handoff_delivered_from_author`** (`"Delivered from %s's %s task."`): Kept the 2 `%s` placeholders in their exact positional order (`author`, `sourceType`) as `"Entregado por %s desde la tarea %s."`.

## 4. Glossary Choices
- **Fixed / untranslated terms**: `KitsuSync`, `Kitsu`, `AYON`, `Discord`, `Zou`, `Web Publisher`, `Bot`, `Task Type`, `Guild`, `webhook`, `token`, `WFA`, `Retake` / `RETAKE`, `Done`, `Todo`, `WIP`, `OK`, `kitsusync`.
- **Production**: `Producción` / `Producciones` (capitalized when referring to the Kitsu Production entity, matching EN).
- **Handoff**: `Entrega` (e.g., `Entregas de assets`, `Entrega recibida`).
- **Assignee**: `Responsable` / `Responsables`.
- **Stale**: `Obsoleto`.
- **Routing**: `Enrutamiento`.
- **Register**: Polite, plain business Spanish (`usted` for direct user prompts and instructions; infinitives for buttons and menu actions).
