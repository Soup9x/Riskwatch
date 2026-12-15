# CLAUDE.md

Guidance for AI assistants and contributors working on Riskwatch.

## What this is

A self-hosted, sports-first IPTV manager: one Go binary with an embedded React UI, SQLite storage and an in-process job scheduler. Delivered in milestones M0–M7 (see README). One PR per milestone; finish and test a milestone before starting the next.

## Commands

```sh
make web-deps        # once: npm ci in web/
make build           # web/dist + bin/riskwatch
make test            # go test -race ./... and vitest
make lint            # golangci-lint run ./... ; tsc -b --noEmit ; eslint
make gen             # regenerate web/src/api/schema.d.ts from api/openapi.yaml
go test ./internal/server -run TestSPA   # a single Go test
cd web && npx vitest run src/lib         # a single frontend test file
```

CI (`.github/workflows/ci.yml`) runs: `go mod tidy -diff`, `go vet`, `go test -race`, golangci-lint v2.16, the generated-client freshness check, typecheck, ESLint, Vitest, Vite build and a Docker build. Run `make lint test` before pushing.

## Layout

```
cmd/riskwatch/        main: serve | healthcheck | version
internal/config/      env config (RISKWATCH_*), validated in Load()
internal/logging/     slog setup (text|json)
internal/db/          SQLite open (WAL, FK on) + goose migrations
  migrations/sqlite/  NNNNN_name.sql, embedded
internal/server/      chi router, middleware, /healthz, /api/v1, SPA fallback
internal/jobs/        in-process interval scheduler (no Redis/workers)
internal/secrets/     AES-GCM sealing + HMAC keyed by RISKWATCH_SECRET_KEY
internal/fetch/       outbound GETs whose errors never contain the URL
internal/m3u/         streaming M3U parser (callback per entry)
internal/xtream/      upstream Xtream Codes client (player_api.php)
internal/providers/   provider CRUD, refresh service, snapshot diff, streams
internal/channels/    channels, groups, bulk edit, sync rules engine
internal/search/      forgiving word search -> portable LOWER/LIKE SQL
internal/xmltv/       streaming XMLTV parser (gzip, callback per channel/programme)
internal/epg/         guide sources, batched import, matcher, mappings, guide grid, export
internal/auth/        users, sessions, API keys, output tokens, PBKDF2 hashing, failure limiter
internal/sports/      leagues, teams, events; ScheduleProvider (ESPN, TheSportsDB, provider-derived); stream-name parser
internal/auto/        automatic channels: sources, classify, event matcher, plan, apply, Fix screen issues
internal/events/      in-process event bus + recent ring (dashboard, notifications)
internal/notify/      M7 notifications: topic registry, destinations (sealed), Discord/ntfy/Gotify/webhook senders, dedup + rate limit
internal/stream/      shared-connection proxy: relays, failover, provider/user limits, HLS->TS, FFmpeg transcode relays
internal/transcode/   FFmpeg presets, detection, transcoding settings (settings table)
internal/outputs/     lineup, M3U and XMLTV writers (HTTP handlers live in server/outputs.go)
internal/version/     build info via -ldflags
api/openapi.yaml      OpenAPI 3.1 — source of truth for /api/v1
deploy/install.sh     one-shot Ubuntu install/update (Docker); shellcheck-clean
web/                  React + TS + Vite + Tailwind v4 + TanStack Query + React Router
  embed.go            go:embed of web/dist
  src/api/            schema.d.ts (generated), client.ts, queries.ts
  src/components/LivePlayer.tsx  browser player (mpegts.js), used by PlayerDock and pages/Watch.tsx
  src/components/PlayerDock.tsx  floating player window (DockProvider in Layout), lib/dock.ts holds useDock
```

## Conventions

**Go**
- Stdlib first. Allowed deps: chi, modernc.org/sqlite, goose, go.yaml.in/yaml (tests). Ask before adding more.
- Pass dependencies explicitly (no globals); config via `config.Load(os.Getenv)`, so tests inject env maps.
- Log with `*slog.Logger` and key/value pairs. **Never log secrets**: no query strings, no credentials. Xtream-style `/live/{user}/{pass}/...` and `/o/{token}/...` paths are redacted by `redactPath` — extend it for any new credential-bearing route. Upstream stream URLs never go into logs, errors or events.
- Tests are table-driven where there are cases, live next to the code, and use only synthetic fixtures (`testdata/`). Never commit real provider URLs, credentials or playlists.
- No `WriteTimeout` on the HTTP server (streams are long-lived); put per-route timeouts on API groups instead.

**Database**
- Migrations are append-only goose SQL files in `internal/db/migrations/sqlite/`, with `-- +goose Up` and `-- +goose Down`. Never edit a merged migration.
- Keep SQL portable for a future Postgres backend: `INTEGER PRIMARY KEY` ids, `TIMESTAMP` columns written as UTC `time.Time` from Go, no SQLite-only functions in queries. A Postgres set would live in `migrations/postgres/`.
- Use `database/sql` with `?` placeholders through a small repository per domain; no ORM.

**API**
- REST under `/api/v1`, JSON, errors as `{"error":{"code","message"}}` via `writeError`.
- Every route must be in `api/openapi.yaml`; `TestOpenAPIMatchesRoutes` fails otherwise. After editing the spec, run `make gen` and commit `schema.d.ts`.
- Register v1 routes in `server.routesV1`, inside the `authenticate` group unless public on purpose. Wrap admin-only routes in `requireAdmin`; `adminWrites` lets viewers read. Handlers get the caller via `principalFrom(ctx)`.
- Client-facing outputs (outside `/api/v1`) are in `server.routesOutputs`, authenticated by the user's output token, with no timeout.
- Server tests: `newEnv(t, key)` wires everything with an admin; `env.asAdmin()` adds its API key, `env.viewer(t, ...)` makes a viewer.

**Frontend**
- Data fetching only through TanStack Query hooks in `src/api/queries.ts`, using the typed `api` client.
- Use the theme tokens in `src/index.css` (`bg-surface`, `bg-panel`, `bg-field`, `text-strong`, `text-muted`, `border-border`, `bg-accent`, `text-accent-fg`, `bg-accent-soft`, `ring-accent-line`, `text-live`, ...). Near-black with dark red accents; red text on dark uses `text-accent-fg` (the darker `accent` is for fills). Headings use `font-display`.
- Forms, editors and details open in a centred `Modal` (never a side panel): `wide` for big editors. Nothing should open at the edge of a wide screen.
- To play something, use `WatchButton`/`WatchLink` (opens the floating player via `useDock`); never link to `/watch/...` directly. `/watch/:id` is the pop-out page and closes the floating player when it opens.
- Sidebar sections live in `components/Layout.tsx` (`sections`); add new pages there.
- Times are shown in the user's time zone.

**Security ground rules**
- Encrypt provider credentials at rest with `RISKWATCH_SECRET_KEY`; rate-limit auth endpoints; output URLs revocable per user.
- Never scrape provider websites; use only their M3U, Xtream API and EPG.
- Stream large inputs (XMLTV can be 200 MB); keep memory flat.

**Licensing**
- MIT. Do not copy code from Dispatcharr/Teamarr (AGPL) or Jellyfin/Sportarr (GPL). Re-implement from public behaviour and docs only.

## Milestone status

- **M0 (scaffold): done.** Config, logging, SQLite + migrations (`settings` table), health endpoints, system info, job scheduler, embedded UI shell with placeholder pages, OpenAPI spec + generated client, Docker (distroless, ~25 MB, non-root), compose (builds from source as `riskwatch:local`), one-shot `deploy/install.sh`, CI.
- **M1 (providers + channels): done.** Migration 00002. Providers (m3u_url, m3u_upload, xtream) with sealed credentials; refresh job every minute picks due providers; last-known-good + diff history; channel manager, groups, bulk, sync rules with preview; search API + UI (Search page, sidebar box); Providers / Channels / Sync rules pages.
- **M2 (EPG): done.** Migration 00003. Guide sources (xmltv_url, xmltv_upload, provider = Xtream xmltv.php); `epg.refresh` job every minute picks due sources and re-runs matching when marked dirty; auto-match with confidence + reasons, manual/dummy/none overrides, per-channel shift, placeholder (dummy) programmes; guide grid API + UI; Guide sources / Guide matching pages.
- **M3 (outputs, proxy, users): done.** Migration 00004. Local users (admin/viewer, first-run setup, sessions, API keys, rate-limited sign-in, per-user stream limits), per-user revocable output token; M3U, XMLTV, Xtream Codes API, HDHomeRun outputs; shared-connection proxy with failover, stall detection, provider limits with idle-relay handover, HLS passthrough; event bus; admin dashboard; Account/Users/Dashboard pages; Watch in player from the guide.
- **Browser player: done** (moved forward from M6, before M4). `GET /api/v1/channels/{id}/watch` (session or API key, any role, no timeout, output `browser`) streams MPEG-TS through the proxy; `web/src/components/LivePlayer.tsx` plays it with mpegts.js; `/watch/:id` page; Watch buttons on Guide, Search, Channels. Multiview not included.
- **M7 notifications + transcoding: done** (in parallel with M4). Migration 00006. Notification destinations (discord, ntfy, gotify, webhook) with sealed config; per-destination topics, dedup window and rate limit; test send; Notifications page. FFmpeg presets (remux, audio-aac, browser, h264-720p/480p), `ffmpeg` Docker target, `?preset=` on stream/playlist/watch URLs, default preset for apps, browser player auto-fallback, System → Transcoding. Docs and the API docs page are still to come in M7.
- **M4 (sports data): done.** Migration 00005. `sports.ScheduleProvider` with ESPN (public site API, no key), TheSportsDB (v1, `RISKWATCH_THESPORTSDB_API_KEY`, free key `123`) and `Derived` (events parsed from provider stream names); `sports.refresh` job every minute picks due leagues and provider leagues after stream changes; Sports schedule page (everyone) and Sports leagues page (admins) with a parse preview.
- **M5 (automatic channels): done.** Migration 00007. Auto sources select provider streams; each stream is classified (placeholder, event, alternate, camera, regular), event streams are matched to `sports_events` and grouped into event channels with a time window, regular channels are built from guide matches; user edits lock fields; Fix screen for unmatched/weak/no-guide; `auto.channels` job every minute; Automatic channels and Fix pages; per-feed watch (`/streams/{id}/watch`).
- **UI redesign + floating player: done** (covers M6's dark theme). Black/dark red theme, collapsible sidebar sections (Watch, Channels, Sources, Admin; "/" or Ctrl+K focuses search), centred modals for every editor, floating player that keeps playing across pages.
- **M6 (sports UI): done.** Migration 00008. Scores (`home_score`/`away_score`, ESPN + TSDB, only once live/final), per-user follows (`user_followed_teams`, `user_followed_leagues`) and `user_sports_prefs.spoiler_free` (default on) via `GET/PATCH /me/sports`; where to watch (`sports.Store.WhereToWatch`): event channels + guide channels; `?followed`, `?meeting_of`, `?watch` on `/sports/events`; `/o/{token}/sports.ics`; sports-aware `/search` (`events`). Pages: Live Events (home), My teams, Calendar, event window (`?event=<id>` on any page, `EventModalHost` in Layout).
- **Sports alerts: done.** Notification topics (group Sports): `auto.unresolved` (default on), `auto.synced`, `sports.starting` (a followed game or session starts within 15 min, with where to watch) and `sports.no_stream` (same, but nothing carries it; default on). `sports.Alerter` is the `sports.alerts` job (every minute, events followed by any user, once per event per process).
- Next: M7 docs and the API docs page.

## Decisions log

- Go 1.27, chi v5, modernc.org/sqlite, goose v3 (Provider API, embedded FS).
- Frontend: React 19, Vite 8, Tailwind 4, TanStack Query 5, React Router 8 (declarative mode), openapi-typescript + openapi-fetch. TypeScript pinned to 5.9 because openapi-typescript and typescript-eslint don't support TS 6+ yet.
- Runtime image is `distroless/static` (no shell, no FFmpeg), the last Dockerfile stage (`default`). The optional `ffmpeg` target is Alpine + FFmpeg, same binary and user; compose picks it with `RISKWATCH_TARGET=ffmpeg` (install.sh: `RISKWATCH_FFMPEG=1`). CI builds both.
- No published image yet: compose and `deploy/install.sh` build from source. Publishing to GHCR can come later.
- Provider data model (M1): `streams` is the last-known-good snapshot. Rows are soft-removed (`removed_at`) and revived, never wiped by a failed, empty or >90%-shrunk refresh (`?force=true` accepts a shrink). Stream identity is `x:<id>` for Xtream-style URLs (so a password change isn't "every stream replaced") else `u:<HMAC of URL>`. M3U stream URLs are sealed (`url_enc`); Xtream URLs are rebuilt from credentials. `fingerprint` (HMAC) detects changes without decrypting. The raw provider name (`streams.name`) is always kept and shown/searchable beside channel names.
- Sync rules only add: they create missing channels (keyed by `rule_id`+`rule_key`) and link new streams, never overwrite user edits. User-removed links go to `channel_stream_exclusions`; deleted rule channels go to `sync_rule_ignores`. `merge_by_name` is opt-in (Nolan prefers provider names by default; grouping one game's many streams belongs to M5 event matching, without forcing a merge).
- Search splits queries into words on non-alphanumerics; every word must match some field (AND of ORs, `LOWER(..) LIKE`). Channel search also matches linked streams' raw names. M6 makes it sports-aware.
- The M1 API has no auth yet (M3 adds users); `/api/v1` never returns credentials or stream URLs.
- EPG data model (M2): programmes are written in batches of 5,000 rows per transaction into a new `generation` and the source switches to it only after a good import, so a large import never holds SQLite's write lock for long and a failed/empty/>90%-shrunk import (`?force=true` accepts a shrink) leaves the last good guide in place. Old generations are deleted in batches. Only programmes from 12 h ago to 14 days ahead are stored. Guide channels are keyed by (source, xmltv_id) and soft-removed, so mappings survive refreshes.
- Matching (M2): confidence 1.0 channel tvg-id, 0.97 stream tvg-id, 0.92 exact name, 0.88 exact stream name, up to 0.85 fuzzy (Dice on words). Names drop country prefixes and quality tags; digits must agree exactly ("Sports 1" ≠ "Sports 2", "+1" ≠ live). Ties prefer guide channels with programmes, then lower source priority. Threshold (default 0.75) and placeholder settings live in `settings` (`epg.*`). Matching re-runs after each import, after provider refreshes and on the next tick after any channel/rule change (`markGuideDirty`).
- No DVR, ever: the guide UI only shows programme details. Playing from the guide arrives with the M3 proxy and must never offer recording.
- `web/dist/.keep` is committed so `go build` works without a frontend build; the server then shows a "UI not built" page.
- Auth (M3): stdlib only. Passwords are PBKDF2-HMAC-SHA256 (600k iterations, count stored in the hash). Session cookies (`riskwatch_session`, 30-day sliding) and API keys (`rwk_…`) are stored as SHA-256. CSRF: SameSite=Lax plus an Origin/Sec-Fetch-Site check on cookie-authenticated writes. Sign-in limiter is in memory: 10 failures/IP or 20/username per 15 min. Client IPs come from `CF-Connecting-IP`/`X-Forwarded-For` only from `RISKWATCH_TRUSTED_PROXIES` (default loopback + private ranges).
- Outputs (M3): each user has one output token (40 hex chars, stored in clear because URLs must be shown again). It is the secret in `/o/<token>/…` and the Xtream password (username = Riskwatch username). Rotating it revokes all of that user's URLs and kicks their streams. Bad tokens are counted per IP (60 per 15 min, then 429) but valid tokens are never blocked. XMLTV channel ids are `riskwatch.<channel id>` in both playlist and guide. Channels without a number get numbers after the highest one (HDHomeRun needs one). Only enabled channels with an active stream from an enabled provider are listed. No VOD/series in the Xtream API.
- Proxy (M3): one relay per channel; viewers read a ring buffer (32 KiB × 96 chunks) and slow viewers skip ahead rather than stall others. A relay tries streams in priority order, each source twice per failing streak; 30 s of healthy play resets the streak and reconnects to the same stream. Stall timeout 15 s. A relay lingers 10 s after its last viewer; a lingering relay's provider slot is handed to a new channel when that provider is full. HLS media playlists are followed from the live edge and concatenated as TS (no AES/fMP4). User limits count viewers; HDHomeRun TunerCount = user limit, else the sum of provider limits (6 if any is unlimited).
- Browser player: no FFmpeg. The proxy already turns HLS into TS, so one path serves every source: the browser fetches `/api/v1/channels/{id}/watch` and mpegts.js (Apache-2.0, lazy-loaded chunk) remuxes TS to fMP4 for MSE. hls.js isn't needed. Codecs the browser can't decode (MPEG-2, often AC-3) get a clear message and the external-player link; an FFmpeg browser preset can come with M7's optional FFmpeg image. Cross-site (`Sec-Fetch-Site: cross-site|same-site`) requests to the watch route are refused. The player reconnects up to 3 times on a dropped connection, never on 4xx/5xx; resuming after pause jumps to the live edge.
- Sports data (M4): leagues live in the DB (`sports_leagues`, added from a built-in catalog or any ESPN `<sport>/<league>` slug / TheSportsDB id), not env vars. ESPN team leagues are fetched per US-Eastern day (`?dates=YYYYMMDD`, date ranges are unreliable) plus `/teams`; racing per year, each competition (FP1, Qual, Race…) becoming one event with `meeting` = the race weekend. TheSportsDB: `lookupleague` (current season) + `eventsseason` + `eventsnextleague`/`eventspastleague`; F1/F2 sessions are separate events there, the session is parsed from the name; a `00:00:00` motorsport time means TBD. Events are upserted by (league, ext_id); events in the refreshed window missing from a good refresh are soft-removed and revived later; an empty result keeps the old schedule (`kept`) unless `force`. Events older than 30 days are deleted. No scores are stored (spoiler-free by default; M6 decides).
- Stream-name parser (`sports.ParseName`): repairs mojibake, reads `(YYYY MM DD HH:MM:SS)` timestamps in the league's zone (default America/New_York) or trailing clock times like `7:00 PM ET`, treats years ≥ 2090 and title-less names as placeholders, strips `(…) |` prefixes, slot numbers and `[feed]` labels, detects series (F1/F2/F3/F1 Academy/MotoGP/…, NBA/NFL/…) with the title winning over prefixes, then sessions or `A vs B` / `A @ B`. Provider events group by series + meeting + session + local day (teams: series + teams + day); the earliest feed time wins; all streams are linked in `sports_event_streams` with their feed.
- Events (M3): `internal/events` bus, in memory, last 200 kept for the dashboard. Types: stream.started/stopped/failover/failed, limit.provider/user, provider.refreshed, guide.refreshed, sports.refreshed, auth.login_failed/rate_limited, user.created. M7 notifiers subscribe with `Bus.Subscribe`; never put URLs or secrets in event data.
- Automatic channels (M5): `internal/auto` reuses `sports.ParseName` and the EPG matcher (`epg.NameMatcher`). Channels it owns have a `channel_auto` row keyed by `auto_key`: `e:<event id>[:feed]` (scheduled event), `p:<derived key>[:feed]` (provider-only event), `g:<xmltv id>` (guided regular), `n:<name key>` (unguided regular), so the same channel from several providers merges into one with backups. Each stream is claimed by the first enabled source (sort order) that matches; claimed streams are skipped by sync rules (`channels.Store.SkipStreams`). Match score: teams (exact/subset/nickname/Dice, home/away swap allowed) or motorsport series + meeting + session, times within 12 h; provider-derived schedule candidates are scaled ×0.95; under 0.85 is a `low_confidence` issue, no candidate for a scheduled, recent series is `unmatched_event` (and the only kind that publishes `auto.unresolved` on the bus, once per issue, max 10 per run). A stale or weak name falls back to the stream's guide programme. Event windows: start − `auto.event_lead_minutes` (180) to end + `auto.event_lag_minutes` (60), end = schedule end or a typical length per sport; outputs list event channels only inside the window (`outputs.Lineup(now)`); their guide is synthesized (`Effective = "event"`), not matched. Event channels are deleted `auto.keep_ended_hours` (24) after the window. Numbers: events from `auto.event_number_start` (9000), regulars from the source's `number_start`. Alternate feeds (driver cams, trackers) are linked to the event (`event_stream_links`) and watchable per stream from the Sports page, not channels, unless the source's `alternate_feeds` is on. Edits lock fields (`channel_auto.locked`: name, number, group, logo, tvg_id, streams); `unlock` hands them back; deleting adds to `auto_ignores`. Manual Fix links (`event_stream_links.mode = manual|ignored`) always win over the matcher. `/streams/{id}/watch` uses negative ids in the proxy for single-stream relays and only serves streams linked to an event.
- Notifications (M7): `internal/notify` subscribes to the bus; `Handle` never blocks (inbox 512, then drop + log). Admins choose **topics**, not raw event types: a topic is a key + label + group + `Match(Event)` (default: Type == Key) + `DedupKey(Event)`, so `provider.refreshed` splits into `provider.refresh.ok`/`.failed` by level. Later milestones add sports alerts by calling `notify.Register(Topic{...})` and publishing events; nothing else changes. Dedup: same destination + topic + dedup key within `dedup_minutes` (default 10) is sent once. Rate limit: token bucket of `rate_per_minute` (default 10) per destination; excess is counted and summarised (next message gets a "Suppressed" field, or a summary message within 15 s once capacity returns). One retry on 429/5xx/network errors (honours Retry-After / Discord retry_after, max 30 s). No redirects are followed. Delivery errors never contain the URL/token (only host:port at most) and are stored as `last_error`; notification failures are never published on the bus (no loops). Discord payloads set `allowed_mentions.parse=[]` so names can't ping @everyone. Generic webhooks get `{topic,title,message,level,time,fields,event}`, signed with HMAC-SHA256 when a secret is set.
- Transcoding (M7): no schema change; settings live in `settings` (`transcode.default_preset`, `transcode.max_sessions`, default 2) and are cached in `transcode.Store`. FFmpeg is detected once at start-up (`RISKWATCH_FFMPEG_PATH`, default `ffmpeg`, `off` disables) along with the encoders presets need (libx264, aac); a preset whose encoder is missing is unavailable. Relays are keyed by (channel, preset): a transcode relay joins the channel's original relay as an *internal* viewer (not listed, no events, no user limit) and pipes it through FFmpeg stdin→stdout, so upstream connections, failover and provider limits stay shared and FFmpeg never sees a URL. FFmpeg is restarted up to 3 times per failing streak; then `stream.failed` with `preset`. `MaxTranscodes` counts transcode relays; a lingering one is stopped to free a slot. Preset choice: `?preset=` wins, else the default preset for app outputs (m3u, xtream, hdhr) only; `original` means none. Playlists validate `?preset=` and append it to each stream URL. Errors: unknown preset 400 `unknown_preset`, no FFmpeg/encoder 501 `transcode_unavailable`, limit 503 `transcode_limit`. The browser player falls back automatically on MEDIA_ERROR or a stream without a video track (`fallbackPreset`: audio-aac when video is H.264, else browser) and never loops.
- Sports UI (M6): spoiler-free is a client concern for the API (scores are always returned; the UI hides them, `Show score` reveals one game per page view) but the iCal feed leaves results out for spoiler-free users. Live = status live, or scheduled and between start and `estimated_end` (end_at, else `sports.TypicalLength`, shared with M5). Where to watch: automatic event channels (`channel_auto.event_id`), then enabled channels with streams whose guide shows a programme naming the event around its start (both teams' names or nicknames as whole words; motorsport: same series via `SeriesOf` and same or no session; other: every significant word of the name); guide lookup only when the list spans ≤ 4 days (`?watch=true`, the event detail, the home page) and uses the (channel, start) index. Event search rewrites words (`fp2` → practice2, `quali`, `gp` → prix; drops `vs`, `at`, `tonight`) and matches the session as `REPLACE(session, '_', '')`. Follows are per user, viewers included; the calendar feed lists follows, else everything.
- UI redesign: one floating player (`DockProvider` around the routes in `Layout`), so a stream keeps playing across pages; opening another replaces it, closing unmounts `LivePlayer` and the server releases the connection. It can be dragged by its title bar (kept on screen), switched large/small (remembered in localStorage), minimised to a bar at the bottom (still playing) and made fullscreen (the player body, not just the `<video>`). "Open in a new tab" goes to `/watch/...` and closes the floating copy, so one user never holds two streams for it. Watch links are real links, so Ctrl/middle-click opens a tab. No web fonts are bundled: Inter/Space Grotesk are used if installed, else the system sans.
- Automatic channels, after real F1 listings: "Driver | Team | ABC" driver info streams are camera feeds (series from the stream's group), never regular channels. The `[feed]` label is read before trailing `(...)` tags, so "Practice 3 (Other TV) [Other TV]" is an alternate feed of Practice 3. Unmatched feeds are settled after all feeds are seen: one whose name-derived session key (`sports.DeriveEvent`) equals a matched feed's joins that match. Name-only event channels are named like scheduled ones: `F1: <Meeting> - <Session>`, `F2: ...` (F2/F3/F1 Academy meetings are "X Grand Prix" too). Shows are sessions (`pre_qualifying`, `post_qualifying`, `warm_up`, plus pre/post-race) and never raise unmatched issues. Schedules with 2-3 unnumbered "Practice" sessions in one weekend get numbered by start time on refresh; a generic-practice event matched by a "Practice 3" feed is named "Practice 3". A managed channel no source produces any more is deleted on the next run unless the user edited it (any lock) or its source or a stream's provider is disabled. Regular channels add unclaimed streams with the same guide id or name key as backups (source's own streams first; same provider when the source is limited to one; the source's name pattern applies); backups are not "claimed" for sync rules. A fuzzy (similar-name) guide match gives a regular channel its guide but not its name; EPG fuzzy matching ignores names that agree only on ≤ 3 characters after stop words ("F1 TV" vs "F1 Channel").
