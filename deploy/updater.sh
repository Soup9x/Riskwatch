#!/usr/bin/env bash
# Riskwatch host-side updater. install.sh copies it to
# /usr/local/lib/riskwatch/updater.sh and sets up systemd to run it:
#
#   riskwatch-updater.path     runs "updater.sh inbox" when the web UI drops a
#                              request into /var/lib/riskwatch-updater/inbox
#   riskwatch-updater-check.timer
#                              runs "updater.sh check" every 6 hours
#
# The container can write only to inbox/. A request is a bare signal: its
# content is limited to an id and a username, both filtered, and an update
# always runs install.sh for the branch configured on this host. Results go to
# state/, which is owned by root and mounted read-only into the container.
set -euo pipefail
umask 022

BASE=${RISKWATCH_UPDATER_BASE:-/var/lib/riskwatch-updater}
INBOX=$BASE/inbox
STATE=$BASE/state
WORK=$BASE/work
CONF=${RISKWATCH_UPDATER_CONF:-/etc/riskwatch/updater.conf}
RISKWATCH_DIR=/opt/riskwatch
# shellcheck source=/dev/null
[[ -r $CONF ]] && . "$CONF"
DIR=$RISKWATCH_DIR

now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

# envval KEY: a value from the install's .env (never sourced: it holds the
# secret key and is not ours to execute).
envval() { sed -n "s/^$1=//p" "$DIR/.env" 2>/dev/null | tail -n 1; }

# write_kv FILE KEY VALUE...: write key=value lines atomically into state/.
# Values lose control characters (one line each) and are capped in length.
write_kv() {
  local file=$1 tmp
  shift
  tmp=$(mktemp "$STATE/.tmp.XXXXXX")
  while (($# >= 2)); do
    printf '%s=%s\n' "$1" "$(printf '%s' "$2" | tr -d '\000-\037' | cut -c1-400)" >>"$tmp"
    shift 2
  done
  chmod 0644 "$tmp"
  mv -f "$tmp" "$STATE/$file"
}

# take NAME: move inbox/NAME into root's private work/ folder before looking
# at it, so the container cannot swap it for a symlink while it is read.
# Sets REQ to its filtered content. Returns 1 when there is no such request.
REQ=""
take() {
  local src=$INBOX/$1 dst=$WORK/$1
  [[ -e $src || -L $src ]] || return 1
  rm -rf -- "$dst"
  if ! mv -fT -- "$src" "$dst" 2>/dev/null; then
    rm -rf -- "$src"
    return 1
  fi
  REQ=""
  if [[ -f $dst && ! -L $dst ]]; then
    REQ=$(head -c 1024 -- "$dst" | tr -cd 'A-Za-z0-9=._@:\n-')
  fi
  rm -rf -- "$dst"
  return 0
}
field() { printf '%s\n' "$REQ" | sed -n "s/^$1=//p" | head -n 1; }

# strip_creds removes user:password@ from URLs in a line of git output.
strip_creds() { sed -E 's#://[^/@ ]*@#://#g'; }

do_check() {
  local ref cur remote="" behind=0 latest="" tags="" err="" tmp
  ref=$(envval RISKWATCH_REF)
  ref=${ref:-main}
  cd "$DIR"
  cur=$(git rev-parse HEAD)
  if git fetch --quiet --tags origin "$ref" 2>"$WORK/fetch.err"; then
    remote=$(git rev-parse 'FETCH_HEAD^{commit}')
    behind=$(git rev-list --count --first-parent "HEAD..$remote")
    tmp=$(mktemp "$STATE/.tmp.XXXXXX")
    git log --first-parent -n 200 --format='%H%x1f%ct%x1f%an%x1f%s%x1f%b%x1e' "HEAD..$remote" >"$tmp"
    chmod 0644 "$tmp"
    mv -f "$tmp" "$STATE/commits.log"
    latest=$(git describe --tags --abbrev=0 "$remote" 2>/dev/null || true)
    tags=$(git tag --merged "$remote" --no-merged HEAD --sort=-creatordate 2>/dev/null | head -n 20 | tr '\n' ' ')
  else
    err="git fetch failed: $(tail -n 1 "$WORK/fetch.err" | strip_creds)"
  fi
  write_kv check.env checked_at "$(now)" ref "$ref" current "$cur" remote "$remote" \
    behind "$behind" latest_tag "$latest" new_tags "$tags" error "$err"
}

do_update() {
  local id by from to rc state msg backup started
  id=$(field id | grep -E '^[a-z0-9]{1,32}$' || true)
  id=${id:-manual}
  by=$(field requested_by | cut -c1-64)
  started=$(now)
  from=$(git -C "$DIR" rev-parse --verify -q HEAD || true)
  : >"$STATE/update.log"
  chmod 0644 "$STATE/update.log"
  printf 'Starting\n' >"$STATE/phase"
  write_kv status.env id "$id" state running requested_by "$by" started_at "$started" from_commit "$from"
  printf '==> Update requested from the web UI by %s at %s\n' "${by:-unknown}" "$started" >>"$STATE/update.log"

  rc=0
  RISKWATCH_DIR=$DIR RISKWATCH_PHASE_FILE=$STATE/phase NO_COLOR=1 \
    bash "$DIR/deploy/install.sh" >>"$STATE/update.log" 2>&1 </dev/null || rc=$?

  to=$(git -C "$DIR" rev-parse --verify -q HEAD || true)
  backup=$(sed -n 's/^==> Backed up the database to //p' "$STATE/update.log" | tail -n 1)
  case $rc in
    0) state=succeeded msg="Updated" ;;
    3) state=rolled_back msg="The new version did not become healthy, so the previous version and its database were restored" ;;
    *) state=failed msg="install.sh exited with status $rc; see the log" ;;
  esac
  write_kv status.env id "$id" state "$state" requested_by "$by" started_at "$started" finished_at "$(now)" \
    from_commit "$from" to_commit "$to" backup "$backup" message "$msg"
  add_history "$state" web "$by" "$from" "$to" "$msg"
}

# add_history STATE VIA BY FROM TO MESSAGE: one tab-separated line per run in
# state/history.log (the newest 100 are kept) for the History tab.
add_history() {
  local tmp line
  line="$(now)"
  for f in "$@"; do line+=$'\t'"$(printf '%s' "$f" | tr -d '\000-\037' | cut -c1-300)"; done
  tmp=$(mktemp "$STATE/.tmp.XXXXXX")
  { tail -n 99 "$STATE/history.log" 2>/dev/null || true; printf '%s\n' "$line"; } >"$tmp"
  chmod 0644 "$tmp"
  mv -f "$tmp" "$STATE/history.log"
}

mkdir -p "$WORK"
chmod 0700 "$WORK"
exec 9>/run/riskwatch-updater.lock

case "${1:-inbox}" in
  check)
    # A timer run skips quietly while an update or another check runs.
    flock -n 9 || exit 0
    do_check
    ;;
  inbox)
    flock -w 3600 9
    while :; do
      if take update; then
        take check || true # the update refreshes the check anyway
        do_update
        do_check || true
      elif take check; then
        do_check
      else
        break
      fi
    done
    ;;
  *)
    echo "usage: $0 [inbox|check]" >&2
    exit 2
    ;;
esac
