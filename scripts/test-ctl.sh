#!/usr/bin/env bash
# Tests for scripts/kitsusync-ctl.sh. Runs without a Docker daemon: docker, git
# and curl are PATH shims that log their arguments to a file.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ctl="$root/scripts/kitsusync-ctl.sh"
bash_bin="$(command -v bash)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

bin="$tmp/bin"
fixture="$tmp/fixture"
nodocker="$tmp/nodocker"
log="$tmp/stub.log"
out="$tmp/out"
mkdir -p "$bin" "$fixture" "$nodocker"
: > "$log"

printf 'KITSU_HOSTNAME=\n' > "$fixture/.env.example"
printf '[kitsu]\n' > "$fixture/conf.toml.example"
printf 'services: {}\n' > "$fixture/docker-compose.yml"

cat > "$bin/docker" <<'EOF'
#!/usr/bin/env bash
printf 'docker %s APP_VERSION=%s\n' "$*" "${KITSUSYNC_APP_VERSION:-unset}" >> "$STUB_LOG"
if [ "${1:-}" = compose ] && [ "${2:-}" = version ]; then
  echo "Docker Compose version v2.27.0"
fi
exit 0
EOF

cat > "$bin/git" <<'EOF'
#!/usr/bin/env bash
printf 'git %s\n' "$*" >> "$STUB_LOG"
dir=""
if [ "${1:-}" = -C ]; then dir="$2"; shift 2; fi
if [ "${1:-}" = -c ]; then shift 2; fi
case "${1:-}" in
  ls-remote)
    [ -z "${STUB_LSREMOTE_FAIL:-}" ] || exit 128
    printf 'aaa\trefs/tags/v1.0.0\nbbb\trefs/tags/v1.1.0\nccc\trefs/tags/v1.2.0\nddd\trefs/tags/v1.3.0-rc1\n'
    ;;
  clone)
    # git clone --branch TAG URL DEST
    tag="$3"; dest="$5"
    mkdir -p "$dest/.git"
    cp -a "$STUB_FIXTURE/." "$dest/"
    printf '%s\n' "${tag#v}" > "$dest/VERSION"
    printf '%s\n' "$tag" > "$dest/.stub-tag"
    ;;
  describe) cat "$dir/.stub-tag" 2>/dev/null || exit 128 ;;
  rev-parse) echo abc1234 ;;
  fetch) exit 0 ;;
  diff) [ -z "${STUB_GIT_DIRTY:-}" ] || exit 1 ;;
  checkout)
    printf '%s\n' "$2" > "$dir/.stub-tag"
    printf '%s\n' "${2#v}" > "$dir/VERSION"
    ;;
esac
exit 0
EOF

cat > "$bin/curl" <<'EOF'
#!/usr/bin/env bash
printf 'curl %s\n' "$*" >> "$STUB_LOG"
[ -z "${STUB_CURL_FAIL:-}" ] || exit 7
exit 0
EOF

# tar is logged, then delegated to the real tar, so the backup-before-checkout order can be checked.
real_tar="$(command -v tar)"
cat > "$bin/tar" <<EOF
#!/usr/bin/env bash
printf 'tar %s\n' "\$*" >> "\$STUB_LOG"
exec "$real_tar" "\$@"
EOF

cat > "$bin/sudo" <<'EOF'
#!/usr/bin/env bash
printf 'sudo %s\n' "$*" >> "$STUB_LOG"
[ -z "${STUB_SUDO_FAIL:-}" ] || exit 1
exit 0
EOF

chmod +x "$bin/docker" "$bin/git" "$bin/curl" "$bin/tar" "$bin/sudo"
# A PATH with git and curl but no docker, for the missing-prerequisite check.
ln -s "$(command -v git)" "$nodocker/git"
ln -s "$(command -v curl)" "$nodocker/curl"

pass=0
failed=0

check() { # check DESCRIPTION COMMAND...
  local desc="$1"; shift
  if "$@"; then
    pass=$((pass + 1)); printf 'ok   %s\n' "$desc"
  else
    failed=$((failed + 1)); printf 'FAIL %s\n' "$desc" >&2
    printf -- '--- output ---\n' >&2; cat "$out" >&2 || true
    printf -- '--- stub log ---\n' >&2; cat "$log" >&2 || true
  fi
}

logged() { grep -Fq -- "$1" "$log"; }
line_of() { grep -n -F -- "$1" "$log" | head -1 | cut -d: -f1 || true; }
not_logged() { ! grep -Fq -- "$1" "$log"; }
outputs() { grep -Fq -- "$1" "$out"; }
exists() { [ -e "$1" ]; }
not_exists() { [ ! -e "$1" ]; }
same_content() { [ "$(cat "$1")" = "$2" ]; }

# ctl_run INPUT ARGS...: runs the control script with stubs on PATH.
# INPUT is fed to stdin (empty = end of file). Sets rc.
ctl_run() {
  local input="$1"; shift
  : > "$log"
  rc=0
  printf '%b' "$input" | env PATH="$bin:$PATH" STUB_LOG="$log" STUB_FIXTURE="$fixture" \
    KITSUSYNC_CTL_HEALTH_TIMEOUT=1 "$bash_bin" "$ctl" "$@" > "$out" 2>&1 || rc=$?
}

install_dir="$tmp/install"
stub_install() { # stub_install DIR TAG: a completed install at DIR
  ctl_run '' install --dir "$1" --tag "$2" --yes
}

# ---- static checks ---------------------------------------------------------

check "control script passes bash -n" "$bash_bin" -n "$ctl"
check "test script passes bash -n" "$bash_bin" -n "$0"

# ---- dry run changes nothing -----------------------------------------------

ctl_run '' --dry-run install --dir "$tmp/dry-install" --tag v1.2.0
check "dry-run install exits 0" test "$rc" -eq 0
check "dry-run install prints the compose up command" outputs "up -d --build"
check "dry-run install prints the clone command" outputs "git clone --branch v1.2.0"
check "dry-run install prints sudo chown for data dir" outputs "sudo chown 10001:10001"
check "dry-run install does not create the directory" not_exists "$tmp/dry-install"
check "dry-run install issues no clone, compose up, checkout or sudo" bash -c \
  "! grep -Eq 'clone|compose .*up|checkout|sudo' '$log'"

# A real install to build on for the following cases.
stub_install "$install_dir" v1.2.0
check "stubbed install exits 0" test "$rc" -eq 0
check "install passes KITSUSYNC_APP_VERSION from VERSION to compose" logged "APP_VERSION=1.2.0"
check "install issues docker compose up -d --build" logged "up -d --build"
check "install health-checks 127.0.0.1:8090" logged "curl -fsS --max-time 5 http://127.0.0.1:8090/health"
check "install creates .env.local" exists "$install_dir/.env.local"
check "install creates conf.toml" exists "$install_dir/conf.toml"
check "install with --yes runs sudo chown on data dir" logged "sudo chown 10001:10001 $install_dir/data"
check "install prints the login next step" outputs "http://127.0.0.1:8090/bot/login"
check "install with --yes keeps KITSU_HOSTNAME next-step guidance" outputs "set KITSU_HOSTNAME in"

# ---- data dir ownership handling ---------------------------------------------

: > "$log"
rc=0
printf '' | env PATH="$bin:$PATH" STUB_LOG="$log" STUB_FIXTURE="$fixture" STUB_SUDO_FAIL=1 \
  KITSUSYNC_CTL_HEALTH_TIMEOUT=1 "$bash_bin" "$ctl" install --dir "$tmp/sudo-fail" --tag v1.2.0 --yes > "$out" 2>&1 || rc=$?
check "install continues when sudo chown fails" test "$rc" -eq 0
check "failed sudo chown warns and prints manual command" outputs "sudo chown 10001:10001 $tmp/sudo-fail/data"

nosudo="$tmp/nosudo"
mkdir -p "$nosudo"
ln -s "$bin/docker" "$nosudo/docker"
ln -s "$bin/git" "$nosudo/git"
ln -s "$bin/curl" "$nosudo/curl"
: > "$log"
rc=0
printf '' | env PATH="$nosudo:/bin:/usr/bin" STUB_LOG="$log" STUB_FIXTURE="$fixture" \
  KITSUSYNC_CTL_HEALTH_TIMEOUT=1 "$bash_bin" "$ctl" install --dir "$tmp/no-sudo" --tag v1.2.0 --yes > "$out" 2>&1 || rc=$?
# Only test the no-sudo path if sudo is not in /bin or /usr/bin on this host.
if ! PATH="$nosudo:/bin:/usr/bin" command -v sudo >/dev/null 2>&1; then
  check "install continues when sudo is unavailable" test "$rc" -eq 0
  check "unavailable sudo warns and prints manual command" outputs "sudo chown 10001:10001 $tmp/no-sudo/data"
fi

ctl_run '\nn\n' install --dir "$tmp/chown-decline" --tag v1.2.0
check "declining chown skips sudo" not_logged "sudo chown"
check "declining chown warns and prints manual command" outputs "sudo chown 10001:10001 $tmp/chown-decline/data"

ctl_run '\ny\n' install --dir "$tmp/chown-accept" --tag v1.2.0
check "accepting chown runs sudo chown" logged "sudo chown 10001:10001 $tmp/chown-accept/data"

# ---- KITSU_HOSTNAME interactive prompt ---------------------------------------

kitsu_dir="$tmp/kitsu-prompt"
ctl_run 'https://kitsu.example.com\ny\n' install --dir "$kitsu_dir" --tag v1.2.0
check "interactive install normalizes trailing slash in KITSU_HOSTNAME" \
  grep -Fxq "KITSU_HOSTNAME=https://kitsu.example.com/" "$kitsu_dir/.env.local"
check "interactive install sets KITSU_HOSTNAME before compose up" bash -c \
  "! grep -Fq 'set KITSU_HOSTNAME in' '$out'"

kitsu_invalid="$tmp/kitsu-invalid"
ctl_run 'kitsu.local\nhttp://kitsu.local/\ny\n' install --dir "$kitsu_invalid" --tag v1.2.0
check "invalid Kitsu URL warns and re-prompts" outputs "must start with http:// or https://"
check "valid follow-up URL is written to .env.local" \
  grep -Fxq "KITSU_HOSTNAME=http://kitsu.local/" "$kitsu_invalid/.env.local"

kitsu_placeholder="$tmp/kitsu-placeholder"
stub_install "$kitsu_placeholder" v1.2.0
printf 'KITSU_HOSTNAME=http://YOUR_KITSU_HOST/\n' > "$kitsu_placeholder/.env.local"
ctl_run 'http://kitsu.internal\ny\n' install --dir "$kitsu_placeholder" --tag v1.2.0
check "re-running install prompts when KITSU_HOSTNAME is still placeholder" \
  grep -Fxq "KITSU_HOSTNAME=http://kitsu.internal/" "$kitsu_placeholder/.env.local"

# ---- an existing conf.toml is never overwritten ----------------------------

printf 'EDITED-BY-OPERATOR\n' > "$install_dir/conf.toml"
printf 'KITSU_HOSTNAME=http://kitsu.example/\n' > "$install_dir/.env.local"
ctl_run '' install --dir "$install_dir" --yes
check "re-running install reuses the checkout" outputs "reusing the checkout"
check "re-running install keeps an edited conf.toml" same_content "$install_dir/conf.toml" "EDITED-BY-OPERATOR"
check "re-running install keeps an edited .env.local" same_content "$install_dir/.env.local" "KITSU_HOSTNAME=http://kitsu.example/"

# ---- install refuses a non-checkout directory ------------------------------

mkdir -p "$tmp/notes" && printf 'mine\n' > "$tmp/notes/readme.txt"
ctl_run '' install --dir "$tmp/notes" --tag v1.2.0 --yes
check "install refuses a non-empty directory that is not a checkout" test "$rc" -ne 0
check "refusal names the directory" outputs "not a KitsuSync checkout"

# ---- prerequisites ---------------------------------------------------------

: > "$log"
rc=0
printf '' | env PATH="$nodocker" STUB_LOG="$log" "$bash_bin" "$ctl" install --dir "$tmp/noprereq" --yes > "$out" 2>&1 || rc=$?
check "missing docker fails" test "$rc" -ne 0
check "missing docker is named in the message" outputs "docker"
check "missing docker clones nothing" not_logged "clone"

# ---- install falls back to master when tags cannot be listed ----------------

: > "$log"
rc=0
printf '' | env PATH="$bin:$PATH" STUB_LOG="$log" STUB_FIXTURE="$fixture" STUB_LSREMOTE_FAIL=1 \
  KITSUSYNC_CTL_HEALTH_TIMEOUT=1 "$bash_bin" "$ctl" install --dir "$tmp/fallback" --yes > "$out" 2>&1 || rc=$?
check "tag listing failure falls back to master" outputs "using master"
check "fallback clones master" logged "clone --branch master"

# Latest-release selection: newest vX.Y.Z, prereleases excluded.
ctl_run '' install --dir "$tmp/latest" --yes
check "latest release is v1.2.0 (v1.3.0-rc1 is excluded)" logged "clone --branch v1.2.0"

# ---- health failure ----------------------------------------------------------

ctl_run '' install --dir "$tmp/unhealthy" --tag v1.2.0 --yes
rc=0
printf '' | env PATH="$bin:$PATH" STUB_LOG="$log" STUB_FIXTURE="$fixture" STUB_CURL_FAIL=1 \
  KITSUSYNC_CTL_HEALTH_TIMEOUT=1 "$bash_bin" "$ctl" install --dir "$tmp/unhealthy" --tag v1.2.0 --yes > "$out" 2>&1 || rc=$?
check "failed health check exits non-zero" test "$rc" -ne 0
check "failed health check points at compose logs" outputs "logs app"

# ---- status ----------------------------------------------------------------

ctl_run '' status --dir "$tmp/not-installed"
check "status exits non-zero when not installed" test "$rc" -ne 0
ctl_run '' status --dir "$install_dir"
check "status exits 0 when installed" test "$rc" -eq 0
check "status prints the installed tag" outputs "release tag       : v1.2.0"

# ---- update ----------------------------------------------------------------

update_dir="$tmp/update"
stub_install "$update_dir" v1.1.0
ctl_run '' update --dir "$update_dir" --tag v1.2.0 --yes
check "update exits 0" test "$rc" -eq 0
check "update backs up data to a timestamped tarball" bash -c "ls '$update_dir'/data-backup-*.tar.gz >/dev/null 2>&1"
check "update switches to the requested tag" logged "checkout v1.2.0"
check "update rebuilds with the new VERSION" logged "APP_VERSION=1.2.0"
check "update records the previous tag in its summary" outputs "v1.1.0 -> v1.2.0"

# The data backup must run before the checkout changes anything.
tar_line="$(line_of 'tar -C')"
checkout_line="$(line_of 'checkout v1.2.0')"
check "update takes the data backup before switching the checkout" bash -c \
  "[ -n '$tar_line' ] && [ -n '$checkout_line' ] && [ '$tar_line' -lt '$checkout_line' ]"

update_fail_dir="$tmp/update-fail"
stub_install "$update_fail_dir" v1.1.0
rc=0
printf '' | env PATH="$bin:$PATH" STUB_LOG="$log" STUB_FIXTURE="$fixture" STUB_CURL_FAIL=1 \
  KITSUSYNC_CTL_HEALTH_TIMEOUT=1 "$bash_bin" "$ctl" update --dir "$update_fail_dir" --tag v1.2.0 --yes > "$out" 2>&1 || rc=$?
check "failed update health check exits non-zero" test "$rc" -ne 0
check "failed update names the previous tag" outputs "previous tag : v1.1.0"
check "failed update names the data backup" outputs "data backup  : $update_fail_dir/data-backup-"

update_dirty="$tmp/update-dirty"
stub_install "$update_dirty" v1.1.0
: > "$log"
rc=0
printf '' | env PATH="$bin:$PATH" STUB_LOG="$log" STUB_FIXTURE="$fixture" STUB_GIT_DIRTY=1 \
  "$bash_bin" "$ctl" update --dir "$update_dirty" --tag v1.2.0 --yes > "$out" 2>&1 || rc=$?
check "update refuses a checkout with local changes" test "$rc" -ne 0
check "dirty-checkout refusal happens before any checkout" not_logged "checkout v1.2.0"

ctl_run '' update --dir "$tmp/no-install" --tag v1.2.0 --yes
check "update requires an existing install" test "$rc" -ne 0

# ---- uninstall -------------------------------------------------------------

uninstall_dir="$tmp/uninstall"
stub_install "$uninstall_dir" v1.2.0
mkdir -p "$uninstall_dir/data" && printf 'db\n' > "$uninstall_dir/data/sqlite.db" && printf 'key\n' > "$uninstall_dir/data/runtime-secret.key"

ctl_run 'n\n' uninstall --dir "$uninstall_dir"
check "uninstall declined at the first question changes nothing" not_logged "down"
check "declined uninstall keeps the data" exists "$uninstall_dir/data/sqlite.db"

ctl_run 'y\n' uninstall --dir "$uninstall_dir"
check "uninstall stops and removes containers and image" logged "down --rmi all"
check "uninstall keeps the data by default" exists "$uninstall_dir/data/sqlite.db"
check "uninstall keeps the checkout" exists "$uninstall_dir/docker-compose.yml"
check "uninstall without --purge-data never deletes the data" exists "$uninstall_dir/data/runtime-secret.key"

# --purge-data needs the typed data path even with --yes.
ctl_run '' uninstall --dir "$uninstall_dir" --yes --purge-data
check "purge with --yes still asks for the data path" test "$rc" -ne 0
check "purge refused at the typed prompt keeps the data" exists "$uninstall_dir/data/sqlite.db"

ctl_run 'y\nyes\n' uninstall --dir "$uninstall_dir" --purge-data
check "purge with a wrong typed answer keeps the data" exists "$uninstall_dir/data/sqlite.db"
check "purge with a wrong typed answer removes nothing" not_logged "down --rmi all"

ctl_run "y\n$uninstall_dir/data\n" uninstall --dir "$uninstall_dir" --purge-data
check "purge with the exact typed data path deletes the data" test ! -e "$uninstall_dir/data"
check "purge keeps the checkout" exists "$uninstall_dir/docker-compose.yml"

# Dry run never deletes, even with purge.
dry_dir="$tmp/dry-uninstall"
stub_install "$dry_dir" v1.2.0
mkdir -p "$dry_dir/data" && printf 'db\n' > "$dry_dir/data/sqlite.db"
ctl_run "y\n$dry_dir/data\n" --dry-run uninstall --dir "$dry_dir" --purge-data
check "dry-run purge deletes nothing" exists "$dry_dir/data/sqlite.db"
check "dry-run uninstall issues no compose down" not_logged "down --rmi all"

# ---- output hygiene ----------------------------------------------------------

ctl_run '' status --dir "$install_dir"
check "piped output has no colour escapes" bash -c "! grep -q \$'\\033' '$out'"

printf '\n%d passed, %d failed\n' "$pass" "$failed"
[ "$failed" -eq 0 ]
