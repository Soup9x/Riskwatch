# Riskwatch

**A self-hosted, sports-first IPTV manager.** Riskwatch ingests your M3U and Xtream Codes providers, cleans up channels and EPG, re-serves them to any IPTV client (M3U, XMLTV, Xtream Codes API, HDHomeRun), and puts live sports front and centre with a "Live Events" home page.

It ships as one small Docker image: one port, one `/data` volume, no Postgres, Redis or worker containers.

> **Status: early development (milestone M0, scaffold).** The server, database, health checks, web UI shell and build pipeline are in place. Provider ingest, EPG, outputs and the sports features land in the milestones below.

Riskwatch manages streams you are already entitled to. It does not include, link to or recommend any provider or playlist.

## Install on Ubuntu (one command)

On an Ubuntu server (22.04 or newer), run:

```sh
curl -fsSL https://raw.githubusercontent.com/Soup9x/Riskwatch/main/deploy/install.sh | sudo bash
```

**If the repository is private**, first create a [fine-grained token](https://github.com/settings/personal-access-tokens/new) that can access only this repository, with the permission *Contents: Read-only*. Then run:

```sh
read -rsp "GitHub token: " RISKWATCH_GITHUB_TOKEN && echo && export RISKWATCH_GITHUB_TOKEN
curl -fsSL -H "Authorization: Bearer $RISKWATCH_GITHUB_TOKEN" -H "Accept: application/vnd.github.raw" \
  https://api.github.com/repos/Soup9x/Riskwatch/contents/deploy/install.sh \
  | sudo --preserve-env=RISKWATCH_GITHUB_TOKEN bash
unset RISKWATCH_GITHUB_TOKEN
```

You type the token without it showing on screen, and it stays out of your shell history. It's used only for the downloads in that run and is never saved, so it doesn't end up in `/opt/riskwatch/.git/config`, `.env` or the image. When you update later, the script asks for it again.

The script:

1. Installs Docker, the compose plugin and git if they're missing.
2. Clones Riskwatch into `/opt/riskwatch`.
3. Writes `/opt/riskwatch/.env` with a freshly generated `RISKWATCH_SECRET_KEY`. This file is never overwritten, so back it up.
4. Builds the image, starts the container, waits until it's healthy and prints the URL.

To update, run it again (`sudo /opt/riskwatch/deploy/install.sh`). Your data and key are kept. You can change the defaults with environment variables, for example `RISKWATCH_PORT=8080`, `RISKWATCH_DIR=/srv/riskwatch` or `RISKWATCH_REF=v0.1.0`, passed as `curl … | sudo RISKWATCH_PORT=8080 bash`.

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
