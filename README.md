# Riskwatch

**A self-hosted, sports-first IPTV manager.** Riskwatch ingests your M3U and Xtream Codes providers, cleans up channels and EPG, re-serves them to any IPTV client (M3U, XMLTV, Xtream Codes API, HDHomeRun), and puts live sports front and centre with a "Live Events" home page.

It ships as one small Docker image: one port, one `/data` volume, no Postgres, Redis or worker containers.

**What it does**

- **Providers and guides:** Xtream Codes and M3U providers, XMLTV guides (any size), last-known-good snapshots so a bad refresh never wipes your list, provider credentials encrypted at rest.
- **Channels that build themselves:** one channel per game or race session, named from real schedules (ESPN, TheSportsDB, or your provider's own event names), listed only around game time with every provider's feed as a backup; regular channels named, logoed and guided from XMLTV and merged across providers. A Fix screen for what it can't sort out.
- **Sports first:** a Live Events home page (what's on now and next, and where to watch it), My teams, spoiler-free scores, race weekends with every session, driver cams and onboards, a calendar with an iCal feed, and search that understands `lions bears` or `f1 quali`.
- **Watch anywhere:** a built-in browser player that keeps playing while you browse, plus M3U, XMLTV, Xtream Codes API and a virtual HDHomeRun tuner for TiviMate, Plex, Jellyfin, Emby and friends. One shared provider connection per channel, automatic failover, provider and per-user limits. No DVR, ever.
- **Run it yourself:** local users, API keys, notifications to Discord, ntfy, Gotify or webhooks, optional FFmpeg presets, a documented REST API.

> **Status: v1.** New here? Follow the **[setup guide](docs/setup.md)**: install, add a provider, a guide and your leagues, let Riskwatch build your channels, connect your apps.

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
4. Installs a small host updater (systemd units) so admins can update from the web UI.
5. Builds the image, backs up the database, starts the container, waits until it's healthy and prints the URL. If an update doesn't come up healthy within 2 minutes, it restores the previous image and the database backup.

Open that URL and create the admin account: the first visit to a new server asks for it. Until an admin exists anyone who can reach the server could claim it, so finish this step straight away.

To update, open **Admin → Updates** in the web UI (it shows what's new, with the merged pull requests, and has an *Update now* button with a live log), or run the script again (`sudo /opt/riskwatch/deploy/install.sh`). Your data, key, port, branch and FFmpeg choice are kept. You can change the defaults with environment variables, for example `RISKWATCH_PORT=8080`, `RISKWATCH_DIR=/srv/riskwatch` or `RISKWATCH_REF=v0.1.0`, passed as `curl … | sudo RISKWATCH_PORT=8080 bash`.

For backups, running behind a domain or Cloudflare Access, and troubleshooting, see the [setup guide](docs/setup.md).

### FFmpeg image (optional transcoding)

The standard image has no FFmpeg (it's tiny and has nothing to patch). To use the transcoding presets below, install or switch with `RISKWATCH_FFMPEG=1`:

```sh
curl -fsSL https://raw.githubusercontent.com/Soup9x/Riskwatch/main/deploy/install.sh | sudo RISKWATCH_FFMPEG=1 bash
```

The choice is saved in `.env` (`RISKWATCH_TARGET=ffmpeg`), so later updates keep it; `RISKWATCH_FFMPEG=0` switches back. With plain compose, put `RISKWATCH_TARGET=ffmpeg` and `RISKWATCH_IMAGE_TAG=local-ffmpeg` in `.env`. The FFmpeg image is Alpine-based and about 60 MB larger.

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
| `RISKWATCH_CAST_URL` | *(base URL, else from request)* | How TVs on your network reach Riskwatch when you cast a game, e.g. `http://192.168.1.20:9191`. Set it when the browser uses `localhost` or a public address the TV can't (or shouldn't) use |
| `RISKWATCH_EMBED_ORIGINS` | *(none)* | Sites that may show the player pages (`/embed/...`) in a frame, separated by commas, e.g. `https://colony.example.com` for a [Colony](https://github.com/Soup9x/Colony) dashboard. No other page can be framed |
| `RISKWATCH_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `RISKWATCH_LOG_FORMAT` | `text` | `text` or `json` |
| `RISKWATCH_SHUTDOWN_TIMEOUT` | `15s` | Grace period for open connections on shutdown |
| `RISKWATCH_FFMPEG_PATH` | `ffmpeg` | FFmpeg for transcoding presets. Found automatically in the FFmpeg image; `off` disables presets. Without FFmpeg, everything else works and presets are just unavailable |
| `RISKWATCH_THESPORTSDB_API_KEY` | *(free test key)* | Your [TheSportsDB](https://www.thesportsdb.com) API key. The free key returns only a few events per call; a personal key gives full seasons. ESPN needs no key |
| `RISKWATCH_UPDATE_REPO` | `Soup9x/Riskwatch` | GitHub repository the Updates page compares the running build with (`off` stops Riskwatch from asking GitHub). The host updater's repository wins when installed |
| `RISKWATCH_UPDATE_BRANCH` | `main` | Branch it follows (the host updater's `RISKWATCH_REF` wins) |
| `RISKWATCH_GITHUB_TOKEN` | *(none)* | Optional, for a private fork or more than 60 checks an hour |
| `RISKWATCH_TRUSTED_PROXIES` | loopback and private networks | Comma-separated IPs/CIDRs of reverse proxies or tunnels (cloudflared, Caddy) whose `CF-Connecting-IP`, `X-Forwarded-For` and `X-Forwarded-Proto` headers are believed. Used for sign-in rate limits, the dashboard and secure cookies. `none` trusts nobody; `cloudflare` adds Cloudflare's published ranges (only when Cloudflare proxies straight to this server; a Cloudflare Tunnel connects from loopback and is already covered) |

## Providers and channels

1. **Providers** → *Add provider*: an Xtream Codes account (server, username, password), an M3U URL, or an uploaded M3U file. Set the max connections your plan allows and how often to refresh.
2. Each refresh is diffed (added, removed, changed) and listed under *History*. A failed, empty or suspiciously small response (under 10% of the previous list) never wipes your streams: the last known good list is kept, and you can accept a real shrink with *Accept anyway*.
3. **Sync rules** build channels from provider streams: match on group and name (case-insensitive regex), optionally clean up names (e.g. drop `US: ` prefixes and `HD` tags), choose a group and a starting number, and preview the result before saving. Rules run after every refresh. They only add, so your renames, numbers, removed streams and deleted channels survive. Merging same-named streams into one channel is opt-in; by default channels keep the provider's own names.
4. **Channels**: groups, numbering, logos, enable/disable, bulk move/renumber/delete, and several streams per channel (from any provider) in failover order. The provider's raw stream name is always shown next to each stream.
5. **Search** (sidebar box or the Search page) finds channels and provider streams by any words in any order, ignoring punctuation: `raptors hornets` finds `NBA 01: Raptors vs Hornets 7:00 PM ET`.

## TV guide

1. **Guide sources** → *Add guide*: an XMLTV URL (plain or `.gz`), an uploaded XMLTV file, or an Xtream provider's own guide (its `xmltv.php`, using the credentials you already stored). Imports stream the file, so a 200 MB guide uses about as little memory as a small one. Riskwatch keeps listings from 12 hours ago to 14 days ahead.
2. Like playlists, a guide that fails to download, isn't XMLTV, has no listings or shrinks by more than 90% never replaces the last good one (*Accept anyway* takes a real shrink). Each import is listed under *History*.
3. **Guide matching** shows how every channel gets its guide. Riskwatch matches automatically by tvg-id (the channel's, then its streams'), then by name, ignoring things like `US:` prefixes and `HD`/`FHD`/`4K` tags. Numbers must agree, so *Sky Sports 1* never matches *Sky Sports 2* and *Channel 4 +1* never matches *Channel 4*. Each match has a confidence score; anything below the threshold (75% by default, under *Settings*) is left unmatched for you, and *Needs review* lists matches under 90%.
4. Open a channel to see ranked suggestions with the reason for each, search every guide channel, or choose *Placeholder* or *No guide*. Your choices are never changed by re-matching. A per-channel *shift* handles +1 channels and feeds that run at a different time.
5. Channels without guide data get **placeholder blocks** named after the channel (on by default, block length configurable), so clients never show an empty row.
6. **Guide** is a grid in your time zone with a now-line, live and new tags, and programme details. Selecting a programme only shows its details: Riskwatch has no DVR and never asks to record.

## Accounts, apps and streaming

1. **First run** asks you to create the admin account. Sign in with it from then on; sessions last 30 days from last use.
2. **Users** (admins): add people as *viewer* (guide, search and their own client URLs) or *admin* (everything). Set how many streams each may watch at once. Disabling a user or resetting their password signs them out and stops their streams. The last admin can't be removed or demoted.
3. **Your account** shows your client URLs: an **M3U playlist**, an **XMLTV guide**, an **HDHomeRun tuner** address for Plex, Jellyfin, Emby or Channels, and **Xtream Codes** login details (server, your username, and a generated password that is *not* your sign-in password). Every URL carries your private token; *Revoke and regenerate* invalidates all of them at once (admins can do this for anyone). You can also create **API keys** for scripts (`Authorization: Bearer rwk_…`).
4. **Streaming**: every client is served through Riskwatch's proxy. Viewers of the same channel share one connection to the provider. If a stream fails or stalls, Riskwatch moves to the channel's next stream (possibly from another provider). Each provider's *max connections* is respected; a connection left idle by someone who just stopped watching is handed over to the next channel rather than blocking it. HLS (`.m3u8`) sources are passed through as MPEG-TS; encrypted or fMP4 HLS isn't supported yet.
5. **Watch in the browser**: the **▶ Watch** button (on the Guide, Search and Channels pages, or a channel's name in the Guide) plays the channel live in a floating window over the page you're on. It keeps playing while you move between pages; drag it by its title bar, make it smaller or larger, minimise it to a bar at the bottom, or go fullscreen. The pop-out button opens it on its own page in a new tab (with what's on now and next). It goes through the same proxy, so failover, provider limits and the user's stream limit apply, and it shows on the dashboard as *web player*. The red ✕ (or leaving the pop-out page) stops the stream. No FFmpeg is needed: the browser remuxes the MPEG-TS itself ([mpegts.js](https://github.com/xqq/mpegts.js)). It plays H.264 or H.265 video with AAC, MP3 or Opus audio (H.265 and AC-3 only where the browser supports them); MPEG-2 video can't play in browsers, so for those channels use **Open in external player**, which opens VLC, IINA, mpv or similar. There is no DVR and nothing ever asks to record.
6. **Cast to a TV**: the player's **Cast** button opens one menu: your **TVs** (Chromecasts and Google TVs Riskwatch knows: the server tells the TV to play, so any phone or browser can cast, iPhone and Brave included), **AirPlay** in Safari (Apple's picker opens on the first tap) and Chrome's own cast menu (HTTPS only). At home Riskwatch finds the TVs on the network your device is on (admins can also add one by IP address). Away from home (a friend's wifi), AirPlay and Chrome's cast menu still work through your public address, which then needs the `/cast/*` bypass in Cloudflare Access. One game is cast at a time (the focused tile in multiview). The TV fetches the game from Riskwatch itself through a private link that stops working when you stop casting, when the TV stops playing for 45 seconds, or when you revoke your URLs. Riskwatch cuts the shared stream into HLS for it (no FFmpeg needed), so casting a game you're watching uses no extra provider connection, and casting another one is checked against the provider's limit first. The browser stops playing while the TV plays, and the cast keeps going after you close the player (a bar at the bottom stops it). Notes: the TV must reach the link, so set `RISKWATCH_CAST_URL` to the server's LAN address if you browse via `localhost` or a public address behind Cloudflare Access; if the TV shows nothing or plays silent, pick a converted stream under *Stream* on the cast panel (needs the FFmpeg image).
7. **TV apps**: a Roku app (Live now, Up next, My teams, channels; failover and limits as above) installs from *Account → TV apps* onto a Roku in developer mode, an Android TV app for Google TV and Fire TV installs with the Downloader app from `<server>/tv/android.apk`, and an Apple TV app installs from Xcode on a Mac (`tv/apple`). All sign in with a code you approve on the website, so no password is typed on the TV. See the setup guide for [Roku](docs/setup.md#riskwatch-on-your-roku), [Android TV](docs/setup.md#riskwatch-on-google-tv-android-tv-and-fire-tv) and [Apple TV](docs/setup.md#riskwatch-on-apple-tv).
8. **On your phone**: Riskwatch installs as a home-screen app. On iPhone or iPad open it in Safari, tap *Share → Add to Home Screen*, and open it from its icon (Android: Chrome's *Install app*). It runs full screen with its own icon, and on iPhone and iPad the player uses Safari's own video player: picture in picture, AirPlay from its controls and lock-screen controls. That player gets the same HLS cut that casting uses (no FFmpeg), from the same shared connection; multiview tiles keep the in-page player. Updates arrive with the server, nothing to reinstall. Push notifications work in the installed app (iOS 16.4 or later): see Notifications below.
9. **Stream health**: the proxy keeps a reliability score (0–100) for every provider stream from how it actually plays: failed starts, stalls, drops, reconnects and time to the first byte. Recent days count most (problems fade with a 3-day half-life), so a fixed stream climbs back. By default each channel tries its **most reliable streams first**; streams within 10 points of each other keep your listed order, and a stream with no history counts as 75. In the channel editor every stream shows its score, what went wrong and where a new viewer tries it (*Tried #1*); **Pin** a stream to always try it first, or set *Failover order* to *As listed*. Pins don't count as an edit of an automatic channel's streams. **Admin → Stream health** lists every stream that has played, least reliable first, with *Reset* to forget one's history. Scores are written once a minute, so they cost nothing per viewer.
10. **Wrong-game detection**: providers reuse numbered event slots and sometimes play another game than a stream's label says, which plays fine and so never hurts its health score. While a game is on, Riskwatch reads each of its event channel's streams' **closed captions** (CEA-608/708, in pure Go, no FFmpeg) for up to 90 seconds about every 20 minutes and compares the team, city and player names it hears (players come from ESPN rosters) with the game the stream is labelled with and every other game on at the time. A stream that names another game and not its own is marked **wrong game**: failover tries it last until a recheck passes, the channel editor shows *wrong game* with what it seems to show, the **Fix** page lists it with *Check again*, *Link to that game* and *It's the right game*, and the notification topic *Stream shows a different game than its label* can alert you. Streams without captions (many international and streaming-service feeds) stay *unknown*, never *wrong*. A stream someone is already watching is read for free; otherwise a check opens the stream only on a **free** provider connection, one per provider at a time, and gives it up the moment a viewer needs it. **Admin → Stream health** has the switches (checks on/off, and whether checks may open streams themselves) and the latest checks. Only the matched names are kept, never caption text.
11. **Stream quality**: every stream is labelled with its picture, like **1080p60**, **720p30** or **1080i**, plus its codec, bitrate and audio (AAC, AC-3, ...). The proxy reads it from the stream's own headers in the first seconds of every connection (pure Go, no FFmpeg, nothing extra downloaded), and streams nobody has played are measured in the background on a **free** provider connection, one per provider at a time, under the same switch that lets wrong-game checks open streams (remeasured weekly, daily for event channels' slots). In *Most reliable first* order, streams in the same 10-point reliability band are tried **best picture first** (2160 > 1440 > 1080 > 720 > SD, 60 fps above 30 at the same size; 1080i counts as 1080p30; unmeasured counts as 720p30), so a reliable 1080p60 backup goes ahead of a 720p main feed but never ahead of a clearly more reliable stream. Pins and *As listed* still win. Labels show in the channel editor and on **Admin → Stream health**.
12. **Provider waiting screens**: a feed that isn't live yet often loops the provider's still "waiting for the live signal" picture, which plays smoothly and looks healthy. The proxy reads each connection's video as it relays it (frame sizes and keyframe bytes, pure Go): a picture it has learned, or one that stays still for 30 seconds, sends the channel to its next stream, and the first one is looked at again every 3 minutes (if every stream shows one, it stays put). Pictures are learned when the same keyframe shows on two streams minutes apart, or when three streams share a still picture's size, frame rate and bitrate; admins can mark one from the player (*Waiting screen?*). Waiting streams go last in failover, RedZone skips their games, Live Events shows *Waiting for signal*, and on-air event channels' waiting streams are rechecked every 5 minutes on a free connection.
11. **Dashboard** (admins) shows who is watching what, through which app and from where, each provider's connections in use, and recent activity: streams starting and stopping, failovers, limits being hit, playlist and guide refresh results, failed sign-ins. You can disconnect a viewer from there. The same events can be sent as notifications (below).

## Transcoding presets (optional)

Streams are passed through untouched by default. With the FFmpeg image, these presets are available:

| Preset | What it does | CPU |
| --- | --- | --- |
| `remux` | Rebuilds the MPEG-TS and its timestamps without re-encoding. Fixes some stutter or apps that reject a provider's stream | almost none |
| `audio-aac` | Keeps the video, converts AC-3/E-AC-3/MP2 audio to stereo AAC | light |
| `browser` | H.264 + AAC up to 1080p (deinterlaced): plays in every browser, for MPEG-2 or H.265 channels | ~1 core |
| `h264-720p`, `h264-480p` | Smaller H.264 + AAC for remote or mobile viewing | ~1 core |

- **Browser player:** when the browser can't decode a channel (MPEG-2 video, AC-3 audio), the player switches to the cheapest preset that fixes it (`audio-aac` if only the audio is the problem, else `browser`). A *Stream* menu under the player lets you pick a preset yourself.
- **Apps:** add `?preset=<name>` to your playlist URL (M3U `…/playlist.m3u?preset=h264-720p` or Xtream `get.php?…&preset=…`), and every stream in it uses that preset. **System → Transcoding** sets a default preset for all apps (M3U, Xtream, HDHomeRun); `?preset=original` opts a playlist out.
- One FFmpeg runs per channel and preset, shared by everyone watching it, and it reads from the same shared upstream connection as the original stream, so transcoding never uses an extra provider connection. **Max channels converting at once** (default 2) protects small servers; a converted channel nobody is watching gives its slot up. FFmpeg only ever sees the stream on its standard input, never a provider URL.

## Notifications

Admins add destinations under **Notifications**: this device's **push notifications** (*Notify this device*, in a browser or the home-screen app), a Discord webhook, an ntfy topic (ntfy.sh or your own server, optional access token), a Gotify application, or any URL that accepts a JSON POST (optionally signed with `X-Riskwatch-Signature: sha256=<HMAC>`). URLs and tokens are encrypted with `RISKWATCH_SECRET_KEY` and never shown again.

Each destination picks what it gets: streams started (who, which channel, which app, from where), stopped, failovers and channels that couldn't play; user and provider limit hits; M3U/Xtream, EPG and sports schedule syncs (success and failure separately); failed and blocked sign-ins; new users; and sports: a followed game or session starting in 15 minutes (with where to watch it), a followed game that nothing carries, event streams automatic channels couldn't match (many at once arrive as one summary), and automatic channels created or removed. **Send test** checks a destination right away. Every user can also have game reminders pushed to their own phone: *Notify this device* under **My teams → Game reminders** (or *Profile and apps* in the installed app). Push uses the standard Web Push protocol with encrypted payloads and a key derived from `RISKWATCH_SECRET_KEY` (so it needs it set, and changing the key means turning notifications on again); a device that turns notifications off is disabled automatically. To avoid spam, the same alert (e.g. the same person starting the same channel) is sent once per dedup window (default 10 minutes), and each destination gets at most *N* a minute (default 10); anything over that is summarised in one message instead of dropped silently.

**Account security.** Click your name at the bottom left for *Profile and apps*, *Security* (two-factor sign-in with an authenticator app and 10 one-time recovery codes, password, signed-in devices with sign-out) and *Activity* (devices and addresses, watch history, sign-in history). Admins get Admin → Security: an option to require two-factor sign-in for admins, blocked addresses, and everyone's sign-in log and streaming log (kept 90 days), plus a Security and activity view per user on Users. Notification topics under *Security* alert on sign-ins from a new device and on an account streaming from 3 or more places at once. Two-factor secrets are sealed with `RISKWATCH_SECRET_KEY`, so two-factor sign-in needs it set.

**Security notes.** Passwords are stored as PBKDF2-SHA256 hashes; session cookies are HttpOnly and SameSite=Lax (and Secure over HTTPS); signed-in writes from another site are refused. After 10 failed sign-ins or two-factor codes from one IP in 15 minutes, that IP is blocked for 15 minutes, then 1 hour, then 1 day for repeat offenders within a week (blocks survive restarts; Admin → Security lists and lifts them). 20 failures for one username pause it, except from IPs where that user signed in within 30 days. Output tokens never appear in logs. Behind Cloudflare Access or another proxy, keep `RISKWATCH_TRUSTED_PROXIES` covering only that proxy so client IPs can't be spoofed. Clients such as Plex can't pass Cloudflare Access's login, so give their URLs a bypass rule (they carry their own token) or point them at the LAN address.

### Client URLs

| URL | For |
| --- | --- |
| `/o/<token>/playlist.m3u` | M3U playlist (advertises the guide as `url-tvg`) |
| `/o/<token>/guide.xml` (or `.xml.gz`) | XMLTV guide, 2 hours back to 7 days ahead |
| `/o/<token>/hdhr` | HDHomeRun tuner (`discover.json`, `lineup.json`, `auto/v<number>`) |
| `/o/<token>/stream/<channel id>.ts` | One channel's stream |
| `/o/<token>/sports.ics` | Calendar feed of the games and sessions you follow (`?scope=all` for every league, `?league_id=` for one) |
| `/player_api.php`, `/get.php`, `/xmltv.php`, `/live/<user>/<token>/<id>.ts` | Xtream Codes API (live TV only) |

## Sports schedules

1. **Sports leagues** (admins) → *Add league*. Pick a source:
   - **ESPN**: major US leagues, top soccer leagues, F1, IndyCar, NASCAR, PGA, UFC. Choose from the list or type any ESPN `<sport>/<league>` slug (e.g. `soccer/ned.1`). No key needed.
   - **TheSportsDB**: thousands of leagues, including F2 and MotoGP, by numeric league id (e.g. `4486` for Formula 2). Set `RISKWATCH_THESPORTSDB_API_KEY` for full seasons; the free key returns only a handful of events.
   - **My provider's event streams**: reads events from the names of your provider's event streams, such as `(F1TV 13) | 0001 Sample GP F1 Race (2026 12 06 08:00:00)` or `NBA 01: Hawks vs Owls 7:00 PM ET`. Pick the streams with a group or name filter (regex) and set the time zone their embedded times are in (US Eastern by default). Streams for the same session or game (main feed, driver trackers, other broadcasters) become one event with all its streams and their feed labels. Empty slots (`2098` dates, bare `F1 01:` names) and 24/7 channels without a time are skipped. *Check what Riskwatch reads* shows how any names, or the league's own streams, are parsed.
2. Riskwatch keeps the window you choose (by default 1 day back to 7 days ahead) and refreshes every hour; provider leagues also refresh after each provider refresh. Motorsport is stored per session: practice 1–3, sprint qualifying, sprint, qualifying, race (and pre/post-race shows from provider names), grouped by race weekend. Team games keep home and away teams; ESPN leagues also load their full team list.
3. Like playlists and guides, a source that suddenly lists nothing never wipes the known schedule (*Accept anyway* takes it). Events that drop out of a good refresh are marked removed and come back if the source lists them again. Each refresh is listed under *History* and shows on the dashboard.
4. **Sports schedule** (everyone) lists upcoming games and sessions by day in your time zone, with search (teams, races, leagues) and a league filter. Provider-league events show the streams they came from.

## Automatic channels

1. **Automatic channels** (admins) → *Add source*. Pick a provider and tick its groups (each shows its stream count), or type a pattern to also catch groups added later; skip groups and stream names the same way. For each source choose what it may build: **event channels** (one per game or session), **regular channels** (24/7 channels), and whether alternate feeds (driver cams, onboard, trackers) get their own channel. Off by default: they are listed on the event and playable from the Sports schedule instead. *Preview* shows what every stream would become (empty slot, event feed, alternate feed, camera, regular channel) before anything changes.
2. Every minute, and after provider, guide and schedule refreshes, Riskwatch:
   - skips empty slots (`2098` dates, bare `F1 01:` names);
   - matches event streams to scheduled games and sessions (teams, race weekend + session, start time) and creates one **event channel** per event, named from the schedule (e.g. `F1: Sample Grand Prix - Race`, `NBA: Away @ Home`), with every matching stream from every provider grouped as backups. Stale or wrong names in provider streams are corrected from schedule data and, failing that, from what the stream's guide says is on;
   - lists event channels in M3U/XMLTV/Xtream/HDHomeRun outputs only from 3 hours before the start until 1 hour after the end (tune under *Settings*), with a guide that shows "Starting soon", the event, then "Ended";
   - creates **regular channels** named, logoed and guided from the XMLTV match (else from the cleaned provider name, without country prefixes and quality tags), merging the same channel from several providers into one with backups. Copies of a channel in groups the source doesn't pick (same guide id, or the same name once `UK:` and `HD` are dropped) are added as backups after the source's own streams; the channel editor shows each stream's provider and group;
   - treats a team's own channel (`US NFL Sample Hawks`) as a backup feed of that team's next game, shown only around game time, rather than a 24/7 channel that mostly shows a "waiting for signal" slate;
   - lists driver cams, onboards, driver info streams (`Driver | Team | ABC`) and other broadcasters on their session rather than making channels of them (unless the source turns that on).
3. Anything you edit on an automatic channel (name, number, group, logo, tvg-id, streams) stays as you set it; *Let Riskwatch manage again* in the channel editor hands it back. Deleting an automatic channel stops it from coming back (restore it under *Ignored*). When a source stops producing a channel (you changed its filters, or the streams went), the channel is removed, unless you edited it or its source or provider is only switched off. Sync rules still work for everything automatic channels don't claim.
4. **Fix** lists what Riskwatch couldn't sort out: event streams with no matching event, weak matches, and regular channels with no guide. Pick the right event (suggestions are ranked), search for one, mark the stream as not an event, or dismiss. *Link all suggested* links every problem whose best suggestion is good enough in one go; *Re-check now* matches everything again. New problems raise an alert (see Notifications).

## Live Events, My teams and calendar

1. **Live Events** (the home page, everyone) shows what's **live now** and **starting soon** as cards, then the rest of today and tomorrow. Each event says where to watch it: its automatic event channel, any channel whose guide shows the game (e.g. `FOX Sports: NFL Football: Bears at Lions`) and the provider feeds. *Watch* opens the floating player. Switch between *All sports* and *My teams*.
2. Click any game or session for its window: teams, time, venue, where to watch, every feed, and for motorsport the **driver cams, onboards and trackers** plus the whole race weekend (practice to race) with what's live and what's ended.
3. **My teams**: follow teams or whole series (F1, a golf tour). They come first, filter the schedule, calendar and search, and make up your calendar feed. Each user has their own.
4. **Spoiler-free** is on by default: ended games say only "Ended", live games only "Live", and scores stay hidden until you click *Show score* on one game. Turn it off on Live Events, My teams or your account page.
5. **Calendar**: a month of games and sessions with a day agenda. *Add to my calendar* gives a private iCal address for Google, Apple or Outlook calendar (it follows your teams and your spoiler-free setting).
6. **Game reminders** (My teams → *Game reminders*): a ping a few minutes before your teams play, e.g. "Lions kick off in 15 minutes", with a link that opens the game in the player once its automatic event channel exists. Each user picks how early (default 15 minutes), teams and/or whole leagues, and quiet hours, and sends them to their own Discord webhook, ntfy topic, Gotify app or webhook, or to a shared destination an admin opened to the *Game reminders* topic. Each game is reminded once (restarts, small time changes and the same game from two sources don't repeat it; a game postponed by hours is reminded again), and reminders never contain scores. Set `RISKWATCH_BASE_URL` so links use your public address; otherwise the address you saved the settings from is used.
7. **Search** (sidebar box, `/` or Ctrl+K) now finds games and sessions too, live and upcoming first: `lions bears`, `f1 quali`, `fp2`, `abu dhabi gp`.

## RedZone channels

**Watch → RedZone** (admins create them, everyone can watch): a RedZone channel cuts to whichever game in progress is most exciting right now. Make one per league (*NFL RedZone*, *NHL RedZone*) or one for everything you follow.

1. **What counts as exciting**: how close the score is for the time left (a one-score game late in the 4th, a one-goal game in the 3rd), overtime, and moments from ESPN's live game state: the **red zone** (more when the team with the ball is trailing), the two-minute drill, clutch time in basketball, **runners in scoring position** late in baseball, and power plays when ESPN reports them. Halftime and intermissions count for little, so it cuts away. Games of teams you follow get a small boost. Leagues from TheSportsDB have no live state, so their games are rated from the score and the time since the start.
2. **No flip-flopping**: a game stays on for at least 2 minutes (settable) and only gives way to one that is clearly more exciting; a much bigger moment can cut in after 30 seconds; a game in the red zone keeps the screen until the drive is over. *Lock* keeps a channel on one game until it ends.
3. **It's a real channel**: it has a number and is in the M3U playlist, the XMLTV guide (one programme per stretch of games), the Xtream API and the **HDHomeRun tuner for Plex, Jellyfin and Channels**, and it is the first row in the Roku, Android TV and Apple TV apps.
4. **Clean cuts**: the channel plays the chosen game's automatic event channel and joins the cuts into one continuous stream (its own PIDs, continuity counters and timestamps that keep moving forward), so players don't restart or lose sync. With a free provider connection the next game is opened while the current one still plays and the cut happens at its first keyframe; at your provider's connection limit the current game is closed first, which leaves a short gap. Live game states are fetched every 20 seconds, only while someone watches.
5. Only games with an automatic event channel can be shown; a channel's *Automatic channel sources* option limits it to the event channels of chosen sources.

## API

Everything the UI does goes through a REST API under `/api/v1`, described in [`api/openapi.yaml`](api/openapi.yaml) (OpenAPI 3.1). Signed in, open **Admin → API docs** (`/api-docs`) to browse every endpoint with its parameters and response fields, or fetch `/api/v1/openapi.json` for your own tools. Authenticate with an API key from your account page (`Authorization: Bearer rwk_…` or `X-Api-Key`); a key acts as you, so viewers can read channels, the guide, sports and search, and everything else needs an admin. Errors look like `{"error":{"code":"…","message":"…"}}`. `GET /healthz` is the unauthenticated liveness check the Docker `HEALTHCHECK` uses.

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
| **M3** ✅ | Outputs (M3U, XMLTV, Xtream Codes API, HDHomeRun), shared-connection stream proxy with failover, users and API keys, dashboard |
| **Player** ✅ | Built-in browser player (live only, no FFmpeg), Watch buttons across the UI |
| **Redesign** ✅ | Black and dark red theme, sidebar sections, centred editor windows, floating player that keeps playing across pages |
| **M4** ✅ | Sports data: ESPN, TheSportsDB and provider-derived schedules (teams, games, motorsport sessions) |
| **M5** ✅ | Event matcher, event channels, automatic regular channels, stale-name correction, Fix screen |
| **M6** ✅ | Sports UI: Live Events, My Teams, Where to watch, spoiler-free scores, racing and golf sessions, calendar and iCal, sports search |
| **M7** ✅ | Alerts (Discord, ntfy, Gotify, webhooks, sports alerts), transcoding presets and FFmpeg image, setup guide, in-app API docs |

After v1: multiview (2–4 streams at once in the browser) and stream reliability scores (done: see *Stream health* above).

## Acknowledgements

Riskwatch is inspired by the ideas behind Dispatcharr, Jellyfin, Sportarr and Teamarr. It is an independent MIT-licensed implementation and contains no code from those projects.

## License

[MIT](LICENSE)
