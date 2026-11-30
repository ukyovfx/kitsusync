# Operator Guide

This guide is for the person who will run KitsuSync at their own studio. It explains what KitsuSync does once it is installed, what you need to prepare, the order to configure things in, and how KitsuSync adapts to *your* Kitsu data. For the install commands themselves, see `docs/QUICK_START.md`; for a detailed first-time setup walkthrough, see `docs/SETUP_FOR_STUDIOS.md`.

## What KitsuSync is

KitsuSync watches task status changes in [Kitsu](https://www.cg-wire.com/kitsu) and speaks up on Discord so the right person notices at the right time. Kitsu stays the single source of truth for tasks and reviews. KitsuSync never changes a task's status — the one exception is that when someone presses the handoff OK button, KitsuSync posts the acknowledgment as a comment on the Kitsu task, written on that person's behalf.

KitsuSync does not connect to AYON or any other tool. If your pipeline tools (for example a publish add-on) update Kitsu statuses, KitsuSync picks those changes up from Kitsu like any other status change.

## What you get

- **One forum channel per task type** (Compositing, Lighting, …), created automatically. Inside it, **one post per task**, and the task's current status is shown as a forum tag on the post.
- **Mention messages inside the post** when something needs a person:
  - A task enters a "waiting for approval" status → the task's **reviewer** is mentioned. If there is no reviewer, the **department supervisors** (see below) are mentioned; if there are none either, the **administrators of your Discord server** (members whose roles carry the Administrator permission) are.
  - A task enters a "retake" status → the **assignee** is mentioned.
  - A task enters a "done" status → the **assignee** is mentioned (acknowledgment).
  - A task reaches a done-type status and a **handoff** is wired from its task type → the assignees of the downstream tasks are notified, with an **OK button** they can press to confirm receipt (buttons need the public-URL setup described below).
  - Someone is **@mentioned in a Kitsu comment** → only that person is notified.
- **A morning digest by DM (09:00 JST, UTC+9)** listing what is still waiting on you from previous days: approvals where you are the reviewer, retakes assigned to you, and handoffs you have not confirmed yet. If you do not want it, the digest can be turned off on the Bot settings page.
- **Silence for everything else.** Publishes themselves never notify. Intermediate status changes only update the forum tag. Comments without a mention notify nobody.

Small print that prevents noise: mentions are collected over a 30-second window and only the final state is sent; if a status flips back and forth quickly (or many times within an hour), the mention is quietly suppressed and the reason is kept in KitsuSync's internal decision record. The notification language (Japanese / English) is selectable per production.

## How KitsuSync adapts to your Kitsu

KitsuSync does not require a specific studio setup. It derives who to notify from your Kitsu data, so three things are worth arranging in Kitsu:

1. **Statuses — you map them to roles.** KitsuSync does not hard-code status names. After setup, open the **Task Statuses** page in KitsuSync and assign each of your Kitsu statuses to one of three roles: *waiting for approval*, *retake*, or *done*. Statuses you leave unassigned produce no mentions. Kitsu's default statuses map naturally (Waiting For Approval / Retake / Done), but renamed or custom statuses work the same way — the mapping is studio-wide and takes a minute.
2. **Departments and supervisors.** A "department supervisor" means: a Kitsu person whose **position is Supervisor** *and* who belongs to the **department of the task's task type**. So in Kitsu, give each task type a department, and make sure your supervisors have the Supervisor position and belong to the departments they oversee. Narrowing a person's departments narrows exactly what they get approval mentions for.
3. **Discord linking.** Mentions and DMs can only reach people whose Kitsu person is linked to a Discord account. Do this on the **Users** page in KitsuSync (one row per person).

## What to prepare

- [ ] A machine that stays on, with **Docker and Docker Compose** (a small Linux server is ideal).
- [ ] Your **Kitsu (Zou) instance**, reachable from the KitsuSync container. Use an address the container can actually reach (for a Kitsu on the same host, `host.docker.internal` or the host's LAN IP work). Note: plain `http://` is accepted only for local / private addresses; a public hostname must use `https://`.
- [ ] A **dedicated Kitsu bot for KitsuSync** (created on Kitsu's Bots page, and added to the team of each Production it serves). KitsuSync acts through this bot's API token — it has no password. An Admin-role bot also works and is the safer choice when there are several Productions: a bot that is not on a Production's team sees nothing from that Production.
- [ ] A **Discord server** where you can add a bot, and a **Discord application** created in the [Discord Developer Portal](https://discord.com/developers/applications) (you will need its bot token).
- [ ] *Optional, for the handoff OK buttons:* a **public HTTPS address** that reaches KitsuSync (reverse proxy, tunnel, etc.). Without it, everything except the buttons works; people confirm handoffs by changing the status in Kitsu instead.

New to creating bots? Parts 1–2 of `docs/SETUP_FOR_STUDIOS.md` walk through creating both the Kitsu bot user and the Discord application, screen by screen.

## Configuration order

The short version — details are in `docs/QUICK_START.md` and `docs/SETUP_FOR_STUDIOS.md`.

1. Clone the repository, copy `conf.toml.example` to `conf.toml`, create the `data` directory (owned by user `10001`), set `KITSU_HOSTNAME` in `.env.local` to the Kitsu address the container will use, then `docker compose up -d` and check `/health`.
2. Open `/bot/login` and sign in with your own Kitsu account (it needs a manager or admin role in Kitsu — a plain artist account cannot sign in).
3. Run the **setup wizard**: choose the production → the Discord server → the forum channels → confirm → execute. Forum channels and status tags are created for you.
4. Open **Connection settings** and save the Kitsu bot token and the Discord bot token. Invite the bot to your server first, using the invite link shown on that page.
5. Open the **Task Statuses** page and assign your statuses to the three roles (see above).
6. *Optional:* open the **Handoff wiring** page and connect task types (for example: when Rendering is done, notify Compositing).
7. Open the **Users** page and link each member's Kitsu person to their Discord account.
8. Check the Kitsu side once more: task types have departments; supervisors have the Supervisor position and the right departments.
9. *Optional, buttons:* in Connection settings, register the Discord application's **public key** and your **public URL**; then in the Discord Developer Portal, set the application's **Interactions Endpoint URL** to `https://<your-address>/interactions`.
10. **Smoke test:** in Kitsu, set one task to your "waiting for approval" status. Within about a minute and a half, a post appears in that task type's forum channel and the reviewer is mentioned.

## Day-to-day operation

- The **Health** page shows current problems and when each connection was last confirmed working.
- If a mention you expected did not arrive, check the **Health** page first — unresolved recipient and delivery problems are listed there — and the app log (`docker compose logs app`), which records why each notification was sent or held back.
- Back up the `data` directory as one unit — the SQLite database and `runtime-secret.key` belong together. Without the key, the tokens stored in the database cannot be decrypted, so a database-only backup cannot be restored.
- There is nothing to operate daily. KitsuSync polls Kitsu about once a minute, so a status change typically reaches Discord within about a minute and a half.
- Updates are published as GitHub Releases; see "Updating KitsuSync" in `docs/SETUP_FOR_STUDIOS.md`. On a Compose install made with `kitsusync-ctl.sh`, `update` takes the data backup (a `data-backup-*.tar.gz` next to `data`) before it changes anything, and prints the rollback steps if the health check fails.
- To remove the containers and image, use `kitsusync-ctl.sh uninstall`. It keeps `data` unless you pass `--purge-data`, which asks you to type the data path before deleting anything. Keep the `data` backup until you have checked the new release.

## Feedback — please

KitsuSync is a personal project, shared so other studios can try it. If something is confusing, broken, or does not fit how your studio works, please say so: open a **GitHub Issue** on this repository, or message the author directly. Short notes are enough — "this screen was unclear", "we expected X to happen", "this does not work with our statuses". Reports like that are reviewed one by one and shape what gets fixed next.

Two expectations, to be fair: KitsuSync is maintained by one person, so reports are answered on a best-effort basis, with no guaranteed response time. And please keep private data out of public issues — logs and screenshots can contain names, Discord IDs, and internal addresses. For anything sensitive, use the private reporting route in `SECURITY.md` instead.
