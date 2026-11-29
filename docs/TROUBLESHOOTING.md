# Troubleshooting

Production deployments and recovery on the author's managed server use
`/usr/local/sbin/kitsusync-deploy` only; use
`sudo /usr/local/sbin/kitsusync-inspect` for the safe, read-only production
status surface. See `docs/PRODUCTION_BOOTSTRAP.md`. If you installed with
Docker Compose on your own server (the public route in
`docs/QUICK_START.md`), the Compose commands below apply to your install;
they are marked as local-development diagnostics because the managed server
must not be operated with them.

## How notifications work now

KitsuSync watches Kitsu task status changes and speaks on Discord:

- One forum channel per task type, one post per task, the Kitsu status shown
  as a forum tag.
- A status change that needs a person posts a mention message in the task's
  post: approval requests go to the task's reviewer, then to Supervisors who
  belong to the task type's department in Kitsu, then to the admin. Retakes
  and completions go to the assignee.
- A morning digest (direct message, 09:00 JST) collects unresolved items
  from previous days. It can be turned off on the Bot settings page.
- Handoff notifications can carry an OK button the receiver presses to
  confirm; the confirmation is written back into Kitsu as a comment.

When something does not arrive, look at the Health page
(`/bot/admin/health`) first: it surfaces unresolved recipient and delivery
problems. The app log is the second place to look.

## Quick diagnostics

<!-- LOCAL DEVELOPMENT ONLY -->
```bash
docker compose ps
docker compose logs --tail=50 app
curl http://localhost:8090/health
```
<!-- END LOCAL DEVELOPMENT ONLY -->

A healthy app returns `{"status":"ok"}` on `/health`. Build and runtime
state are on `/ready`, not on `/health`.

## Startup failures

### `read conf.toml: configured path is a directory`

`conf.toml` was never copied, so Docker created a directory in its place.

```bash
cp conf.toml.example conf.toml
```

Then start the app again.

### `env file .env.local not found`

The app reads `.env.local` (not `.env`).

```bash
cp .env.example .env.local
```

### The app crash-loops with a database or file-permission error

The app runs as user `10001` and cannot use a root-owned `data` directory.

```bash
sudo chown 10001:10001 data
```

Then start the app again. The same applies to files inside `data` that were
created by root (for example by a root-run container): they must be owned by
`10001` and readable only by that user.

### The first sign-in fails, or Kitsu is reported unreachable

The sign-in screen has no Kitsu URL field: the app authenticates against
`KITSU_HOSTNAME` from `.env.local`, so set it to your real Kitsu address
before the first sign-in. From inside the container, plain `http://` Kitsu
addresses are accepted only for loopback, `host.docker.internal`, private
network addresses, and shared VPN addresses; a public Kitsu address must use
`https://`.

### The Discord bot does not come online

On a healthy start the log shows `BOT_TOKEN_FULLY_COMPATIBLE`. If it does
not, re-check the bot token on the Connections screen (`/bot/admin/bot`) —
the value saved there is what the running app uses.

## Setup problems

### "Guild not accessible" in the Discord step

The bot is not in your server, or the Guild ID is wrong. Invite the bot with
the invite URL generated on the Connections screen; it carries the full
permission set (Manage Channels, Manage Threads, View Channel, Send
Messages, Send Messages in Threads, Embed Links, Read Message History).

### User Linking shows no server members

Enable the Server Members Intent for the bot in the Discord Developer
Portal (Bot tab), then restart the app.

### The Kitsu step cannot authenticate

KitsuSync connects as a dedicated Kitsu bot account, not as you. Create it
in Kitsu first (Bots page → New Bot → Admin role → API token) and paste the
token on the Connections screen. The full walkthrough is Part 1 of
`docs/SETUP_FOR_STUDIOS.md`.

## Notifications not arriving

Work through these in order:

1. **Health page.** `/bot/admin/health` lists current problems, including
   recipients that could not be resolved and deliveries that failed.
2. **The task's forum post.** If no post exists for the task, the status
   change was outside the notification model (for example an intermediate
   status, which only updates the post's tag once a post exists).
3. **Recipients.** Approval mentions resolve as reviewer → department
   supervisors → admin. If nobody was mentioned, check in Kitsu that the
   task type has a department and that a Supervisor belongs to it; there is
   deliberately no fallback to all supervisors.
4. **User Linking.** A person can only be mentioned after their Kitsu
   account is linked to their Discord account on the Team page
   (`/bot/admin/users`).
5. **Timing.** A mention normally lands within about 1.5 minutes of the
   status change (a poll of about 60 seconds plus a 30-second aggregation
   window). Rapid back-and-forth status changes are suppressed by design:
   a round trip under 3 minutes, or 4 or more transitions in an hour,
   sends no mention.
6. **Digest.** The morning digest covers unresolved items from previous
   days only, and only while it is on (Bot settings page). Items from today
   arrive tomorrow.

## Handoff OK buttons are disabled

Buttons work only after the interaction receiver is registered: the app's
public key and public URL on the Connections screen, and the Interactions
Endpoint URL (`https://YOUR_HOST/interactions`) saved in the Discord
Developer Portal. Messages sent before registration keep their disabled
buttons — Discord does not re-render old messages. New handoffs after
registration carry working buttons.

## Sign-in and session problems

- Sessions last 8 hours; after that, sign in again.
- If every admin form submit fails with 403 through your public URL, your
  version predates the 0.9.10 fix for the origin check. Update.
- The admin UI needs cookies for the app's own host. `SameSite=Lax` is
  intentional; do not change it.

## Preview images or Kitsu links point somewhere unreachable

Notification cards link to Kitsu using the address the team opens (the
Kitsu external address on the Connections screen). If cards link to an
internal address your team cannot open, set the external address there; if
it is empty, the app falls back to the connection address, which may be an
internal one.

## Database problems

- Treat `data` as one unit: `sqlite.db` and `runtime-secret.key` belong
  together. Without the key, the credentials stored in the database cannot
  be read back, and the bot tokens must be entered again.
- `database is locked` / `SQLITE_BUSY`: make sure only one app instance is
  running against the same `data` directory.

## Updating

Compose installs: back up `data` as one unit, `git pull` (or download the
new release), rebuild, and check `/health` — the full procedure, including
rollback, is in Part 6 of `docs/SETUP_FOR_STUDIOS.md`. Managed-server
installs use the deployment wrapper described above.

## FileBrowser is not reachable

Expected. FileBrowser only starts with the debug profile:

```bash
docker compose -f docker-compose.yml -f docker-compose.debug.yml --profile debug up -d editor
```

It is not intended for production use. See `docs/ENVIRONMENTS.md`.

## Log lines worth knowing

| Log line | Meaning |
|----------|---------|
| `BOT_TOKEN_FULLY_COMPATIBLE` | The Discord bot token was accepted and the bot is connected |
| `[FATAL] read conf.toml: configured path is a directory` | `conf.toml` is a directory; copy `conf.toml.example` to `conf.toml` as a file |
| `[FATAL] failed to connect database` | The app cannot open the database; check ownership of `data` (user `10001`) |
| `runtime_file_permissions_failed` | A file in `data` is not owned by / not readable by the app user |
