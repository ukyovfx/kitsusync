<p align="center"><img src="docs/images/logo.svg" width="120" alt="KitsuSync logo"></p>

# KitsuSync

[![Build](https://img.shields.io/badge/build-GitHub%20Actions-blue)](#)
[![Docker](https://img.shields.io/badge/runtime-Docker-2496ED)](#quick-start)
[![License](https://img.shields.io/badge/license-Apache--2.0-green)](#license)
[![Security Policy](https://img.shields.io/badge/security-policy-important)](#contributing-and-security)
[![Latest release](https://img.shields.io/github/v/release/ukyovfx/kitsusync?color=orange)](https://github.com/ukyovfx/kitsusync/releases/latest)

KitsuSync is a Kitsu x Discord pipeline bridge for VFX and animation teams. It polls Kitsu, detects task changes, and posts structured Discord notifications with setup and admin tools in the browser.

**Current source baseline: 1.0.0.** See the [latest GitHub Release](https://github.com/ukyovfx/kitsusync/releases/latest) for the current published version and assets. KitsuSync is focused on small and mid-size CG/VFX and indie animation team workflows; it is not intended to replace enterprise production tracking systems.

## Screenshots

![Dashboard](docs/images/screenshot-dashboard.png)

![Connections](docs/images/screenshot-connections.png)

## Why This Repo Exists

KitsuSync helps teams that already track production in Kitsu but need Discord to act like an operator-friendly notification surface instead of a manual status relay.

- Poll Kitsu and post only meaningful task changes
- Create and manage Discord routing from the browser
- Keep setup, login, and admin tooling in one service
- Stay deployable with Docker Compose and SQLite

## What It Solves

- Sends Kitsu task updates to Discord without manual copy/paste.
- Routes notifications into one forum channel per task type, with the task's status shown as forum tags and mentions resolved from Kitsu data.
- Helps operators create and manage the Discord forum channels and tags for each production from the browser.
- Keeps lightweight change state in SQLite so only new changes are posted.

## Architecture

```text
Kitsu API
  -> KitsuSync poller
  -> SQLite change tracking
  -> Discord bot delivery (forum channels)

Browser admin UI
  -> /bot/login
  -> /bot/setup
  -> /bot/admin
```

## Current Source Baseline (1.0.0)

- v0.2.0: Setup Wizard/operator clarity and setup-surface role consistency
- v0.2.1: repository rename/public URL alignment to `ukyovfx/kitsusync`
- v0.3.0: operational hardening (log redaction, side-effect-free Discord test endpoint, partial-failure cleanup hardening)
- v0.3.1: Discord notification message UX refinement
- v0.4.1: release-candidate maintenance update for the v0.4.0 setup/admin flow, documentation alignment, and release asset cache refresh
- v0.4.2: status-aware Discord notification cards, safe User Linking-based mentions, and bounded card rendering
- v0.4.3: safe Kitsu endpoint auto-discovery and validated fresh-initialization URL fallback
- v0.4.4: status-aware notification cards and Production-level Discord notification language selection
- v0.5.1: accepted v0.5.0 product changes plus release-tag provenance validation correction; consult the release notes for version-specific verification status
- v0.9.8: forum-based notification model with status-driven handoff notifications, Connections-screen credential setup (Kitsu Bot API token), and the current admin UI; consult the release notes for version-specific verification status
- v0.9.9: security and audit hardening (trusted-proxy gate, security headers, project webhook URLs encrypted at rest, audit/decision write-failure logging), dependency updates, and setup/health screens surfacing wiring dependencies, WFA recipient basis, and public-route reachability; consult the release notes for version-specific verification status
- v0.9.10: hotfix for admin sign-in failing with 403 through the public URL (the CSRF origin check now also honors the configured public origin)
- v0.9.11: WFA notification recipients restored to the department-supervisor chain (Kitsu Supervisors who belong to the task type's department), matching the fixed operating model; consult the release notes for version-specific verification status
- 1.0.0: first public stable release (the 0.9.x line was internal development); the morning digest can be turned off on the Bot settings page (default on); Operator Guide added and the setup documentation corrected for first-time adopters; TROUBLESHOOTING rewritten for the forum model

For release history, see `CHANGELOG.md` and the [GitHub Releases](https://github.com/ukyovfx/kitsusync/releases) page. Per-version release notes live with their GitHub Releases.

## Limitations (Current)

Current limitations are intentionally conservative:

- Not an enterprise pipeline platform or ShotGrid replacement.
- Discord resource rollback during setup is best-effort, not full orchestration.
- Admin review and System Status surfaces are still required for some recovery paths.
- Setup depends on correct Discord bot permissions and Kitsu reachability.
- Notification routing is bot-based: signals are posted into per-task-type forum channels and the morning digest is sent by DM. The webhook routing of older versions is no longer the delivery path.
- Discord channel mutations are restricted to verified KitsuSync-owned Production resources and fail closed on stale or ambiguous ownership.
- SQLite is suitable for lightweight/small deployments, not large multi-node scale-out.

For production use, see `docs/SETUP_FOR_STUDIOS.md` and verify routing and operational load against your expected notification volume.

## Roadmap
The following items are tracked as future improvement areas:

- Project-scoped multi-project admin management
- Additional audit and diagnostics improvements
- Safer delete-and-recreate handling for existing Discord channel layouts
- Direct Kitsu task deep links in notifications
- UI controls for `@here` routing and broader mention policies
- More explicit setup dry-run and confirmation workflows
- Screenshot asset completion for public marketing/release pages

If you need these capabilities, keep them in roadmap planning as explicit scoped changes rather than ad-hoc local patches.

## UI Surfaces

- `/bot/login` — admin sign-in
- `/bot/setup` — primary setup and project routing surface
- `/bot/admin/bot` — shared bot/runtime prerequisites and token rotation
- `/bot/admin/projects` — review/edit for existing project-to-guild assignment
- `/bot/admin/health` — single System Status surface for status, verification, and diagnostics
- `/bot/admin` — operational dashboard: system health, active projects, warnings
- `/bot/admin/users` — map Kitsu users to Discord IDs for @mentions

Legacy capture guidance is preserved in [`docs/archive/screenshots/`](docs/archive/screenshots/).

## Getting Started

See `docs/QUICK_START.md` for a 5-minute startup guide.
See `docs/OPERATOR_GUIDE.md` for what KitsuSync does, what to prepare, and how it adapts to your Kitsu data.
See `docs/SETUP_WIZARD.md` for the current Project Management-first setup flow reference.

## Repository Layout

```text
docker-compose.yml        App + optional FileBrowser(debug profile only)
.env.example              Environment variable template
conf.toml.example         App configuration template
src/                      Go application source
tpl/                      Discord message templates
scripts/                  Maintainer and deployment validation scripts
deploy/                   Supported deployment tooling and examples
docs/                     User guides, product contracts, and historical records
```

## Requirements

- Docker
- Docker Compose
- A reachable Kitsu server
- A Discord server where the bot can create forum channels
- A reverse proxy in production if you want `/bot/*` under the same public host

For the Discord bot, use the `bot` OAuth2 scope with `Manage Channels`, `Manage Threads`, `View Channel`, `Send Messages`, `Send Messages in Threads`, `Embed Links`, and `Read Message History` — or copy the invite URL generated on the Connections screen (`/bot/admin/bot`), which carries exactly these permissions. Administrator is not required. Keep Presence Intent and Message Content Intent off. Enable Server Members Intent when using User Linking, because that screen reads the Guild member list to offer Discord users for linking.

## Quick Start

### 1. Clone and prepare config

```bash
git clone https://github.com/ukyovfx/kitsusync.git
cd kitsusync
cp .env.example .env.local
cp conf.toml.example conf.toml
mkdir -p data
sudo chown 10001:10001 data   # the app container runs as uid 10001 and must be able to write its database
```

### 2. Fill in `.env.local`

KitsuSync can start without Kitsu or Discord credentials. In that case `/health` stays available and the Web UI runs in setup-required mode with polling and notifications paused.

For browser-first setup:

1. Start the app with secret fields empty.
2. Open `/bot/login` and sign in with a Kitsu manager/admin account. The login screen does not take a Kitsu URL: set `KITSU_HOSTNAME` in `.env.local` beforehand (or use a previously saved setting). Plain `http://` is accepted for localhost, private-network IPs, and `host.docker.internal`; other hosts need `https://`.
3. Open `/bot/setup` and configure the dedicated Kitsu runtime connection.
4. Configure the Discord Bot Token in Bot Settings, then assign Guild IDs during production setup.

Existing installations may continue supplying `KITSU_HOSTNAME` through environment/config files; Kitsu credentials are configured via the Kitsu Bot API token on the Connections screen (`/bot/admin/bot`). Browser admin sessions remain separate from background runtime authentication.

### 3. Review `conf.toml`

`conf.toml.example` already points secret values at environment variables. Common values to review:

- `kitsu.hostname`

### 4. Start the app

<!-- PUBLIC COMPOSE ROUTE -->
```bash
export KITSUSYNC_APP_VERSION="$(tr -d '\r\n' < VERSION)"
docker compose up -d --build
docker compose ps
docker compose logs -f app
```
<!-- END PUBLIC COMPOSE ROUTE -->

Health check:

```bash
curl http://localhost:8090/health
```

Expected response:

```json
{"status":"ok"}
```

`/ready` reports the runtime mode as `setup_required`, `configured`, or
`degraded`. `/health` is process/local-runtime health only; use `/ready` for
operational readiness. Do not expose KitsuSync directly to the public internet;
place production deployments behind the documented authenticated reverse-proxy
boundary.

If you want a quick release-readiness sanity check after boot:

```bash
docker compose ps
docker compose logs --tail=50 app
curl http://localhost:8090/health
```

Production recreation now uses the hardened `/usr/local/sbin/kitsusync-deploy`
wrapper described in `docs/PRODUCTION_BOOTSTRAP.md` and `docs/ENVIRONMENTS.md`.

## First-Time Setup Flow

### Direct local access

- Login page: `http://localhost:8090/bot/login`
- Project Management: `http://localhost:8090/bot/setup`
- Bot Settings: `http://localhost:8090/bot/admin/bot`
- System Status: `http://localhost:8090/bot/admin/health`
- Admin: `http://localhost:8090/bot/admin`

### Behind a reverse proxy

Use the public `/bot/*` paths exposed by your proxy, for example:

- `/bot/login`
- `/bot/setup`
- `/bot/admin/bot`
- `/bot/admin/health`
- `/bot/admin`

### Operator checklist

1. Open `/bot/login` and sign in with your Kitsu manager or admin account.
2. Review shared bot/runtime prerequisites in `/bot/admin/bot`.
3. Open `/bot/setup` and complete the Production connection flow: Readiness, Production, Discord Server, Forum, Review, Execute, and Complete.
4. Enter a Discord Server / Guild ID per project during `/bot/setup` Step 2. This is required for new project routing.
5. Use `/bot/admin/projects` only for review/edit of existing project guild assignment.
6. If setup fails after partial Discord provisioning, rollback is best-effort and manual cleanup may still be required before retrying.
7. Review routing and user mappings in `/bot/admin`, and use `/bot/admin/health` for status and remediation details.

## Environment Variables

See `.env.example` for the full template. Copy it to `.env.local` — the Compose file passes that file to the app — and never commit it to git.

### Required for most installs

- `KITSU_HOSTNAME`
- `DISCORD_BOT_TOKEN` (or save the token on the Connections screen instead)

### Optional

- `DISCORD_GUILD_ID` (legacy/shared fallback only; new project setup uses project-level Guild ID)
- `DISCORD_WEBHOOK_URL` (legacy; not a delivery path in the forum notification model)
- `FB_USERNAME` (debug profile only)
- `FB_PASSWORD` (debug profile only — generate with: `openssl rand -base64 20`)

## Debug vs Production

### Production defaults

- `app` starts by default.
- `editor` does not start by default.
- Runtime secrets must stay in the protected `.env.local` wrapper input or your deployment secret store. Never commit secret files to git.
- The app is expected to run behind a trusted reverse proxy if you expose `/bot/*` publicly.

### Debug profile

Start FileBrowser only when you explicitly need it:

```bash
docker compose -f docker-compose.yml -f docker-compose.debug.yml --profile debug up -d editor
```

FileBrowser is for local/debug inspection only.

- It is not recommended for production.
- It does not mount `.env`.
- It does not mount `conf.toml`.
- It does not mount `sqlite.db`.
- It does not mount runtime credential storage.

## Routing Behavior

KitsuSync posts each task into a forum channel per task type in the production's Discord server. The task's current status is shown as forum tags on the post, and mentions are sent as new messages inside the post. Recipients are resolved from Kitsu: for an approval, the task's reviewer first, then the supervisors of the task type's department, then the Discord server's administrators. See `docs/OPERATOR_GUIDE.md` for the full notification model.

## Production Notes

- Cookies are hardened for HTTPS and trusted reverse proxy operation.
- `SameSite=Lax` is intentionally used to preserve login redirect flows.
- `X-Forwarded-Proto` is trusted only when your reverse proxy overwrites it.
- Do not expose the app directly to the internet without a properly configured reverse proxy.
- Large first-time syncs can temporarily hit Discord rate limits. For an existing Kitsu with many tasks, start with `ignoreMessagesDaysOld = 7` and widen it after setup is stable.
- If nginx proxies `/bot/`, set `proxy_read_timeout 300;` so long Discord setup calls do not appear as false browser-side 504 failures.

Example `/bot/` nginx snippet:

```nginx
location /bot/ {
    proxy_pass http://127.0.0.1:8090;
    proxy_read_timeout 300;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

KitsuSync trusts `X-Real-IP`, `X-Forwarded-For` and `X-Forwarded-Proto` only from a peer on loopback. With the Docker bridge network the proxy usually reaches the container from the bridge gateway (for example `172.17.0.1`), which is not loopback, so every visitor would share one login rate-limit slot. In that case set the operator setting `app.trusted_proxy_cidrs` to the proxy's network, comma-separated (for example `172.17.0.0/16`); leaving it empty keeps the loopback-only behavior. The login log line `admin login client address classified` shows whether a request was seen as `loopback`, `trusted_proxy` or `direct`. Only list networks that contain nothing but your own reverse proxy.

## Preview Images

Discord preview thumbnails require Kitsu preview files to be reachable without interactive browser auth. If your Kitsu deployment protects preview files differently, add a reverse-proxy rule for the preview endpoint.

Example nginx snippet:

```nginx
location ~ ^/api/pictures/thumbnails/preview-files/ {
    proxy_pass http://localhost:5000;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
}
```

## Troubleshooting

### `Initial Kitsu authentication failed`

- Check `KITSU_HOSTNAME`
- Verify the Kitsu Bot API token saved on the Connections screen (`/bot/admin/bot`) is valid

### Notifications are not arriving

- Check `docker compose logs -f app`
- Check the Discord bot token on the Connections screen (`/bot/admin/bot`)
- Check System Status (`/bot/admin/health`) for recipient or delivery problems

### Setup failed partway through

- The setup screen now reports failure explicitly.
- Partial Discord resources are rolled back on a best-effort basis.
- Re-run setup only after reading the returned `FAIL:` / `WARN:` lines.

### FileBrowser is not reachable

- This is expected unless you started the debug profile explicitly.

## Documentation

- Template variables and custom preset guide: `docs/TEMPLATES.md`
- Dev vs production environment setup: `docs/ENVIRONMENTS.md`
- First-time studio setup walkthrough: `docs/SETUP_FOR_STUDIOS.md`
- Error messages and System Status troubleshooting: `docs/TROUBLESHOOTING.md`
- Historical v0.4.4 authenticated E2E procedure: [`docs/archive/releases/V044-AUTHENTICATED-E2E.md`](docs/archive/releases/V044-AUTHENTICATED-E2E.md)

## Contributing and Security

- Contributor guide: `CONTRIBUTING.md`
- Security reporting: `SECURITY.md`
- Changelog: `CHANGELOG.md`
- Latest published release notes: [GitHub Releases](https://github.com/ukyovfx/kitsusync/releases/latest)
- Historical screenshot guidance: [`docs/archive/screenshots/CAPTURE_GUIDE.md`](docs/archive/screenshots/CAPTURE_GUIDE.md)
- Future per-version release notes: GitHub Releases

## License

Apache License 2.0. See [`LICENSE`](LICENSE).

This project is a fork of [keshon/kitsu-to-discord-task-notification](https://github.com/keshon/kitsu-to-discord-task-notification) (Apache 2.0). Keep the upstream copyright and `NOTICE` (if any) when redistributing.

The KitsuSync name and logo (`docs/images/logo.svg`) and artwork derived from them (for example `docs/images/social-preview.png` and `docs/images/release-v0.9.8.png`) are not covered by the Apache License 2.0 and remain the property of the project owner. You may use the logo to refer to KitsuSync, but you may not use it as branding for another product or service, modify it, or use it in a way that implies endorsement by the project. One exception: the bot icon (`docs/images/bot-icon.png`) is provided so you can run your own KitsuSync bot, and you may use it freely as the avatar of that bot.
