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

### Riskwatch on your iPhone or iPad

Open Riskwatch in **Safari**, tap **Share** (the square with an arrow), then **Add to Home Screen**. Open it from its new icon: it runs full screen like an app, and games play in Safari's own player, with picture in picture, AirPlay and lock-screen controls. On Android, Chrome's menu has **Install app**.

To get game reminders as notifications (iOS 16.4 or later), open the installed app, go to **Watch → My teams → Game reminders**, tap **Notify this device** and allow notifications. Admins can do the same on **Admin → Notifications** to get alerts on their phone. Push needs `RISKWATCH_SECRET_KEY` set and Riskwatch opened over **HTTPS** (your domain or tunnel). Away from home the phone has to reach that address; updates arrive with the server, nothing to reinstall.

### Cast to your TV

Open a game in the player and press the **Cast** button. One menu lists:

- **Your TVs**: Chromecasts and Google TVs that Riskwatch knows. Pick one and the server tells the TV to play the game itself, so this works from any phone or browser (iPhone, Brave, plain `http://` included).
- **AirPlay** (Safari on iPhone, iPad or Mac): Apple's device picker opens straight away; once you choose the Apple TV the game moves there.
- **Chrome's cast menu** (Chrome on a computer or Android): Google's own casting, which only works on **HTTPS** pages.

**Finding your TVs.** When you open the Cast menu at home, Riskwatch checks the network your phone or computer is on for Chromecasts and Google TVs and lists them by name (Docker hides the TVs' own announcements, so it looks for them instead; with host networking, `network_mode: host`, it also hears them). A TV on another part of the network can be added once by an admin with *Add a TV by IP address* (the address is in the Google Home app: the TV → settings → *Device information*; give it a fixed address in your router).

**At someone else's house.** The TV list only shows TVs on your home network: your server can't reach anyone else's. On their wifi, cast from your phone instead: **AirPlay** from an iPhone to an Apple TV or AirPlay TV, or **Chrome's cast menu** from an Android phone to a Chromecast or Google TV (an iPhone can't reach a Chromecast by itself). Their TV then fetches the game from your Riskwatch over the internet, so Cloudflare Access needs the `/cast/*` bypass rule below; Riskwatch gives casts made from outside your network your public address even when `RISKWATCH_CAST_URL` is set.

The TV fetches the game straight from Riskwatch, so it needs to reach the server:

- If you open Riskwatch at `localhost`, or through a public address the TV can't use, set `RISKWATCH_CAST_URL=http://<server LAN address>:9191` in `/opt/riskwatch/.env` and re-run the installer (or `docker compose up -d`).
- Behind Cloudflare Access, add a bypass rule for `/cast/*` (the links carry their own token) or set `RISKWATCH_CAST_URL` to the LAN address.
- A cast to one of your TVs keeps playing when you close the player or lock your phone; a bar at the bottom (or the Cast menu) stops it, and stopping it stops the TV's player.

### Riskwatch on your Roku

Riskwatch has its own Roku app with Live now, Up next, later today, tomorrow, My teams and your channels, all playable with the remote. Roku only allows apps outside its store through **developer mode**, which you turn on once:

1. On the Roku remote press **Home ×3, Up ×2, Right, Left, Right, Left, Right**. Accept the terms and choose a developer password. The Roku restarts and shows its address (also under *Settings → Network → About*).
2. In Riskwatch open **Account → Profile and apps → TV apps → Install on a Roku**. Check *Address the TV uses* (use the server's local address, such as `http://192.168.1.20:9191`, if you normally open Riskwatch through Cloudflare Access), then enter the Roku's address and developer password and press **Install on Roku** (admins). Others can press *Download the Roku package* and upload the zip at `http://<roku address>` themselves.
3. Riskwatch starts on the TV and shows a code. Type it under **TV apps** (or open the address the TV shows on your phone). The TV is now signed in as you, without your password.

To update the app after updating Riskwatch, press **Install on Roku** again: it replaces the old copy and keeps the sign-in. A Roku holds one developer app at a time. Each paired TV is listed under *API keys* as `TV: <name>`; revoke it there to sign that TV out. On the Roku, ★ opens Refresh, Sign out and Change server. Scores show only if you turned spoiler-free off. Games play over HLS through Riskwatch, like casting, so the TV never contacts your provider.

### Riskwatch on Google TV, Android TV and Fire TV

The Android TV app shows the same rows as the Roku app and plays with the remote. It isn't in an app store; you install it with the free **Downloader** app:

1. Install **Downloader** (by AFTVnews) from the TV's app store.
2. Allow it to install apps. Fire TV: *Settings → My Fire TV → Developer options → Install unknown apps* (no *Developer options*? open *About* and press the device name 7 times). Google TV: *Settings → System → About*, press *Android TV OS build* 7 times, then *Apps → Security & restrictions → Unknown sources* → Downloader.
3. In Downloader, open `http://<your server>:9191/tv/android.apk` (the local address the TV reaches Riskwatch at) and choose **Install**.
4. Open Riskwatch on the TV, type the server address, and enter the code it shows under *Account → Profile and apps → TV apps*.

`/tv/android.apk` points at the newest build on GitHub (the `tv-android` release that CI publishes from `main`), so the TV needs internet access to download it. To update, open the same address in Downloader again and install over the old copy; the sign-in is kept. The top row of the home screen has Refresh, Change server and Sign out; Back leaves the player. Builds are signed with a shared debug key unless the repository has release-key secrets (`RISKWATCH_TV_KEYSTORE_B64`, `RISKWATCH_TV_KEYSTORE_PASSWORD`, `RISKWATCH_TV_KEY_ALIAS`, `RISKWATCH_TV_KEY_PASSWORD`); switching keys later means uninstalling once.

### Riskwatch on Apple TV

The Apple TV app shows the same rows as the Roku and Android TV apps and plays with Apple's own player. Apple has no sideloading, so it isn't downloaded from your server: you install it from **Xcode on a Mac** with your Apple ID. The steps are in [`tv/apple/README.md`](../tv/apple/README.md): open `tv/apple/Riskwatch.xcodeproj`, choose your Apple ID as the team, pair the Apple TV with Xcode and press **Run**. Then type the server address on the TV and enter the code it shows under *Account → Profile and apps → TV apps* (or scan its QR code with your phone).

With a free Apple ID Apple lets the app run for 7 days; connect the Mac and press Run again to renew it (the sign-in is kept). A paid Apple Developer account ($99 a year) makes an install last a year. Menu/Back leaves the player; Refresh, Change server and Sign out are at the top of the home screen.

## 8. Add people

**Admin → Users → Add user.** *Viewers* can watch, use the guide, search, follow teams and get their own app URLs; *admins* can change everything. Set how many streams each may watch at once.

Turn on two-factor sign-in under your name (bottom left) → Security, and keep the recovery codes somewhere safe. Admin → Security can require it for every admin.

## 9. Get notified

**Admin → Notifications → Add destination**: a Discord webhook, an ntfy topic, Gotify, or any webhook, or **Notify this device** for push notifications on the phone or browser you're using. Tick the topics it gets (who started watching what, failovers, limits, sync failures, failed sign-ins, followed games starting and where to watch them, games nobody carries, event streams Riskwatch couldn't name) and press *Send test*.

## 10. Follow your teams

**Watch → My teams**: follow teams or whole series. They come first on **Live Events**, filter the schedule and calendar, and drive the "starting soon" alerts. Spoiler-free mode (on by default) hides scores until you ask. Under **Game reminders**, tap *Notify this device* (in the iPhone or iPad home-screen app, or any browser), or add your own Discord webhook or ntfy topic, then *Set up* to get a ping before your teams play (how early, teams or whole leagues, quiet hours). Admins can share a destination with everyone by ticking its *Game reminders* topic on **Admin → Notifications**; each user then chooses it in their reminder settings.

### Picture quality

Each stream gets a label like *1080p60*, *720p30* or *1080i* in the channel editor and on **Admin → Stream health**. Streams are measured as they play, and ones nobody has watched are measured in the background on a free provider connection (turn that off with *Open a stream on a free provider connection* on Stream health). When two streams of a channel are about as reliable, the one with the better picture is tried first.

### Provider waiting screens

Before a game, and sometimes during it, providers loop a still "Channel temporarily unavailable, waiting for the live signal" picture on a feed. Riskwatch spots these pictures in the video it relays (no FFmpeg) and moves the channel to its next stream, looking at the first one again every 3 minutes. If every stream of the channel shows one, it stays on one, since that is where the game will start. Live Events marks those games *Waiting for signal*, RedZone skips them, and failover tries those streams last. It learns a picture once the same one shows up on two streams a few minutes apart, or when a picture stays still for 30 seconds. To teach it one sooner, an admin clicks *Waiting screen?* under the player; **Admin → Stream health → Waiting screens** lists what it has learned, with *Not a waiting screen* to undo a mistake.

### RedZone channels

**Watch → RedZone → New RedZone channel**: name it, give it a number and tick its leagues (for example only NFL, or only NHL). It cuts to whichever game is most exciting right now: close scores late in the game, the red zone, overtime, runners in scoring position. It needs your automatic channels (step 6), since it plays their event channels. It shows up in Plex and Jellyfin through the HDHomeRun tuner after a channel rescan, in your M3U playlist and in the TV apps.

## Running it behind a domain

Put Riskwatch behind a reverse proxy or tunnel (Caddy, nginx, Cloudflare Tunnel) and set `RISKWATCH_BASE_URL=https://tv.example.com` so app URLs use it. Keep `RISKWATCH_TRUSTED_PROXIES` limited to that proxy. A Cloudflare Tunnel (cloudflared on the same machine or network) is covered by the default. If instead Cloudflare proxies to this server's public address, add `cloudflare` to the list (`RISKWATCH_TRUSTED_PROXIES=127.0.0.0/8,::1/128,cloudflare`), or every visitor's address looks like Cloudflare's and sign-in blocks hit everyone at once. Admin → Security shows the current list. With Cloudflare Access, apps such as Plex can't sign in through it: add a bypass rule for `/o/*`, `/live/*`, `/cast/*`, `/player_api.php`, `/get.php` and `/xmltv.php` (they carry their own token), or point apps at the LAN address.

## Watch on a Colony dashboard

[Colony](https://github.com/Soup9x/Colony)'s Riskwatch module has a player widget. It shows Riskwatch's own player page (`/embed/watch/<channel>`) in a frame, which Riskwatch refuses until you name the dashboard's address, exactly as the browser shows it:

1. Add `RISKWATCH_EMBED_ORIGINS=https://colony.example.com` to `/opt/riskwatch/.env` (several addresses: separate them with commas).
2. `cd /opt/riskwatch && sudo docker compose up -d` (or re-run the installer).

Each person watches with their own Riskwatch sign-in and stream limit, so sign in to Riskwatch once in the same browser. Browsers only pass that sign-in on when both addresses belong together: `colony.example.com` with `tv.example.com`, or the same IP address with two ports. An `https` dashboard also needs Riskwatch on `https`.

## Updating and backups

- **Update from the web UI:** **Admin → Updates** shows the running version and the latest commit on the branch the server follows (with dates), what's new since your build (merged pull requests, with a link to the full comparison on GitHub), **Check now**, an **Update now** button and a **History** tab (versions this server ran, updates and rollbacks). Checking works on its own: Riskwatch asks GitHub directly. Installing needs the one-time setup below. The update runs on the server, not in the container: it fetches the code, rebuilds the image (keeping your FFmpeg choice), backs up the database, restarts and waits for the health check. If the new version doesn't become healthy within 2 minutes, the previous image and the database backup are restored automatically. Streams drop for about a minute during the restart; the page reconnects by itself. The server checks for new code every 6 hours but never updates on its own.
- **Update from a shell:** `sudo /opt/riskwatch/deploy/install.sh` does the same. If the Updates page says no updater is installed, run this once (twice on a copy older than the Updates page, so the new script runs). `RISKWATCH_UPDATER=0` turns updates from the web UI off.
- **Automatic database backups:** every update keeps a copy in the data volume's `backups/` folder (the newest 10). `sudo docker exec riskwatch riskwatch backup` makes one by hand. To restore one: `cd /opt/riskwatch && sudo docker compose stop && sudo docker compose run --rm --no-deps riskwatch restore /data/backups/<file>.db && sudo docker compose start`.
- **Back up:** `.env`, plus the database in the `riskwatch-data` Docker volume:

  ```sh
  cd /opt/riskwatch && sudo docker compose stop
  sudo docker run --rm -v riskwatch_riskwatch-data:/data -v "$PWD":/backup alpine \
    tar czf /backup/riskwatch-data.tgz -C /data .
  sudo docker compose start
  ```

- **Restore:** stop it, extract the archive back into the volume the same way, keep the same `.env`, start it.

### How updates from the web UI work (and why it's safe)

A container can't rebuild itself, and giving Riskwatch the Docker socket would mean anyone who took over the app (a bug, a stolen admin password) would control the whole server: the Docker socket is root on the host. Riskwatch doesn't get it. Instead `install.sh` sets up:

- `/var/lib/riskwatch-updater/inbox`, the only host folder Riskwatch can write to. The Updates page drops an `update` or `check` file there.
- `riskwatch-updater.path`, a systemd unit that notices the file and runs `/usr/local/lib/riskwatch/updater.sh` as root, which runs `install.sh` for the branch set on the server (`RISKWATCH_REF` in `.env`).
- `/var/lib/riskwatch-updater/state`, mounted read-only, where the updater writes its progress and log for the page.
- `riskwatch-updater-check.timer`, which checks for new code every 6 hours.

The request carries no instructions: the updater reads only an id and a username from it, and moves it into a root-only folder before reading so it can't be swapped for a link. So the most a compromised Riskwatch could do is ask the server to rebuild the official code. You are trusting the repository's branch, as you already do when you run `install.sh`.

Useful commands: `systemctl status riskwatch-updater.path`, `journalctl -u riskwatch-updater`, `systemctl list-timers riskwatch-updater-check.timer`.

## Troubleshooting

- **A channel won't play in the browser:** MPEG-2 video and some audio need the FFmpeg image (the player then converts automatically), or use *Open in external player*.
- **"Provider connection limit reached":** someone is already using every connection your plan allows; the dashboard shows who.
- **Wrong or missing guide:** **Sources → Guide matching** shows why each channel got its guide; pick another or set *No guide*.
- **An event channel has the wrong name or no channel appeared:** see **Channels → Fix**, and **Automatic channels → Preview** for what each stream was read as.
- **Logs:** `sudo docker logs riskwatch`. Logs never contain passwords, tokens or provider URLs.
- **Developers:** every endpoint is on the in-app **API docs** page (Admin → API docs) and in [`api/openapi.yaml`](../api/openapi.yaml).
