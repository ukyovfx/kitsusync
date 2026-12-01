# Notes de traduction — Français (`fr`)

## Sources sans équivalent anglais (EN)
- `notifications.handoff_episode_refired` : présent uniquement en japonais dans `src/handoff_notify.go` (`"再確定（%d回目）"`). Traduit à partir du japonais en `"Reconfirmé (%de fois)"` (avec le placeholder `%d` conservé).

## Divergences entre les sources EN et JA (EN suivi conformément aux règles)
- `copy.kitsu_production` (`"Kitsu project"` vs `"Kitsuプロダクション"`) → `"Projet Kitsu"`
- `copy.production_type` (`"Project type"` vs `"プロダクションの種類"`) → `"Type de projet"`
- `copy.select_production_type` (`"Select project type"` vs `"プロダクションの種類を選択"`) → `"Sélectionner le type de projet"`
- `copy.production_id` (`"Project ID"` vs `"Production ID"`) → `"ID du projet"`
- `copy.step3` (`"Step 3: Assign Discord Server / Guild"` vs `"Step 3: Discordサーバーを選択"`) → `"Étape 3 : Attribuer un serveur / Guild Discord"`
- `copy.bot_connection_checking` (`"Bot account setup..."` vs `"Bot接続を確認中..."`) → `"Configuration du compte Bot..."`
- `wizard.plan_blocked` (`"This plan requires review and cannot be executed."` vs message JA détaillant les conflits de noms/propriété) → `"Ce plan nécessite une vérification et ne peut pas être exécuté."`
- `wizard.execute_hint` (`"Execution is available only after explicit confirmation on the review screen."` vs `"内容確認で同意した内容を安全に反映しています。"`) → `"L'exécution n'est disponible qu'après confirmation explicite sur l'écran de vérification."`
- `wizard.complete_message` (`"Channel settings were saved for %s."` vs `"%s の接続設定を保存しました。"`) → `"Les paramètres de salon ont été enregistrés pour %s."`
- `setup_result.cleanup_started` (`"database transaction failed after Discord provisioning; attempting Discord cleanup"` vs `"Discord リソースのクリーンアップを開始しました"`) → `"échec de la transaction de base de données après le provisionnement Discord ; tentative de nettoyage Discord"`
- Plusieurs clés `setup_result.*` emploient `project` en EN contre `プロダクション` en JA ; le terme `"projet"` a été retenu pour suivre l'EN.

## Choix de glossaire
- **Production / Productions** : conservé tel quel (`Production` / `Productions`), terme identique en français dans le contexte studio/Kitsu.
- **Task Type** : traduit par `"type de tâche"` (ou `"Type de tâche"` en début d'intitulé).
- **Handoff** : traduit par `"passation"` (ex. `"Passation reçue"`, `"Passations d'assets"`), terme clair et idiomatique en pipeline d'animation/VFX.
- **Channel** : traduit par `"salon"` (terminologie officielle de Discord en français).
- **Guild vs Discord server** : `"Guild"` est conservé là où la source EN emploie `Guild` (`Guild Discord`), et `"serveur Discord"` là où la source EN emploie `Discord server`.
- **Token** : traduit par `"jeton"` (`jeton Bot`, `jeton enregistré`).
- **Mapping** : traduit par `"correspondance"`.
- **Stale** : traduit par `"obsolète"`.
- **Dry-run / Check without sending** : traduit par `"Vérifier sans envoyer"`.
- **Retake** : conservé comme nom de statut (`RETAKE`, `"Un retake a été demandé"`) lorsque le terme désigne le statut/retake studio, et `"révision"` dans les formulations générales de la source EN (`"A revision is needed"` → `"Une révision est nécessaire"`).
- **Termes fixes conservés sans modification** : `KitsuSync`, `Kitsu`, `AYON`, `Discord`, `Zou`, `Web Publisher`, `WFA`, `Retake`/`RETAKE`, `Done`, `Todo`, `WIP`, `Bot`, `webhook`.
