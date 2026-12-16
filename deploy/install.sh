#!/usr/bin/env bash
# One-shot Riskwatch install/update for Ubuntu servers (22.04+).
#
#   curl -fsSL https://raw.githubusercontent.com/Soup9x/Riskwatch/main/deploy/install.sh | sudo bash
#   # or, from a clone:  sudo ./deploy/install.sh
#
# Re-running it updates to the latest code and restarts. Admins can also start
# it from the web UI (System -> Updates) through the host updater it installs.
# Before restarting it backs up the database; if the new version does not
# become healthy it restores that backup and the previous image (exit 3).
# Your data and secret key are kept. Options (environment variables; the
# ones marked * are remembered in .env for later runs and web UI updates):
#   RISKWATCH_DIR   install directory           (default /opt/riskwatch)
#   RISKWATCH_REF   git branch or tag to deploy (default main) *
#   RISKWATCH_PORT  host port                   (default 9191) *
#   RISKWATCH_REPO  git URL                     (default the official repo)
#   RISKWATCH_FFMPEG=1  build the image with FFmpeg for transcoding presets
#                   (=0 switches back) *
#   RISKWATCH_UPDATER=0 don't install the host updater, so updates can't be
#                   started from the web UI (=1 turns it back on; default 1) *
set -euo pipefail

DIR="${RISKWATCH_DIR:-/opt/riskwatch}"
PORT="${RISKWATCH_PORT:-9191}"
REPO="${RISKWATCH_REPO:-https://github.com/Soup9x/Riskwatch.git}"
UPD=/var/lib/riskwatch-updater

# Colours only on a terminal; the web UI log gets plain text.
if [[ -t 1 && -z "${NO_COLOR:-}" ]]; then
  C_OK=$'\033[1;32m' C_WARN=$'\033[1;33m' C_ERR=$'\033[1;31m' C_OFF=$'\033[0m'
else
  C_OK="" C_WARN="" C_ERR="" C_OFF=""
  export BUILDKIT_PROGRESS=plain
fi
# log also records the current step for the web UI's progress view.
log() {
  printf '%s==>%s %s\n' "$C_OK" "$C_OFF" "$*"
  if [[ -n "${RISKWATCH_PHASE_FILE:-}" ]]; then printf '%s\n' "$*" >"$RISKWATCH_PHASE_FILE" || true; fi
}
warn() { printf '%swarning:%s %s\n' "$C_WARN" "$C_OFF" "$*" >&2; }
die()  { printf '%serror:%s %s\n' "$C_ERR" "$C_OFF" "$*" >&2; exit 1; }

# envval KEY: a value from the install's .env, if there is one.
envval() { if [[ -f "$DIR/.env" ]]; then sed -n "s/^$1=//p" "$DIR/.env" | tail -n 1; fi; }
# set_env KEY VALUE: replace KEY in .env (run inside $DIR).
set_env() { sed -i "/^$1=/d" .env && printf '%s=%s\n' "$1" "$2" >>.env; }

[[ $EUID -eq 0 ]] || die "run as root (sudo $0)"
REF="${RISKWATCH_REF:-$(envval RISKWATCH_REF)}"
REF="${REF:-main}"
[[ "$REF" =~ ^[A-Za-z0-9._/-]+$ ]] || die "RISKWATCH_REF has unexpected characters"
if ! [[ "$PORT" =~ ^[0-9]+$ ]] || (( PORT < 1 || PORT > 65535 )); then
  die "RISKWATCH_PORT must be 1-65535"
fi
if [[ -r /etc/os-release ]]; then
  # shellcheck source=/dev/null
  . /etc/os-release
  [[ "${ID:-}" == "ubuntu" || "${ID_LIKE:-}" == *debian* ]] || warn "untested distro: ${PRETTY_NAME:-unknown}"
fi

# 1. Packages: git, openssl, Docker Engine + compose plugin.
need=()
command -v git >/dev/null     || need+=(git)
command -v openssl >/dev/null || need+=(openssl)
command -v curl >/dev/null    || need+=(curl)
if ! command -v docker >/dev/null; then
  need+=(docker.io)
fi
if ! docker compose version >/dev/null 2>&1; then
  need+=(docker-compose-v2)
fi
if ((${#need[@]})); then
  log "Installing: ${need[*]}"
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -qq
  apt-get install -y -qq "${need[@]}" >/dev/null
fi
systemctl enable --now docker >/dev/null 2>&1 || true
docker info >/dev/null 2>&1 || die "Docker is installed but not running"

# 2. Code: clone or update, then continue with the install script of the
# version just checked out, so the steps always match the code.
if [[ -z "${RISKWATCH_REEXEC:-}" ]]; then
  # One install or update at a time (the web UI's updater runs this too).
  # The lock is inherited by the re-executed script.
  lockdir=/run/lock
  [[ -d "$lockdir" ]] || lockdir=/run
  exec 8>"$lockdir/riskwatch-install.lock"
  flock -n 8 || die "another Riskwatch install or update is running"
  PREV_COMMIT=""
  if [[ -d "$DIR/.git" ]]; then
    PREV_COMMIT="$(git -C "$DIR" rev-parse HEAD)"
    log "Fetching $REF"
    git -C "$DIR" fetch --quiet --tags origin "$REF"
    git -C "$DIR" checkout --quiet --force FETCH_HEAD
  else
    log "Cloning $REPO ($REF) into $DIR"
    git clone --quiet --branch "$REF" "$REPO" "$DIR"
  fi
  if [[ -f "$DIR/deploy/install.sh" ]]; then
    export RISKWATCH_REEXEC=1 RISKWATCH_PREV_COMMIT="$PREV_COMMIT" RISKWATCH_REF="$REF" RISKWATCH_DIR="$DIR"
    exec bash "$DIR/deploy/install.sh"
  fi
fi
PREV_COMMIT="${RISKWATCH_PREV_COMMIT:-}"
cd "$DIR"
NEW_COMMIT="$(git rev-parse HEAD)"
if [[ -n "$PREV_COMMIT" && "$PREV_COMMIT" != "$NEW_COMMIT" ]]; then
  log "Updating ${PREV_COMMIT:0:7} -> ${NEW_COMMIT:0:7} ($REF)"
  git --no-pager log --first-parent --format='    %h %s' -n 30 "$PREV_COMMIT..$NEW_COMMIT" 2>/dev/null || true
elif [[ -n "$PREV_COMMIT" ]]; then
  log "Already at ${NEW_COMMIT:0:7} ($REF); rebuilding"
fi

# 3. Settings: create .env once; never overwrite the secret key.
if [[ ! -f .env ]]; then
  log "Creating $DIR/.env with a new secret key"
  umask 077
  cat > .env <<ENV
# Riskwatch settings. Keep this file private and backed up:
# losing RISKWATCH_SECRET_KEY means re-entering provider passwords.
RISKWATCH_SECRET_KEY=$(openssl rand -base64 32)
RISKWATCH_HOST_PORT=$PORT
TZ=$(cat /etc/timezone 2>/dev/null || echo UTC)
ENV
elif ! grep -q '^RISKWATCH_SECRET_KEY=.\+' .env; then
  die ".env exists but has no RISKWATCH_SECRET_KEY; add one (openssl rand -base64 32)"
elif [[ -n "${RISKWATCH_PORT:-}" ]]; then
  sed -i "/^RISKWATCH_HOST_PORT=/d" .env && echo "RISKWATCH_HOST_PORT=$PORT" >> .env
fi
case "${RISKWATCH_FFMPEG:-}" in
  1|yes|true)
    log "Using the FFmpeg image (transcoding presets)"
    sed -i "/^RISKWATCH_TARGET=/d; /^RISKWATCH_IMAGE_TAG=/d" .env
    printf 'RISKWATCH_TARGET=ffmpeg\nRISKWATCH_IMAGE_TAG=local-ffmpeg\n' >> .env ;;
  0|no|false)
    log "Using the standard image (no FFmpeg)"
    sed -i "/^RISKWATCH_TARGET=/d; /^RISKWATCH_IMAGE_TAG=/d" .env ;;
  "") ;;
  *) die "RISKWATCH_FFMPEG must be 1 or 0" ;;
esac
set_env RISKWATCH_REF "$REF"
PORT="$(envval RISKWATCH_HOST_PORT)"
PORT="${PORT:-9191}"
TAG="$(envval RISKWATCH_IMAGE_TAG)"
IMAGE="riskwatch:${TAG:-local}"
FFMPEG=0
if [[ "$(envval RISKWATCH_TARGET)" == ffmpeg ]]; then FFMPEG=1; fi

# 3b. Host updater, so admins can update from the web UI (System -> Updates).
# The container gets a folder it can drop requests into (inbox, owned by the
# container's user) and a read-only view of the results (state). It never
# gets the Docker socket.
UPDATER="${RISKWATCH_UPDATER:-$(envval RISKWATCH_UPDATER)}"
case "${UPDATER:-1}" in
  1|yes|true) UPDATER=1 ;;
  0|no|false) UPDATER=0 ;;
  *) die "RISKWATCH_UPDATER must be 1 or 0" ;;
esac
set_env RISKWATCH_UPDATER "$UPDATER"
set_env RISKWATCH_UPDATER_DIR "$UPD"
install -d -m 0755 -o root -g root "$UPD" "$UPD/state"
install -d -m 0700 -o 65532 -g 65532 "$UPD/inbox"
install -d -m 0700 -o root -g root "$UPD/work"
write_updater_env() {
  local tmp repo
  repo="$(git remote get-url origin 2>/dev/null | sed -E 's#://[^/@]*@#://#')"
  tmp="$(mktemp "$UPD/state/.tmp.XXXXXX")"
  printf 'enabled=%s\nref=%s\nrepo=%s\nffmpeg=%s\ndir=%s\ninstalled_at=%s\n' \
    "$1" "$REF" "$repo" "$FFMPEG" "$DIR" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$tmp"
  chmod 0644 "$tmp"
  mv -f "$tmp" "$UPD/state/updater.env"
}
if [[ "$UPDATER" == 1 ]] && command -v systemctl >/dev/null && [[ -d /run/systemd/system ]]; then
  log "Installing the host updater (updates from the web UI)"
  install -d -m 0755 /usr/local/lib/riskwatch /etc/riskwatch
  # Replace through a new file: the updater may be running this very script.
  tmp="$(mktemp /usr/local/lib/riskwatch/.updater.XXXXXX)"
  cp deploy/updater.sh "$tmp" && chmod 0755 "$tmp" && mv -f "$tmp" /usr/local/lib/riskwatch/updater.sh
  printf 'RISKWATCH_DIR=%q\n' "$DIR" >/etc/riskwatch/updater.conf
  install -m 0644 deploy/systemd/riskwatch-updater.path deploy/systemd/riskwatch-updater.service \
    deploy/systemd/riskwatch-updater-check.service deploy/systemd/riskwatch-updater-check.timer /etc/systemd/system/
  systemctl daemon-reload
  systemctl enable --now riskwatch-updater.path riskwatch-updater-check.timer >/dev/null 2>&1 \
    || warn "could not start the updater units; see: systemctl status riskwatch-updater.path"
  write_updater_env 1
elif [[ "$UPDATER" == 1 ]]; then
  warn "systemd not found: updates from the web UI are unavailable (re-run this script to update)"
  rm -f "$UPD/state/updater.env"
else
  log "Host updater turned off (RISKWATCH_UPDATER=0)"
  systemctl disable --now riskwatch-updater.path riskwatch-updater-check.timer >/dev/null 2>&1 || true
  write_updater_env 0
fi

# record_history STATE MESSAGE: a manual (shell) run goes into the updater's
# history.log for the History tab; web UI runs are recorded by the updater.
record_history() {
  local hist="$UPD/state/history.log" tmp line f
  [[ -z "${RISKWATCH_PHASE_FILE:-}" && -d "$UPD/state" ]] || return 0
  line="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  for f in "$1" shell "${SUDO_USER:-root}" "$PREV_COMMIT" "$(git rev-parse HEAD 2>/dev/null || true)" "$2"; do
    line+=$'\t'"$(printf '%s' "$f" | tr -d '\000-\037' | cut -c1-300)"
  done
  tmp="$(mktemp "$UPD/state/.tmp.XXXXXX")"
  { tail -n 99 "$hist" 2>/dev/null || true; printf '%s\n' "$line"; } >"$tmp"
  chmod 0644 "$tmp"
  mv -f "$tmp" "$hist"
}

# 4. Build. The running container keeps serving meanwhile; the current image
# is kept as <image>-previous for a rollback.
HAVE_PREVIOUS=0
if docker image inspect "$IMAGE" >/dev/null 2>&1; then
  docker tag "$IMAGE" "$IMAGE-previous"
  HAVE_PREVIOUS=1
fi
log "Building image (first build takes a few minutes)"
VERSION="$(git describe --tags --always 2>/dev/null || echo dev)"
COMMIT="$NEW_COMMIT"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
export VERSION COMMIT BUILD_DATE
docker compose build --pull

# 5. Back up the database (a consistent copy, safe while the old version runs)
# into the data volume's backups/ folder, which keeps the newest 10.
log "Backing up the database"
BACKUP=""
if out="$(docker compose run --rm --no-deps -T riskwatch backup "${PREV_COMMIT:0:7}" 2>&1)"; then
  BACKUP="$(printf '%s\n' "$out" | sed -n 's/^backup: \(\/.*\)$/\1/p' | tail -n 1)"
  if [[ -n "$BACKUP" ]]; then log "Backed up the database to $BACKUP"; else echo "    No database yet."; fi
else
  printf '%s\n' "$out" >&2
  die "database backup failed, so nothing was changed (the old version is still running)"
fi

# 6. Restart and wait for health; roll back if it never gets there.
wait_healthy() {
  for _ in $(seq 1 60); do
    if curl -fsS "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1; then return 0; fi
    sleep 2
  done
  return 1
}
log "Starting Riskwatch"
docker compose up -d --remove-orphans
log "Waiting for Riskwatch to become healthy"
if wait_healthy; then
  docker image prune -f >/dev/null 2>&1 || true
  ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
  log "Riskwatch is up: http://${ip:-localhost}:${PORT} (${NEW_COMMIT:0:7})"
  echo "    Logs:    cd $DIR && docker compose logs -f"
  echo "    Update:  System -> Updates in the web UI, or sudo $DIR/deploy/install.sh"
  echo "    Data:    Docker volume riskwatch_riskwatch-data; settings in $DIR/.env"
  if [[ -n "$PREV_COMMIT" ]]; then record_history succeeded "Updated"; fi
  # A manual run refreshes what the Updates page says is new.
  if [[ -z "${RISKWATCH_PHASE_FILE:-}" && "$UPDATER" == 1 ]]; then
    systemctl start --no-block riskwatch-updater-check.service >/dev/null 2>&1 || true
  fi
  exit 0
fi
docker compose logs --tail 50 >&2 || true
if [[ "$HAVE_PREVIOUS" != 1 || -z "$PREV_COMMIT" || "$PREV_COMMIT" == "$NEW_COMMIT" ]]; then
  die "Riskwatch did not become healthy within 2 minutes (logs above)"
fi
log "Rolling back to ${PREV_COMMIT:0:7}: the new version did not become healthy"
docker compose stop riskwatch >/dev/null 2>&1 || true
if [[ -n "$BACKUP" ]]; then
  log "Restoring the database from $BACKUP"
  docker compose run --rm --no-deps -T riskwatch restore "$BACKUP" \
    || warn "could not restore the backup; it is still at $BACKUP in the data volume"
fi
git checkout --quiet --force "$PREV_COMMIT"
docker tag "$IMAGE-previous" "$IMAGE"
docker compose up -d --no-build --remove-orphans
if wait_healthy; then
  log "Rolled back: Riskwatch is running ${PREV_COMMIT:0:7} again"
  record_history rolled_back "The new version did not become healthy, so the previous version and its database were restored"
  exit 3
fi
docker compose logs --tail 50 >&2 || true
die "the rollback did not become healthy either (logs above); the backup is at $BACKUP"
