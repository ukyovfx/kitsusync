#!/usr/bin/env bash
# kitsusync-ctl: install, update, uninstall, and inspect KitsuSync on the public
# Docker Compose route (a plain user checkout + docker compose). It never touches
# the managed-server deploy route (deploy/ helpers, /usr/local/sbin).
#
#   kitsusync-ctl.sh install   [--dir DIR] [--tag TAG] [--yes]
#   kitsusync-ctl.sh update    [--dir DIR] [--tag TAG] [--yes]
#   kitsusync-ctl.sh uninstall [--dir DIR] [--yes] [--purge-data]
#   kitsusync-ctl.sh status    [--dir DIR]
#   global: --dry-run   print every command that would run; change nothing
#
# KITSUSYNC_CTL_HEALTH_TIMEOUT (seconds, default 120) bounds the health wait.
set -eu

REPO_URL="https://github.com/ukyovfx/kitsusync.git"
HEALTH_URL="http://127.0.0.1:8090/health"
DEFAULT_DIR="${HOME}/kitsusync"
DATA_UID=10001

CMD=""
DIR=""
DIR_GIVEN=0
TAG=""
ASSUME_YES=0
PURGE_DATA=0
DRY_RUN=0
ANSWER=""
KITSU_HOSTNAME_SET=0

if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_OK=$'\033[32m'; C_WARN=$'\033[33m'; C_FAIL=$'\033[31m'; C_OFF=$'\033[0m'
else
  C_OK=""; C_WARN=""; C_FAIL=""; C_OFF=""
fi

# ---- terminal output -------------------------------------------------------

step()  { printf '\n[%s/%s] %s\n' "$1" "$2" "$3"; }
ok()    { printf '%s[ ok ]%s %s\n' "$C_OK" "$C_OFF" "$*"; }
warn()  { printf '%s[warn]%s %s\n' "$C_WARN" "$C_OFF" "$*"; }
note()  { printf '       %s\n' "$*"; }
fail()  { printf '%s[fail]%s %s\n' "$C_FAIL" "$C_OFF" "$*" >&2; }
die()   { fail "$*"; exit 1; }

# outcome TEXT: report a change as done, or as pending in dry-run.
outcome() {
  if [ "$DRY_RUN" = 1 ]; then note "would: $*"; else ok "$*"; fi
}

# run CMD...: execute, or print the command in dry-run mode.
run() {
  if [ "$DRY_RUN" = 1 ]; then
    printf '       + %s\n' "$(printf '%q ' "$@")"
    return 0
  fi
  "$@"
}

# ask LABEL DEFAULT: sets ANSWER; empty or missing input takes DEFAULT.
ask() {
  local reply=""
  if [ "$ASSUME_YES" = 1 ]; then ANSWER="$2"; return 0; fi
  printf '%s [%s]: ' "$1" "$2"
  IFS= read -r reply || true
  ANSWER="${reply:-$2}"
}

# confirm QUESTION: yes only on an explicit y/yes. --yes skips the question.
confirm() {
  local reply=""
  if [ "$ASSUME_YES" = 1 ]; then return 0; fi
  printf '%s [y/N]: ' "$1"
  IFS= read -r reply || true
  case "$reply" in y|Y|yes|YES|Yes) return 0 ;; *) return 1 ;; esac
}

# confirm_typed PATH: the user must type PATH exactly. --yes never skips this.
confirm_typed() {
  local reply=""
  printf 'To confirm, type the full data path exactly (or press Enter to cancel):\n> '
  IFS= read -r reply || true
  [ "$reply" = "$1" ]
}

usage() {
  cat <<'EOF'
Usage:
  kitsusync-ctl.sh install   [--dir DIR] [--tag TAG] [--yes]
  kitsusync-ctl.sh update    [--dir DIR] [--tag TAG] [--yes]
  kitsusync-ctl.sh uninstall [--dir DIR] [--yes] [--purge-data]
  kitsusync-ctl.sh status    [--dir DIR]
  global option: --dry-run (print commands, change nothing)

DIR defaults to ~/kitsusync. TAG defaults to the newest vX.Y.Z release (master if none).
Uninstall keeps the data directory unless --purge-data is given; --purge-data always
asks you to type the data path, even with --yes.
EOF
}

# ---- checks ----------------------------------------------------------------

check_prereqs() {
  local missing=""
  command -v docker >/dev/null 2>&1 || missing="${missing:+$missing, }docker"
  docker compose version >/dev/null 2>&1 || missing="${missing:+$missing, }docker compose (v2 plugin)"
  command -v git >/dev/null 2>&1 || missing="${missing:+$missing, }git"
  command -v curl >/dev/null 2>&1 || missing="${missing:+$missing, }curl"
  if [ -n "$missing" ]; then
    fail "missing prerequisite(s): $missing"
    note "install Docker Engine with the Compose v2 plugin, git and curl, then re-run"
    exit 1
  fi
  ok "docker, docker compose v2, git and curl found"
}

# dir_state DIR: prints fresh | checkout | other.
dir_state() {
  if [ -f "$1/docker-compose.yml" ] && [ -d "$1/.git" ]; then
    echo checkout
  elif [ ! -e "$1" ] || { [ -d "$1" ] && [ -z "$(ls -A "$1")" ]; }; then
    echo fresh
  else
    echo other
  fi
}

validate_tag() {
  case "$TAG" in
    ""|-*|*[!A-Za-z0-9._-]*) die "invalid release tag: '$TAG'" ;;
  esac
}

# resolve_tag: sets TAG to the newest vX.Y.Z release, or master when unavailable.
resolve_tag() {
  local refs latest
  if [ -n "$TAG" ]; then
    validate_tag
    ok "release tag: $TAG"
    return 0
  fi
  if ! refs="$(git ls-remote --tags --refs "$REPO_URL" 2>/dev/null)"; then
    warn "could not list release tags from $REPO_URL; using master"
    TAG=master
  else
    latest="$(printf '%s\n' "$refs" | sed -n -E 's#^.*refs/tags/(v[0-9]+\.[0-9]+\.[0-9]+)$#\1#p' | sort -V | tail -n 1)"
    if [ -n "$latest" ]; then
      TAG="$latest"
    else
      warn "no vX.Y.Z release tag found; using master"
      TAG=master
    fi
  fi
  ok "release tag: $TAG"
}

# export_app_version DIR: the compose file requires KITSUSYNC_APP_VERSION from VERSION.
export_app_version() {
  if [ -r "$1/VERSION" ]; then
    KITSUSYNC_APP_VERSION="$(tr -d '\r\n' < "$1/VERSION")"
  elif [ "$DRY_RUN" = 1 ]; then
    KITSUSYNC_APP_VERSION="<from VERSION>"
  else
    die "VERSION file missing in $1"
  fi
  export KITSUSYNC_APP_VERSION
}

compose() {
  run docker compose --project-directory "$DIR" -f "$DIR/docker-compose.yml" "$@"
}

# wait_health: polls the health URL for up to the timeout; dry-run only prints the probe.
wait_health() {
  local limit="${KITSUSYNC_CTL_HEALTH_TIMEOUT:-120}" waited=0
  if [ "$DRY_RUN" = 1 ]; then
    run curl -fsS --max-time 5 "$HEALTH_URL"
    note "would poll for up to ${limit}s"
    return 0
  fi
  until curl -fsS --max-time 5 "$HEALTH_URL" >/dev/null 2>&1; do
    [ "$waited" -lt "$limit" ] || return 1
    sleep 2
    waited=$((waited + 2))
  done
}

# is_kitsu_placeholder VALUE: 0 if empty or the .env.example placeholder.
is_kitsu_placeholder() {
  case "$1" in
    ""|"http://YOUR_KITSU_HOST"|"http://YOUR_KITSU_HOST/"|"https://YOUR_KITSU_HOST"|"https://YOUR_KITSU_HOST/")
      return 0 ;;
    *)
      return 1 ;;
  esac
}

# set_env_var FILE KEY VALUE: replaces KEY=... in FILE, or appends it if absent.
set_env_var() {
  local file="$1" key="$2" val="$3" tmp
  tmp="$(mktemp "${file}.XXXXXX")"
  if grep -q "^${key}=" "$file" 2>/dev/null; then
    KITSUSYNC_ENV_KEY="$key" KITSUSYNC_ENV_VAL="$val" awk '
      !done && index($0, ENVIRON["KITSUSYNC_ENV_KEY"] "=") == 1 {
        print ENVIRON["KITSUSYNC_ENV_KEY"] "=" ENVIRON["KITSUSYNC_ENV_VAL"]
        done = 1
        next
      }
      { print }
    ' "$file" > "$tmp"
  else
    cat "$file" > "$tmp"
    printf '%s=%s\n' "$key" "$val" >> "$tmp"
  fi
  cp "$tmp" "$file"
  rm -f "$tmp"
}

# prepare_config DIR: creates config files and the data directory, never overwrites.
prepare_config() {
  local d="$1" owner env_created=0 current_kitsu=""
  if [ -e "$d/.env.local" ]; then
    ok "kept existing .env.local"
  else
    run cp "$d/.env.example" "$d/.env.local"
    outcome "created .env.local from .env.example"
    env_created=1
  fi

  if [ -r "$d/.env.local" ]; then
    current_kitsu="$(sed -n 's/^KITSU_HOSTNAME=//p' "$d/.env.local" | head -n 1 | tr -d '\r')"
  fi
  if [ "$env_created" = 1 ] || is_kitsu_placeholder "$current_kitsu"; then
    KITSU_HOSTNAME_SET=0
    while :; do
      ask "Kitsu URL (http://... or https://..., Enter to skip)" ""
      [ -n "$ANSWER" ] || break
      case "$ANSWER" in
        http://?*|https://?*)
          ANSWER="${ANSWER%/}/"
          if [ "$DRY_RUN" = 1 ]; then
            outcome "set KITSU_HOSTNAME=$ANSWER in $d/.env.local"
          else
            set_env_var "$d/.env.local" "KITSU_HOSTNAME" "$ANSWER"
            ok "set KITSU_HOSTNAME=$ANSWER in .env.local"
          fi
          KITSU_HOSTNAME_SET=1
          break
          ;;
        *)
          warn "Kitsu URL must start with http:// or https://"
          ;;
      esac
    done
  else
    KITSU_HOSTNAME_SET=1
  fi

  if [ -e "$d/conf.toml" ]; then
    ok "kept existing conf.toml"
  else
    run cp "$d/conf.toml.example" "$d/conf.toml"
    outcome "created conf.toml from conf.toml.example"
  fi
  run mkdir -p "$d/data"
  if [ -d "$d/data" ]; then
    owner="$(ls -dn "$d/data" | awk '{print $3}')"
  else
    owner="$(id -u)"
  fi
  if [ "$owner" != "$DATA_UID" ]; then
    if [ "$DRY_RUN" = 1 ]; then
      run sudo chown "$DATA_UID:$DATA_UID" "$d/data"
    elif command -v sudo >/dev/null 2>&1 \
      && confirm "Set owner of $d/data from uid $owner to $DATA_UID:$DATA_UID with sudo?" \
      && sudo chown "$DATA_UID:$DATA_UID" "$d/data"; then
      ok "set owner of $d/data to $DATA_UID:$DATA_UID"
    else
      warn "data directory is owned by uid $owner; the app runs as uid $DATA_UID and cannot write its database"
      note "fix it with: sudo chown $DATA_UID:$DATA_UID $d/data"
    fi
  fi
}

rollback_help() { # PREV_TAG BACKUP_PATH
  note "previous tag : $1"
  note "data backup  : $2"
  note "to roll back, run these in order:"
  note "  git -C $DIR checkout $1"
  note "  KITSUSYNC_APP_VERSION=\"\$(tr -d '\\r\\n' < $DIR/VERSION)\" docker compose --project-directory $DIR -f $DIR/docker-compose.yml up -d --build"
  note "  if the app cannot read its data afterwards: stop the app, then tar -xzf $2 -C $DIR"
  note "logs: docker compose --project-directory $DIR -f $DIR/docker-compose.yml logs app"
}

# ---- commands --------------------------------------------------------------

# choose_dir LABEL: asks for the checkout directory unless --dir was given.
choose_dir() {
  if [ "$DIR_GIVEN" = 0 ] && [ -n "$1" ]; then
    ask "$1" "$DEFAULT_DIR"
    DIR="$ANSWER"
  fi
  [ -n "$DIR" ] || DIR="$DEFAULT_DIR"
  case "$DIR" in /*) ;; *) DIR="$PWD/$DIR" ;; esac
  DIR="${DIR%/}"
}

cmd_install() {
  local state total=5
  choose_dir "Install directory"
  state="$(dir_state "$DIR")"
  if [ "$state" = fresh ] && [ -z "$TAG" ]; then
    ask "Release tag (latest = newest vX.Y.Z)" "latest"
    [ "$ANSWER" = latest ] || TAG="$ANSWER"
  fi

  step 1 $total "Checking prerequisites"
  check_prereqs
  case "$state" in
    other) die "$DIR exists, is not empty, and is not a KitsuSync checkout" ;;
    fresh) resolve_tag ;;
    checkout) ok "existing checkout found at $DIR" ;;
  esac

  step 2 $total "Fetching KitsuSync"
  if [ "$state" = fresh ]; then
    run git clone --branch "$TAG" "$REPO_URL" "$DIR"
    outcome "cloned $TAG into $DIR"
  else
    if [ -n "$TAG" ]; then
      warn "--tag is ignored for an existing checkout; use 'update --tag $TAG' to change the version"
    fi
    ok "reusing the checkout as it is at $DIR"
  fi

  step 3 $total "Preparing configuration"
  prepare_config "$DIR"
  export_app_version "$DIR"

  step 4 $total "Building and starting containers (this can take several minutes)"
  compose up -d --build || die "docker compose up failed; see the output above"
  ok "containers started"

  step 5 $total "Waiting for the health check (up to ${KITSUSYNC_CTL_HEALTH_TIMEOUT:-120}s)"
  if ! wait_health; then
    fail "health check did not pass at $HEALTH_URL"
    note "logs: docker compose --project-directory $DIR -f $DIR/docker-compose.yml logs app"
    exit 1
  fi
  ok "health check passed"

  printf '\nSummary\n'
  note "install directory : $DIR"
  note "release tag       : ${TAG:-(existing checkout)}"
  note "data directory    : $DIR/data (keep it with the database and runtime-secret.key)"
  printf '\nNext step\n'
  note "open http://127.0.0.1:8090/bot/login in a browser on this host and sign in"
  note "with your Kitsu manager or admin account."
  if [ "$KITSU_HOSTNAME_SET" = 0 ]; then
    note "If the login page says no Kitsu host is configured, set KITSU_HOSTNAME in"
    note "$DIR/.env.local, then apply it with:"
    note "  KITSUSYNC_APP_VERSION=\"\$(tr -d '\\r\\n' < $DIR/VERSION)\" docker compose --project-directory $DIR -f $DIR/docker-compose.yml up -d"
  fi
}

cmd_update() {
  local state prev backup total=5
  choose_dir "Checkout directory"
  state="$(dir_state "$DIR")"
  [ "$state" = checkout ] || die "no KitsuSync install at $DIR (run 'install' first)"
  if [ -z "$TAG" ]; then
    ask "Target release tag (latest = newest vX.Y.Z)" "latest"
    [ "$ANSWER" = latest ] || TAG="$ANSWER"
  fi

  step 1 $total "Checking prerequisites and the current install"
  check_prereqs
  prev="$(git -C "$DIR" describe --tags --exact-match 2>/dev/null || git -C "$DIR" rev-parse --short HEAD)"
  ok "installed: $prev"
  git -C "$DIR" diff --quiet || die "$DIR has local changes to tracked files; commit or stash them and re-run"
  resolve_tag

  step 2 $total "Backing up data before any change"
  backup="$DIR/data-backup-$(date +%Y%m%d-%H%M%S).tar.gz"
  if [ -d "$DIR/data" ]; then
    run tar -C "$DIR" -czf "$backup" data || die "data backup failed; nothing was changed"
    outcome "data backed up to $backup"
  else
    note "no data directory yet; nothing to back up"
  fi

  step 3 $total "Switching checkout from $prev to $TAG"
  run git -C "$DIR" fetch --tags --force origin
  run git -C "$DIR" -c advice.detachedHead=false checkout "$TAG"
  export_app_version "$DIR"
  outcome "checkout is at $TAG"

  step 4 $total "Rebuilding and restarting containers (this can take several minutes)"
  if ! compose up -d --build; then
    fail "docker compose up failed"
    rollback_help "$prev" "$backup"
    exit 1
  fi
  ok "containers restarted"

  step 5 $total "Waiting for the health check (up to ${KITSUSYNC_CTL_HEALTH_TIMEOUT:-120}s)"
  if ! wait_health; then
    fail "health check did not pass at $HEALTH_URL after the update to $TAG"
    rollback_help "$prev" "$backup"
    exit 1
  fi
  ok "health check passed"

  printf '\nSummary\n'
  note "updated           : $prev -> $TAG"
  note "data backup       : ${backup}"
  note "keep the backup until you have checked the app in the browser"
}

cmd_uninstall() {
  local state total=3 has_data=0 data_fate
  choose_dir ""
  state="$(dir_state "$DIR")"
  [ "$state" = checkout ] || die "no KitsuSync install at $DIR"
  if [ -d "$DIR/data" ]; then has_data=1; fi

  step 1 $total "Checking the install"
  ok "install found at $DIR"

  printf '\nThis will:\n'
  note "- stop and remove the KitsuSync containers and the built image"
  if [ "$PURGE_DATA" = 1 ]; then
    note "- PERMANENTLY DELETE the data directory: $DIR/data"
  else
    note "- keep the data directory: $DIR/data"
  fi
  note "- keep the checkout at $DIR (.env.local and conf.toml stay there)"
  if ! confirm "Continue?"; then
    die "not confirmed; nothing was changed"
  fi
  if [ "$PURGE_DATA" = 1 ] && [ "$has_data" = 1 ]; then
    printf '\nThis deletes %s, including the database and runtime-secret.key.\n' "$DIR/data"
    confirm_typed "$DIR/data" || die "data deletion not confirmed; nothing was changed"
  fi

  export_app_version "$DIR"
  step 2 $total "Stopping and removing containers and image"
  compose down --rmi all || die "docker compose down failed; see the output above"
  ok "containers and image removed"

  step 3 $total "Data directory"
  if [ "$PURGE_DATA" = 1 ] && [ "$has_data" = 1 ]; then
    run rm -rf "$DIR/data" || die "could not delete $DIR/data; containers are already removed"
    outcome "deleted $DIR/data"
  elif [ "$has_data" = 1 ]; then
    ok "kept data at $DIR/data"
  else
    note "no data directory found"
  fi

  if [ "$PURGE_DATA" = 1 ] && [ "$has_data" = 1 ]; then
    data_fate="deleted"
  elif [ "$has_data" = 1 ]; then
    data_fate="kept at $DIR/data"
  else
    data_fate="none found"
  fi
  printf '\nSummary\n'
  note "checkout kept at  : $DIR"
  note "data              : $data_fate"
}

cmd_status() {
  local tag containers health
  if [ "$(dir_state "$DIR")" != checkout ]; then
    printf 'not installed at %s\n' "$DIR"
    exit 1
  fi
  tag="$(git -C "$DIR" describe --tags --exact-match 2>/dev/null || echo "untagged commit $(git -C "$DIR" rev-parse --short HEAD)")"
  export_app_version "$DIR"
  if containers="$(docker compose --project-directory "$DIR" -f "$DIR/docker-compose.yml" ps --format '{{.Service}}: {{.State}}' 2>/dev/null)"; then
    containers="${containers:-none}"
  else
    containers="unavailable (is Docker running?)"
  fi
  if curl -fsS --max-time 3 "$HEALTH_URL" >/dev/null 2>&1; then
    health="passing ($HEALTH_URL)"
  else
    health="not responding ($HEALTH_URL)"
  fi
  printf 'install directory : %s\n' "$DIR"
  printf 'release tag       : %s\n' "$tag"
  printf 'containers        : %s\n' "$containers"
  printf 'health            : %s\n' "$health"
}

# ---- main ------------------------------------------------------------------

while [ $# -gt 0 ]; do
  case "$1" in
    install|update|uninstall|status)
      [ -z "$CMD" ] || die "only one command may be given (got $CMD and $1)"
      CMD="$1" ;;
    --dir)
      [ $# -ge 2 ] || die "--dir needs a value"
      DIR="$2"; DIR_GIVEN=1; shift ;;
    --tag)
      [ $# -ge 2 ] || die "--tag needs a value"
      TAG="$2"; shift ;;
    --yes|-y) ASSUME_YES=1 ;;
    --purge-data) PURGE_DATA=1 ;;
    --dry-run) DRY_RUN=1 ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; die "unknown argument: $1" ;;
  esac
  shift
done

[ -n "$CMD" ] || { usage >&2; exit 2; }
[ "$PURGE_DATA" = 0 ] || [ "$CMD" = uninstall ] || die "--purge-data applies only to uninstall"
case "$CMD" in
  update|install) [ -z "$TAG" ] || validate_tag ;;
  *) [ -z "$TAG" ] || die "--tag applies only to install and update" ;;
esac

if [ "$DRY_RUN" = 1 ]; then
  printf 'dry run: commands are printed with "+"; nothing is changed\n'
fi

case "$CMD" in
  install)   cmd_install ;;
  update)    cmd_update ;;
  uninstall) cmd_uninstall ;;
  status)    cmd_status ;;
esac
