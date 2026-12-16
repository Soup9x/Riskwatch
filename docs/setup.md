# Setting up Riskwatch

This guide takes a fresh server to a working sports-first channel list in your IPTV apps. Each step links to the part of the README with more detail. Riskwatch manages streams you are already entitled to; it doesn't include or recommend any provider.

## 1. Install

On Ubuntu 22.04 or newer:

```sh
curl -fsSL https://raw.githubusercontent.com/Soup9x/Riskwatch/main/deploy/install.sh | sudo bash
```

This installs Docker if needed, puts Riskwatch in `/opt/riskwatch`, generates `RISKWATCH_SECRET_KEY` in `/opt/riskwatch/.env` and starts it on port 9191. Add `RISKWATCH_FFMPEG=1` (`… | sudo RISKWATCH_FFMPEG=1 bash`) if you want transcoding presets, for example to play MPEG-2 channels in the browser.

**Back up `/opt/riskwatch/.env`.** Without that key, stored provider passwords and URLs can't be read.

Other systems: see [Manual Docker setup](../README.md#manual-docker-setup).

## 2. Create the admin account

Open `http://<server>:9191`. The first visit asks for an admin username and password. Do this right away: until an admin exists, anyone who can reach the server could claim it.

## 3. Add your provider

**Sources → Providers → Add provider.** Choose Xtream Codes (server, username, password), an M3U URL or an uploaded M3U file. Set **max connections** to what your plan allows, so Riskwatch never opens more. The first refresh runs straight away; its result and a diff of what changed are under *History*.

## 4. Add a TV guide

**Sources → Guide sources → Add guide.** For an Xtream provider, *Provider guide* reuses its credentials. Otherwise add an XMLTV URL (plain or `.gz`) or upload a file. Large guides are fine.

## 5. Add sports schedules

**Sources → Sports leagues → Add league.** Pick from the built-in list (NFL, NBA, NHL, MLB, Premier League, F1, …) or type an ESPN slug or TheSportsDB league id (`4486` is Formula 2). If your provider has event streams with times in their names (`… F1 Race (2026 12 06 08:00:00)`), you can also add **My provider's event streams** as a league and check how names are read with *Check what Riskwatch reads*.

For full TheSportsDB seasons, set `RISKWATCH_THESPORTSDB_API_KEY` in `.env` and run the install script again.

## 6. Let Riskwatch build your channels

**Channels → Automatic channels → Add source.** Pick the provider, then tick the groups to manage (each shows its stream count). Use *Skip groups* and *Skip stream names* for anything to leave out (replays, radio). Choose what the source may build:

- **Event channels**: one channel per game or session, named from the schedule (`NBA: Hawks @ Owls`, `F1: Sample Grand Prix - Qualifying`), with every provider's feed of it as backups. They appear in your apps from 3 hours before the start until an hour after the end.
- **Regular channels**: 24/7 channels named, logoed and guided from your XMLTV guide, the same channel from several providers merged into one with backups (copies in other groups of the same provider are added as backups too).
- **Alternate feeds as channels**: off by default. Driver cams, onboards, trackers and other broadcasters are then listed on the event and played from Live Events or the event window instead of cluttering your channel list.

Press **Preview** before saving: it shows what every stream would become. After saving, Riskwatch keeps the channels up to date every minute. Anything you edit by hand stays as you set it; channels a source stops producing are removed.

Check **Channels → Fix** now and then: it lists event streams it couldn't match, weak matches and channels without guide data, with one-click fixes.

If you prefer hand-made channels, **Channels → Sync rules** builds them from groups and names instead, and **Channels → Channels** edits anything directly.

## 7. Connect your apps

**Your account** (click your name in the sidebar) shows your personal URLs:

| App | Use |
| --- | --- |
| TiviMate, IPTV Smarters, other IPTV players | *Xtream Codes* login (server, username, generated password), or the M3U and XMLTV URLs |
| Plex, Jellyfin, Emby, Channels DVR | The *HDHomeRun tuner* address, plus the XMLTV URL as the guide |
| VLC, mpv | The M3U URL |
| Google, Apple or Outlook calendar | *Add to my calendar* on the Calendar page |

Each URL carries your private token. *Revoke and regenerate* replaces all of them if one leaks. Riskwatch has no DVR and never asks to record.

## 8. Add people

**Admin → Users → Add user.** *Viewers* can watch, use the guide, search, follow teams and get their own app URLs; *admins* can change everything. Set how many streams each may watch at once.

## 9. Get notified

**Admin → Notifications → Add destination**: a Discord webhook, an ntfy topic, Gotify, or any webhook. Tick the topics it gets (who started watching what, failovers, limits, sync failures, failed sign-ins, followed games starting and where to watch them, games nobody carries, event streams Riskwatch couldn't name) and press *Send test*.

## 10. Follow your teams

**Watch → My teams**: follow teams or whole series. They come first on **Live Events**, filter the schedule and calendar, and drive the "starting soon" alerts. Spoiler-free mode (on by default) hides scores until you ask. Under **Game reminders**, add your own Discord webhook or ntfy topic, then *Set up* to get a ping before your teams play (how early, teams or whole leagues, quiet hours). Admins can share a destination with everyone by ticking its *Game reminders* topic on **Admin → Notifications**; each user then chooses it in their reminder settings.

## Running it behind a domain

Put Riskwatch behind a reverse proxy or tunnel (Caddy, nginx, Cloudflare Tunnel) and set `RISKWATCH_BASE_URL=https://tv.example.com` so app URLs use it. Keep `RISKWATCH_TRUSTED_PROXIES` limited to that proxy. With Cloudflare Access, apps such as Plex can't sign in through it: add a bypass rule for `/o/*`, `/live/*`, `/player_api.php`, `/get.php` and `/xmltv.php` (they carry their own token), or point apps at the LAN address.

## Updating and backups

- **Update:** `sudo /opt/riskwatch/deploy/install.sh`. Data and key are kept; the database upgrades itself on start.
- **Back up:** `.env`, plus the database in the `riskwatch-data` Docker volume:

  ```sh
  cd /opt/riskwatch && sudo docker compose stop
  sudo docker run --rm -v riskwatch_riskwatch-data:/data -v "$PWD":/backup alpine \
    tar czf /backup/riskwatch-data.tgz -C /data .
  sudo docker compose start
  ```

- **Restore:** stop it, extract the archive back into the volume the same way, keep the same `.env`, start it.

## Troubleshooting

- **A channel won't play in the browser:** MPEG-2 video and some audio need the FFmpeg image (the player then converts automatically), or use *Open in external player*.
- **"Provider connection limit reached":** someone is already using every connection your plan allows; the dashboard shows who.
- **Wrong or missing guide:** **Sources → Guide matching** shows why each channel got its guide; pick another or set *No guide*.
- **An event channel has the wrong name or no channel appeared:** see **Channels → Fix**, and **Automatic channels → Preview** for what each stream was read as.
- **Logs:** `sudo docker logs riskwatch`. Logs never contain passwords, tokens or provider URLs.
- **Developers:** every endpoint is on the in-app **API docs** page (Admin → API docs) and in [`api/openapi.yaml`](../api/openapi.yaml).
