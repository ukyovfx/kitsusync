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
KITSU_RUNTIME_EMAIL=bot@yourstudio.com
KITSU_RUNTIME_PASSWORD=your-runtime-password

DISCORD_BOT_TOKEN=your-bot-token
DISCORD_GUILD_ID=optional-fallback-server-id
```

Leave `DISCORD_WEBHOOK_URL` empty for now — Project Management sets up routing in the browser.

---

## Step 2 — Start the app

<!-- LOCAL DEVELOPMENT ONLY -->
```bash
export KITSUSYNC_APP_VERSION="$(tr -d '\r\n' < VERSION)"
docker compose up -d --build
```

Wait for the app to be ready:

```bash
docker compose logs -f app
```
<!-- END LOCAL DEVELOPMENT ONLY -->

You should see within a few seconds:

```
HTTP server listening on :8090
```

Verify health:

```bash
curl http://localhost:8090/health
# Expected status: 200 OK with runtime.mode set to setup_required or configured
```

If you get a 502 or connection refused, the app is still starting — wait a moment and retry.

---

## Step 3 — Open Project Management

1. Open `http://YOUR_SERVER:8090/bot/login` in a browser. For local development use `http://127.0.0.1:8090/bot/login`.
2. Sign in with your Kitsu manager or admin account.
3. If sign-in reports that no Kitsu host is configured, set `KITSU_HOSTNAME` in `.env.local`, restart the app, and try again — the login screen itself has no URL field.
4. Complete the dedicated Kitsu runtime connection in `/bot/setup`. Until it succeeds, polling and notifications remain paused.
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


1. In Kitsu, change a task status to **WFA**, **Retake**, or **Done**.
2. Watch the logs: `docker compose logs -f app`
3. Look for `Notification route dispatch` followed by a send result.
4. Check the task type's forum channel in Discord — a post for the task appears (or a new message lands in its existing post) within one poll cycle.

---

## What's next

| Task | Where |
|------|-------|
| Monitor system health | `/bot/admin` (dashboard) |
| Create a new Production connection | `/bot/setup` |
| Manage an existing Production | `/bot/admin/projects?project=<production-id>` |
| Review/edit guild per project | `/bot/admin/projects` |
| Add more user/checker mappings | `/bot/admin/users` |
| Set per-project storage links | `/bot/admin/projects?project=<production-id>&tab=storage-settings` |
| Detailed setup flow reference | `docs/SETUP_WIZARD.md` |
| Troubleshooting | `docs/TROUBLESHOOTING.md` |

---

## Production deployment

Production deployment uses only the root-installed
`/usr/local/sbin/kitsusync-deploy` boundary with the repository-root Compose model,
an immutable approved image, provenance manifest, and explicit normal or
recovery mode. Do not run production Compose directly. See
`docs/PRODUCTION_BOOTSTRAP.md` for bootstrap and `docs/ENVIRONMENTS.md` for the supported contract.
