# Riskwatch

**A self-hosted, sports-first IPTV manager.** Riskwatch ingests your M3U and Xtream Codes providers, cleans up channels and EPG, re-serves them to any IPTV client (M3U, XMLTV, Xtream Codes API, HDHomeRun), and puts live sports front and centre with a "Live Events" home page.

It ships as one small Docker image: one port, one `/data` volume, no Postgres, Redis or worker containers.

> **Status: early development (milestone M0, scaffold).** The server, database, health checks, web UI shell and build pipeline are in place. Provider ingest, EPG, outputs and the sports features land in the milestones below.

Riskwatch manages streams you are already entitled to. It does not include, link to or recommend any provider or playlist.

## Install on Ubuntu

On an Ubuntu server (22.04 or newer), sign in to GitHub once, clone the repo and run the installer from the clone. This works when the repo is private too.

```sh
sudo apt update && sudo apt install -y gh git
gh auth login                    # GitHub.com, HTTPS, "Yes" to authenticate Git
gh repo clone Soup9x/Riskwatch ~/riskwatch
cd ~/riskwatch && sudo ./deploy/install.sh
```

The installer:

1. Installs Docker and the compose plugin if they're missing.
2. Writes `~/riskwatch/.env`, which is root-only, with a freshly generated `RISKWATCH_SECRET_KEY`. It never overwrites that file, so back it up.
3. Builds the image, starts the container, waits until it's healthy and prints the URL (port 9191 by default).

**To update**, run `cd ~/riskwatch && sudo ./deploy/install.sh` again. It pulls the latest code as your user, so it uses your `gh` login rather than root's, then rebuilds and restarts. Your data and key are kept.

To use a different host port, run `sudo RISKWATCH_PORT=8080 ./deploy/install.sh`.

If the repo is public, you can skip the clone and run a one-liner, which clones into `/opt/riskwatch`:

```sh
curl -fsSL https://raw.githubusercontent.com/Soup9x/Riskwatch/main/deploy/install.sh | sudo bash
```

For a private repo without `gh`, run that same one-liner with `RISKWATCH_GITHUB_TOKEN` set to a read-only token. The installer also asks for a token at a hidden prompt if it can't reach the repo.

## Manual Docker setup

```sh
git clone https://github.com/Soup9x/Riskwatch.git && cd Riskwatch
echo "RISKWATCH_SECRET_KEY=$(openssl rand -base64 32)" > .env   # keep this safe
docker compose up -d --build
# open http://localhost:9191
```

## Configuration

Everything is set by environment variables, and every one has a default.

| Variable | Default | Description |
| --- | --- | --- |
| `RISKWATCH_PORT` | `9191` | HTTP port for the UI, API, outputs and streams |
| `RISKWATCH_HOST` | *(all interfaces)* | Interface to bind |
| `RISKWATCH_DATA_DIR` | `/data` | Persistent data directory |
| `RISKWATCH_DB_PATH` | `$DATA_DIR/riskwatch.db` | SQLite database file |
| `RISKWATCH_SECRET_KEY` | *(none)* | Encrypts provider credentials at rest. Needed once providers exist (M1) |
| `RISKWATCH_BASE_URL` | *(from request)* | Public URL for generated links, e.g. `https://tv.example.com` |
| `RISKWATCH_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `RISKWATCH_LOG_FORMAT` | `text` | `text` or `json` |
| `RISKWATCH_SHUTDOWN_TIMEOUT` | `15s` | Grace period for open connections on shutdown |

## Endpoints so far

| Path | Purpose |
| --- | --- |
| `GET /healthz` | Liveness; used by the Docker `HEALTHCHECK` (`riskwatch healthcheck`) |
| `GET /api/v1/health` | Readiness, including a database check (200 or 503) |
| `GET /api/v1/system/info` | Version, commit, build date and uptime |
| `/` | The web UI |

The API is described in [`api/openapi.yaml`](api/openapi.yaml) (OpenAPI 3.1).

## Development

Requirements: Go 1.27+, Node 22+, and [golangci-lint](https://golangci-lint.run) v2 for linting.

```sh
make web-deps   # npm ci in web/
make build      # build the UI into web/dist, then bin/riskwatch with it embedded
make run        # run with ./data as the data dir, on :9191
make dev        # Vite dev server on :5173 (proxies /api to :9191), run alongside `make run`
make test       # Go tests (with -race) and frontend tests
make lint       # golangci-lint, tsc type-check and ESLint
make gen        # regenerate the typed TS client from api/openapi.yaml
make docker     # build the riskwatch:dev image
```

See [`CLAUDE.md`](CLAUDE.md) for the code layout and conventions.

## Roadmap

| Milestone | Scope |
| --- | --- |
| **M0** ✅ | Scaffold: Go layout, embedded UI, migrations, config, logging, health checks, Docker, CI |
| M1 | Providers (M3U and Xtream ingest, last-known-good snapshots) and the channel manager |
| M2 | EPG: streaming XMLTV import, auto-matching with confidence, overrides, dummy EPG |
| M3 | Outputs (M3U, XMLTV, Xtream Codes API, HDHomeRun), shared-connection stream proxy with failover, users and API keys, dashboard |
| M4 | Sports data: ESPN, TheSportsDB and provider-derived schedule sources |
| M5 | Event matcher and auto-created event channels |
| M6 | Sports UI: Live Events, My Teams, Where to watch, spoiler-free scores, racing and golf sessions, calendar and iCal |
| M7 | Alerts, transcoding presets, docs and the API docs page |

## Acknowledgements

Riskwatch is inspired by the ideas behind Dispatcharr, Jellyfin, Sportarr and Teamarr. It is an independent MIT-licensed implementation and contains no code from those projects.

## License

[MIT](LICENSE)
