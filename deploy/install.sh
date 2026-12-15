#!/usr/bin/env bash
# One-shot Riskwatch install/update for Ubuntu servers (22.04+).
#
# Recommended (works for a private repo, using your own GitHub login):
#   sudo apt install -y gh git
#   gh auth login                      # choose HTTPS and "authenticate Git"
#   gh repo clone Soup9x/Riskwatch ~/riskwatch
#   cd ~/riskwatch && sudo ./deploy/install.sh
#
# Run from a checkout like this, the script deploys that checkout in place.
# To update later, run the same last line again: it pulls as your user (so
# your gh login is used, not root's) and rebuilds.
#
# Without a checkout it clones into RISKWATCH_DIR instead (public repo, or a
# private one with RISKWATCH_GITHUB_TOKEN set or typed at a hidden prompt).
#
# Your data and secret key are kept across runs. Options (environment):
#   RISKWATCH_DIR           where to clone when not run from a checkout
#                           (default /opt/riskwatch)
#   RISKWATCH_REF           branch or tag to deploy when cloning (default main)
#   RISKWATCH_PORT          host port (default 9191)
#   RISKWATCH_REPO          git URL to clone (default the official repo)
#   RISKWATCH_GITHUB_TOKEN  read-only token for cloning a private repo; used
#                           only in this run via the environment, never saved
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

# 2. Code. If this script lives in a git checkout, deploy that checkout;
# otherwise clone or update RISKWATCH_DIR.
SELF="${BASH_SOURCE[0]:-}"
CHECKOUT=""
if [[ -f "$SELF" && -z "${RISKWATCH_DIR:-}" ]]; then
  root="$(cd "$(dirname "$SELF")/.." && pwd)"
  [[ -e "$root/.git" && -f "$root/docker-compose.yml" ]] && CHECKOUT="$root"
fi

# Read-only git commands as root on a checkout owned by someone else.
git_ro() { git -c safe.directory="$DIR" -C "$DIR" "$@"; }

if [[ -n "$CHECKOUT" ]]; then
  DIR="$CHECKOUT"
  owner="$(stat -c %U "$DIR")"
  log "Using the checkout in $DIR (owned by $owner)"
  branch="$(git_ro symbolic-ref --quiet --short HEAD || true)"
  if [[ -z "$branch" ]]; then
    warn "checkout is not on a branch; deploying it as is"
  elif [[ -n "$(git_ro status --porcelain --untracked-files=no)" ]]; then
    warn "checkout has local changes; skipping update and deploying it as is"
  else
    log "Pulling the latest $branch as $owner"
    # Pull as the checkout's owner so their GitHub login (gh) is used.
    if ! sudo -u "$owner" -H git -C "$DIR" pull --ff-only --quiet; then
      warn "git pull failed; deploying the current code. Check 'gh auth status' as $owner."
    fi
  fi
else
  export GIT_TERMINAL_PROMPT=0
  TOKEN="${RISKWATCH_GITHUB_TOKEN:-}"
  unset RISKWATCH_GITHUB_TOKEN

  if [[ -z "$TOKEN" ]] && ! git ls-remote --quiet "$REPO" "$REF" >/dev/null 2>&1; then
    if { : </dev/tty; } 2>/dev/null; then
      echo "Cannot reach $REPO anonymously (private repo?)."
      echo "Easiest: sign in with 'gh auth login', clone with 'gh repo clone', and run"
      echo "'sudo ./deploy/install.sh' from the clone. Or paste a read-only token now."
      read -rsp "GitHub token (input hidden, empty to quit): " TOKEN </dev/tty
      echo
    fi
    [[ -n "$TOKEN" ]] || die "cannot reach $REPO; run this script from a 'gh repo clone' checkout instead"
  fi

  # git_auth sends the token as an HTTP header through GIT_CONFIG_* env vars,
  # so it never appears in argv, .git/config or the remote URL.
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
    git_auth -C "$DIR" fetch --quiet --tags origin "$REF" || die "git fetch failed (check access to $REPO)"
    git -C "$DIR" checkout --quiet --force FETCH_HEAD
  else
    log "Cloning $REPO ($REF) into $DIR"
    git_auth clone --quiet --branch "$REF" "$REPO" "$DIR" || die "git clone failed (check access to $REPO)"
  fi
  TOKEN=""
fi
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
VERSION="$(git_ro describe --tags --always 2>/dev/null || echo dev)"
COMMIT="$(git_ro rev-parse HEAD 2>/dev/null || echo unknown)"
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
    echo "    Update:  cd $DIR && sudo ./deploy/install.sh"
    echo "    Data:    Docker volume riskwatch_riskwatch-data; settings in $DIR/.env"
    exit 0
  fi
  sleep 2
done
docker compose logs --tail 50 >&2 || true
die "Riskwatch did not become healthy within 2 minutes (logs above)"
