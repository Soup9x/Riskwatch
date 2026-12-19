# Riskwatch for Apple TV

A tvOS app (SwiftUI, Apple's own player) with the same screens as the Roku
and Android TV apps: server address → pairing code → home rows (RedZone,
Live now, Up next, Later today, Tomorrow, My teams, Channels) → ways to
watch → player. It plays through `POST /api/v1/cast {client: "tv"}` (HLS
from Riskwatch's segmenter), so the Apple TV never contacts your provider.

There is no App Store or TestFlight build: you install it from Xcode on a Mac.

## Install from a Mac

1. Install **Xcode** from the Mac App Store (free). Use a current version: its
   tvOS SDK must be at least the Apple TV's tvOS version.
2. Get this repository (`git clone https://github.com/Soup9x/Riskwatch`, or
   *Code → Download ZIP* on GitHub) and open `tv/apple/Riskwatch.xcodeproj`.
3. **Xcode → Settings → Accounts**: add your Apple ID. A free Apple ID works.
4. Click the **Riskwatch** project, the **Riskwatch** target, then **Signing &
   Capabilities**, and pick your team (*Your Name (Personal Team)*). If Xcode
   says the bundle identifier isn't available, change `app.riskwatch.tv` to
   something of your own, such as `app.riskwatch.tv.nolan`.
5. Pair the Apple TV with Xcode (Mac and Apple TV on the same network): on
   the Apple TV open **Settings → Remotes and Devices → Remote App and
   Devices**; in Xcode open **Window → Devices and Simulators**, select the
   Apple TV and press **Pair**, then type the code the TV shows.
6. Choose the Apple TV as the run destination at the top of the Xcode
   window and press **Run** (⌘R). If the Apple TV asks you to turn on
   Developer Mode or to trust the developer, accept.
7. On the TV, type the server address (the local address, for example
   `192.168.1.20:9191`), then enter the code it shows in Riskwatch under
   **Account → Profile and apps → TV apps** (or scan the QR code with your
   phone).

**How long it lasts:** with a free Apple ID, Apple lets the app run for 7
days; after that, connect again and press Run (the sign-in is kept). With a
paid Apple Developer account ($99 a year) an install lasts a year.

**Updating:** pull the newest code (or download the ZIP again) and press Run.

No Apple TV at hand? Choose an *Apple TV* simulator as the destination
instead; it plays from your server the same way.

## Using it

- **Home**: tiles for games something carries, and your channels. The top
  row has Refresh, Change server and Sign out. It refreshes every 2 minutes.
- **Select** a game to choose a channel or feed (one choice plays at once).
- **Back/Menu** leaves the player; the server frees the connection at once.
- Scores show only if you turned spoiler-free off.
- Each paired TV is listed under *API keys* as `TV: <name>`; revoke it there
  to sign the Apple TV out.

## Development

- `Riskwatch/Rows.swift` builds the home rows (mirrors the Android app's
  `Rows.kt`); `Models.swift` is the API JSON; `Api.swift` the HTTP client.
  `swift test` runs their tests on a Mac or Linux (the package only compiles
  those three files).
- `node tools/brand/render.mjs` (from the repository root) redraws the app icon layers and top shelf images with every other brand image.
- CI (`.github/workflows/apple-tv.yml`, macOS runner) runs the tests and
  builds the app unsigned for the simulator and for devices.
