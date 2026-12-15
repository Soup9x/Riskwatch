# Riskwatch

**A self-hosted, sports-first IPTV manager.** Riskwatch ingests your M3U and Xtream Codes providers, cleans up channels and EPG, re-serves them to any IPTV client (M3U, XMLTV, Xtream Codes API, HDHomeRun), and puts live sports front and centre with a "Live Events" home page.

It ships as one small Docker image: one port, one `/data` volume, no Postgres, Redis or worker containers.

> **Status: early development (milestone M2).** You can add providers, build a channel list and give it a TV guide. Outputs (M3U/Xtream/HDHomeRun), the stream proxy, users and the sports features land in the milestones below. There is no login yet (users arrive in M3), so keep Riskwatch on a private network until then.

Riskwatch manages streams you are already entitled to. It does not include, link to or recommend any provider or playlist.

## Install on Ubuntu (one command)

On an Ubuntu server (22.04 or newer), run:

```sh
curl -fsSL https://raw.githubusercontent.com/Soup9x/Riskwatch/main/deploy/install.sh | sudo bash
```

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
| `RISKWATCH_SECRET_KEY` | *(none)* | Encrypts provider credentials and stream URLs at rest. **Required to add providers.** Keep it safe: changing it makes stored credentials unreadable |
| `RISKWATCH_BASE_URL` | *(from request)* | Public URL for generated links, e.g. `https://tv.example.com` |
| `RISKWATCH_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `RISKWATCH_LOG_FORMAT` | `text` | `text` or `json` |
| `RISKWATCH_SHUTDOWN_TIMEOUT` | `15s` | Grace period for open connections on shutdown |

## Using it (M1)

1. **Providers** → *Add provider*: an Xtream Codes account (server, username, password), an M3U URL, or an uploaded M3U file. Set the max connections your plan allows and how often to refresh.
2. Each refresh is diffed (added, removed, changed) and listed under *History*. A failed, empty or suspiciously small response (under 10% of the previous list) never wipes your streams: the last known good list is kept, and you can accept a real shrink with *Accept anyway*.
3. **Sync rules** build channels from provider streams: match on group and name (case-insensitive regex), optionally clean up names (e.g. drop `US: ` prefixes and `HD` tags), choose a group and a starting number, and preview the result before saving. Rules run after every refresh. They only add, so your renames, numbers, removed streams and deleted channels survive. Merging same-named streams into one channel is opt-in; by default channels keep the provider's own names.
4. **Channels**: groups, numbering, logos, enable/disable, bulk move/renumber/delete, and several streams per channel (from any provider) in failover order. The provider's raw stream name is always shown next to each stream.
5. **Search** (sidebar box or the Search page) finds channels and provider streams by any words in any order, ignoring punctuation: `raptors hornets` finds `NBA 01: Raptors vs Hornets 7:00 PM ET`.

## Using it (M2: TV guide)

1. **Guide sources** → *Add guide*: an XMLTV URL (plain or `.gz`), an uploaded XMLTV file, or an Xtream provider's own guide (its `xmltv.php`, using the credentials you already stored). Imports stream the file, so a 200 MB guide uses about as little memory as a small one. Riskwatch keeps listings from 12 hours ago to 14 days ahead.
2. Like playlists, a guide that fails to download, isn't XMLTV, has no listings or shrinks by more than 90% never replaces the last good one (*Accept anyway* takes a real shrink). Each import is listed under *History*.
3. **Guide matching** shows how every channel gets its guide. Riskwatch matches automatically by tvg-id (the channel's, then its streams'), then by name, ignoring things like `US:` prefixes and `HD`/`FHD`/`4K` tags. Numbers must agree, so *Sky Sports 1* never matches *Sky Sports 2* and *Channel 4 +1* never matches *Channel 4*. Each match has a confidence score; anything below the threshold (75% by default, under *Settings*) is left unmatched for you, and *Needs review* lists matches under 90%.
4. Open a channel to see ranked suggestions with the reason for each, search every guide channel, or choose *Placeholder* or *No guide*. Your choices are never changed by re-matching. A per-channel *shift* handles +1 channels and feeds that run at a different time.
5. Channels without guide data get **placeholder blocks** named after the channel (on by default, block length configurable), so clients never show an empty row.
6. **Guide** is a grid in your time zone with a now-line, live and new tags, and programme details. Selecting a programme only shows its details: Riskwatch has no DVR and never asks to record.

## API

REST under `/api/v1`, described in [`api/openapi.yaml`](api/openapi.yaml) (OpenAPI 3.1). Main resources so far:

| Path | Purpose |
| --- | --- |
| `GET /healthz` | Liveness; used by the Docker `HEALTHCHECK` |
| `GET /api/v1/health`, `/system/info` | Readiness and build info |
| `/api/v1/providers` (+ `/{id}/refresh`, `/upload`, `/refreshes`, `/groups`) | Providers, refreshes and their diffs |
| `GET /api/v1/streams` | Browse and search provider streams |
| `/api/v1/channels` (+ `/{id}/streams`, `/bulk`) | Channels and their ordered streams |
| `/api/v1/channel-groups` | Channel groups |
| `/api/v1/sync-rules` (+ `/preview`, `/apply`) | Auto-sync rules |
| `GET /api/v1/search?q=` | Search channels and streams together |
| `GET /api/v1/guide` | The guide grid for a time window |
| `/api/v1/guide/sources` (+ `/{id}/refresh`, `/upload`, `/refreshes`) | XMLTV guide sources and their imports |
| `GET /api/v1/guide/channels`, `/guide/mappings`; `POST /guide/match`; `/guide/settings` | Guide channels, per-channel mappings, re-matching and settings |
| `/api/v1/channels/{id}/guide` (+ `/suggestions`) | A channel's guide override and ranked suggestions |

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
| **M1** ✅ | Providers (M3U and Xtream ingest, last-known-good snapshots, diffs, encrypted credentials), channel manager, sync rules, search |
| **M2** ✅ | EPG: streaming XMLTV import, auto-matching with confidence, overrides, dummy EPG, guide grid |
| M3 | Outputs (M3U, XMLTV, Xtream Codes API, HDHomeRun), shared-connection stream proxy with failover, users and API keys, dashboard |
| M4 | Sports data: ESPN, TheSportsDB and provider-derived schedule sources |
| M5 | Event matcher and auto-created event channels |
| M6 | Sports UI: Live Events, My Teams, Where to watch, spoiler-free scores, racing and golf sessions, calendar and iCal |
| M7 | Alerts, transcoding presets, docs and the API docs page |

## Acknowledgements

Riskwatch is inspired by the ideas behind Dispatcharr, Jellyfin, Sportarr and Teamarr. It is an independent MIT-licensed implementation and contains no code from those projects.

## License

[MIT](LICENSE)
