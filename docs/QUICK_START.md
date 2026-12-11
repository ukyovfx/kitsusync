# Quick Start

Get KitsuSync running in about 5 minutes.

---

## Prerequisites checklist

Before you begin, confirm you have:

- [ ] Docker and Docker Compose installed on the local development machine
- [ ] Kitsu running and reachable from that machine (test: `curl http://YOUR_KITSU_HOST/api/`)
- [ ] Discord server where the bot can be granted the required permissions
- [ ] Discord **Bot Token** — create one at [discord.com/developers/applications](https://discord.com/developers/applications) (Bot tab → Reset Token)
- [ ] One or more Discord **Guild IDs** — enable Developer Mode in Discord settings, then right-click each target server → Copy Server ID
- [ ] A Kitsu manager/admin account for the browser setup flow

> **Bot permissions required:** Manage Channels, Manage Threads, View Channel, Send Messages, Send Messages in Threads, Embed Links, and Read Message History. Administrator is not required. Keep Presence Intent and Message Content Intent off. Enable Server Members Intent when using User Linking, because KitsuSync reads the Guild member list to offer Discord users for linking.
> The Connections screen (`/bot/admin/bot`) generates an invite URL with exactly these permissions; if you build the URL yourself, use OAuth2 → URL Generator with scope `bot` and the permissions above.

---

## Route A — one command (recommended)

`kitsusync-ctl.sh` installs, updates, uninstalls, and checks KitsuSync on the same Compose route described below. It needs Docker with the Compose v2 plugin, git, and curl, and it asks before anything destructive.

```bash
curl -fsSLO https://raw.githubusercontent.com/ukyovfx/kitsusync/master/scripts/kitsusync-ctl.sh
bash kitsusync-ctl.sh install      # clones into ~/kitsusync, creates the config files, starts the app
bash kitsusync-ctl.sh status       # installed tag, container state, health
bash kitsusync-ctl.sh update       # backs up data first, then switches to the newest release and restarts
bash kitsusync-ctl.sh uninstall    # removes containers and image; keeps data unless --purge-data
```

- Add `--dry-run` to any command to print what it would run without changing anything.
- `--yes` skips the prompts; `--dir DIR` picks the checkout (default `~/kitsusync`); `--tag vX.Y.Z` picks a release (default: the newest one).
- The script creates `.env.local` and `conf.toml` only when they are missing (never overwrites them), and asks for your Kitsu URL (`KITSU_HOSTNAME`) if `.env.local` has none yet. If skipped (or with `--yes`), set `KITSU_HOSTNAME` in `.env.local` before the first sign-in (see Route B, Step 1).
- After install, continue at Step 3 below.

## Route B — manual steps

## Step 1 — Clone and configure

```bash
git clone https://github.com/ukyovfx/kitsusync.git
cd kitsusync
cp .env.example .env.local
cp conf.toml.example conf.toml
mkdir -p data
sudo chown 10001:10001 data   # the app container runs as uid 10001 and must be able to write its database
```

For browser-first setup, the credential values below may remain empty and are filled in later from the browser. `KITSU_HOSTNAME` is the exception: set it to your Kitsu URL before the first sign-in, because the login screen authenticates against it and does not take a URL itself. Plain `http://` is accepted for localhost, private-network IPs, and `host.docker.internal`; other hosts need `https://`.

```env
KITSU_HOSTNAME=http://YOUR_KITSU_HOST/        # include http:// and trailing slash

DISCORD_BOT_TOKEN=your-bot-token
DISCORD_GUILD_ID=optional-fallback-server-id
```

There is no Kitsu password for KitsuSync: the runtime signs in with the Kitsu bot's API token, which you save in the browser in Step 3. Routing is also set up in the browser; there is no webhook URL to configure.

---

## Step 2 — Start the app

<!-- PUBLIC COMPOSE ROUTE -->
```bash
export KITSUSYNC_APP_VERSION="$(tr -d '\r\n' < VERSION)"
docker compose up -d --build
```
<!-- END PUBLIC COMPOSE ROUTE -->

Wait for the app to be ready:

```bash
docker compose logs -f app
```

You should see within a few seconds:

```
HTTP server listening on :8090
```

Verify health:

```bash
curl http://localhost:8090/health
# Expected: 200 OK with {"status":"ok"} — readiness detail (setup_required / configured) is at /ready
```

If you get a 502 or connection refused, the app is still starting — wait a moment and retry.

---

## Step 3 — Open Project Management

1. Open `http://127.0.0.1:8090/bot/login` in a browser **on the same host**. The Compose file binds port 8090 to the host's loopback interface (127.0.0.1) only, so the page will not answer from another machine until you put an SSH tunnel or a reverse proxy in front of it.
2. Sign in with your Kitsu manager or admin account.
3. If sign-in reports that no Kitsu host is configured, set `KITSU_HOSTNAME` in `.env.local`, restart the app, and try again — the login screen itself has no URL field.
4. Save the Kitsu bot API token on the Connections screen (`/bot/admin/bot`), then complete the dedicated Kitsu runtime connection in `/bot/setup`. Until it succeeds, polling and notifications remain paused.
5. Configure Discord in Bot Settings (`/bot/admin/bot`), then connect each Production in `/bot/setup` and manage it from `/bot/admin/projects`.

Invalid credentials or a temporary Kitsu outage do not stop the Web UI. Reauthenticate from the setup flow; saved configuration is retained. Browser session tokens are not reused by background polling. Do not expose port 8090 directly to the public internet.

The normal operator flow now moves through these stages:

| Stage | What it does |
|------|-------------|
| Readiness | Checks the Kitsu connection and bot prerequisites |
| Production | Selects the Kitsu Production |
| Discord server | Selects the Discord server (guild) |
| Forum | Reviews the per-task-type forum channels and tags to create or reuse |
| Review | Confirms the exact create/reuse results before anything is written |
| Run / Done | Creates the forums and finishes the connection |

Connection tests do not create Discord resources. Project setup creates the category, forum channels, and tags only after the confirmation step.

---

## Step 4 — Verify notifications

If Project Setup fails after partial Discord provisioning, rollback is best-effort. If the UI does not show **Safe to retry**, check the setup output and `docs/TROUBLESHOOTING.md` before running it again.

Two mappings decide whether the test produces a mention — finish them first if you have not:

1. **Task Statuses** (`/bot/admin/bot/statuses`): assign your Kitsu statuses to the approval / retake / done roles. Unassigned statuses still create forum posts, but no mentions.
2. **User Linking** (`/bot/admin/users`): link each Kitsu person to their Discord account, or mentions have nobody to reach.

1. In Kitsu, change a task status to **WFA**, **Retake**, or **Done**.
2. Watch the logs: `docker compose logs -f app`
3. Look for errors in the log output.
4. Check the task type's forum channel in Discord — a post for the task appears (or a new message lands in its existing post) within about a minute and a half.

---

## What's next

| Task | Where |
|------|-------|
| Monitor system health | `/bot/admin` (dashboard) |
| Create a new Production connection | `/bot/setup` |
| Manage an existing Production | `/bot/admin/projects?project=<production-id>` |
| Review/edit guild per project | `/bot/admin/projects` |
| Link Kitsu users to Discord accounts | `/bot/admin/users` |
| Assign statuses to notification roles | `/bot/admin/bot/statuses` |
| Set per-project storage links | `/bot/admin/projects?project=<production-id>&tab=storage-settings` |
| Detailed setup flow reference | `docs/SETUP_WIZARD.md` |
| Troubleshooting | `docs/TROUBLESHOOTING.md` |

---

## Production deployment

<!-- PUBLIC COMPOSE ROUTE -->
The Compose route above is the supported route for your own server. Keep the app behind a reverse proxy or tunnel (port 8090 is loopback-only by default), and back up the `data` directory as one unit (database + `runtime-secret.key`) before updating.

To update: back up `data`, then `git pull` (or download the new release), then `docker compose up -d --build`, and check `/health` and the Health page. On the one-command route, `kitsusync-ctl.sh update` takes the data backup, switches the release, and checks health; the Route A section above explains it. To roll back, check out the previous release tag and rebuild; if the app cannot read your data after a rollback, restore the `data` backup.

(The root-installed `/usr/local/sbin/kitsusync-deploy` wrapper described in `docs/PRODUCTION_BOOTSTRAP.md` is the original author's managed-server tooling. You do not need it to run KitsuSync.)
<!-- END PUBLIC COMPOSE ROUTE -->
