#!/usr/bin/env bash
# One-shot Riskwatch install/update for Ubuntu servers (22.04+).
#
# Public repo:
#   curl -fsSL https://raw.githubusercontent.com/Soup9x/Riskwatch/main/deploy/install.sh | sudo bash
#
# Private repo (token is typed hidden, never saved to disk or shell history):
#   read -rsp "GitHub token: " RISKWATCH_GITHUB_TOKEN && echo && export RISKWATCH_GITHUB_TOKEN
#   curl -fsSL -H "Authorization: Bearer $RISKWATCH_GITHUB_TOKEN" -H "Accept: application/vnd.github.raw" \
#     https://api.github.com/repos/Soup9x/Riskwatch/contents/deploy/install.sh \
#     | sudo --preserve-env=RISKWATCH_GITHUB_TOKEN bash
#   unset RISKWATCH_GITHUB_TOKEN
#
# Update later with:  sudo /opt/riskwatch/deploy/install.sh
# (it asks for the token again if the repo is private).
#
# Re-running it updates to the latest code and restarts. Your data and
# secret key are kept. Options (environment variables):
#   RISKWATCH_DIR           install directory           (default /opt/riskwatch)
#   RISKWATCH_REF           git branch or tag to deploy (default main)
#   RISKWATCH_PORT          host port                   (default 9191)
#   RISKWATCH_REPO          git URL                     (default the official repo)
#   RISKWATCH_GITHUB_TOKEN  read-only GitHub token for a private repo. Used
#                           only for git fetches in this run, passed through
#                           the environment, never written to disk.
set -euo pipefail

DIR="${RISKWATCH_DIR:-/opt/riskwatch}"
REF="${RISKWATCH_REF:-main}"
PORT="${RISKWATCH_PORT:-9191}"
REPO="${RISKWATCH_REPO:-https://github.com/Soup9x/Riskwatch.git}"

log()  { printf '\033[1;32m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

[[ $EUID -eq 0 ]] || die "run as root (sudo $0)"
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

# 2. Code: clone or update. A private repo needs a GitHub token.
export GIT_TERMINAL_PROMPT=0
TOKEN="${RISKWATCH_GITHUB_TOKEN:-}"
unset RISKWATCH_GITHUB_TOKEN

if [[ -z "$TOKEN" ]] && ! git ls-remote --quiet "$REPO" "$REF" >/dev/null 2>&1; then
  if { : </dev/tty; } 2>/dev/null; then
    echo "The repository is private (or unreachable). A read-only GitHub token is needed."
    echo "Create one at https://github.com/settings/personal-access-tokens/new"
    echo "(only this repository, permission Contents: Read-only)."
    read -rsp "GitHub token (input hidden): " TOKEN </dev/tty
    echo
  fi
  [[ -n "$TOKEN" ]] || die "cannot reach $REPO; set RISKWATCH_GITHUB_TOKEN for a private repo"
fi

# git_auth runs git with the token sent as an HTTP header via environment
# config (GIT_CONFIG_*). It never appears in argv, .git/config or the remote URL.
git_auth() {
  if [[ -n "$TOKEN" ]]; then
    local basic
    basic="$(printf 'x-access-token:%s' "$TOKEN" | base64 -w0)"
    GIT_CONFIG_COUNT=1 \
    GIT_CONFIG_KEY_0="http.${REPO}.extraHeader" \
    GIT_CONFIG_VALUE_0="Authorization: Basic $basic" \
      git "$@"
  else
    git "$@"
  fi
}

if [[ -d "$DIR/.git" ]]; then
  log "Updating $DIR to $REF"
  git_auth -C "$DIR" fetch --quiet --tags origin "$REF" || die "git fetch failed (check the token and its repository access)"
  git -C "$DIR" checkout --quiet --force FETCH_HEAD
else
  log "Cloning $REPO ($REF) into $DIR"
  git_auth clone --quiet --branch "$REF" "$REPO" "$DIR" || die "git clone failed (check the token and its repository access)"
fi
TOKEN=""
cd "$DIR"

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
PORT="$(grep -E '^RISKWATCH_HOST_PORT=' .env | cut -d= -f2 || true)"
PORT="${PORT:-9191}"

# 4. Build and (re)start.
log "Building image (first build takes a few minutes)"
VERSION="$(git describe --tags --always 2>/dev/null || echo dev)"
COMMIT="$(git rev-parse HEAD)"
export VERSION COMMIT
docker compose build --pull
log "Starting Riskwatch"
docker compose up -d --remove-orphans

# 5. Wait for health.
log "Waiting for Riskwatch to become healthy"
for _ in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1; then
    ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
    log "Riskwatch is up: http://${ip:-localhost}:${PORT}"
    echo "    Logs:    cd $DIR && docker compose logs -f"
    echo "    Update:  sudo $DIR/deploy/install.sh"
    echo "    Data:    Docker volume riskwatch_riskwatch-data; settings in $DIR/.env"
    exit 0
  fi
  sleep 2
done
docker compose logs --tail 50 >&2 || true
die "Riskwatch did not become healthy within 2 minutes (logs above)"
