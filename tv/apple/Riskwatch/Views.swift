import CoreImage.CIFilterBuiltins
import SwiftUI
import UIKit

// MARK: - Setup

/// Asks for the address Riskwatch answers at (remembered).
struct SetupView: View {
    @EnvironmentObject var store: Store
    @State private var text = ""
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 30) {
            Text("Riskwatch").font(.largeTitle.bold())
            Text("Server address: the address you open Riskwatch at in a browser, for example 192.168.1.20:9191 or https://riskwatch.example.com.")
                .foregroundStyle(Theme.muted)
            TextField("192.168.1.20:9191", text: $text)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .onSubmit(submit)
                .frame(width: 1000)
            HStack(spacing: 30) {
                Button("Continue", action: submit)
                if store.editingServer && !store.server.isEmpty {
                    Button("Cancel") { store.editingServer = false }
                }
            }
            if !error.isEmpty { Text(error).foregroundStyle(Theme.live) }
        }
        .padding(80)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .onAppear { if text.isEmpty { text = store.server } }
    }

    private func submit() {
        let url = baseURL(text)
        if url.isEmpty {
            error = "Type the address you open Riskwatch at, like 192.168.1.20:9191."
            return
        }
        if url != store.server { store.key = "" } // another server: pair again
        store.server = url
        store.editingServer = false
    }
}

// MARK: - Pair

/// Shows a code to approve on the website (Account → TV apps, or /pair), then polls for the API key.
struct PairView: View {
    @EnvironmentObject var store: Store
    @State private var code = ""
    @State private var pairURL = ""
    @State private var status = "Getting a code…"

    var body: some View {
        HStack(alignment: .top, spacing: 80) {
            VStack(alignment: .leading, spacing: 24) {
                Text("Sign in this Apple TV").font(.largeTitle.bold())
                Text("On your phone or computer, open").foregroundStyle(Theme.muted)
                Text(pairURL.components(separatedBy: "?code=").first.flatMap { $0.isEmpty ? nil : $0 } ?? "\(store.server)/pair")
                    .font(.title3)
                Text("signed in to Riskwatch, and enter this code:").foregroundStyle(Theme.muted)
                Text(code.isEmpty ? "…" : code).font(.system(size: 96, weight: .bold, design: .monospaced))
                Text(status).foregroundStyle(Theme.muted)
                Button("Change server (\(store.server))") { store.editingServer = true }
                    .padding(.top, 20)
            }
            if let qr = qrImage(pairURL) {
                VStack(spacing: 16) {
                    Image(decorative: qr, scale: 1)
                        .interpolation(.none)
                        .resizable()
                        .frame(width: 360, height: 360)
                        .padding(20)
                        .background(Color.white)
                    Text("Or scan to open it with the code filled in").font(.caption).foregroundStyle(Theme.muted)
                }
            }
        }
        .padding(80)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .task(id: store.server) { await pair() }
    }

    private func pair() async {
        let api = Api(server: store.server, key: nil)
        let name = UIDevice.current.name.isEmpty ? "Apple TV" : UIDevice.current.name
        while !Task.isCancelled {
            let start = await api.post("/tv/pair", ["name": name])
            guard start.code == 200 || start.code == 201, let body = start.decode(PairStart.self),
                  let device = body.deviceToken, !device.isEmpty
            else {
                code = ""
                pairURL = ""
                status = start.error + "\nTrying again in 10 seconds."
                try? await Task.sleep(nanoseconds: 10_000_000_000)
                continue
            }
            code = body.code.orEmpty
            pairURL = body.pairUrl.orEmpty
            status = "Waiting for you to enter the code…"
            let every = UInt64(min(max(body.interval ?? 3, 1), 30)) * 1_000_000_000
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: every)
                if Task.isCancelled { return }
                let poll = await api.post("/tv/pair/poll", ["device_token": device])
                if poll.code == 200, let key = poll.decode(PairDone.self)?.apiKey, !key.isEmpty {
                    store.key = key
                    return
                }
                if poll.code == 404 { break } // expired: get a new code
            }
        }
    }

    private func qrImage(_ text: String) -> CGImage? {
        guard !text.isEmpty else { return nil }
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(text.utf8)
        filter.correctionLevel = "M"
        guard let out = filter.outputImage else { return nil }
        return CIContext().createCGImage(out, from: out.extent)
    }
}

// MARK: - Home

enum Route: Hashable {
    case options(Tile)
    case player(WatchOption)
}

@MainActor
final class HomeModel: ObservableObject {
    @Published var rows: [Row]?
    @Published var error = ""

    /// The same calls as the Roku channel's HomeTask and the Android TV app. False = signed out (401).
    func load(_ api: Api) async -> Bool {
        let outputs = await api.get("/me/outputs")
        if outputs.code == 401 { return false }
        let token = outputs.decode(Outputs.self)?.token ?? ""
        let sports = await api.get("/me/sports")
        if sports.code == 401 { return false }
        let spoilerFree = sports.decode(SportsPrefs.self)?.spoilerFree ?? true

        let now = Date()
        let iso = ISO8601DateFormatter()
        func window(_ back: TimeInterval, _ ahead: TimeInterval) -> String {
            "&from=" + Rows.queryEscape(iso.string(from: now.addingTimeInterval(-back)))
                + "&to=" + Rows.queryEscape(iso.string(from: now.addingTimeInterval(ahead)))
        }
        let events = await api.get("/sports/events?watch=true&limit=1000" + window(12 * 3600, 36 * 3600))
        if events.code == 401 { return false }
        let followed = await api.get("/sports/events?watch=true&followed=true&limit=200" + window(12 * 3600, 4 * 86400))
        let channels = await api.get("/channels?state=live,regular&limit=1000")
        if channels.code == 401 { return false }

        error = [events, channels].first { $0.code != 200 }?.error ?? ""
        let builder = Rows(now: now, zone: .current, spoilerFree: spoilerFree,
                           logo: Rows.logoVia(server: api.server, token: token))
        rows = builder.build(
            events: events.code == 200 ? events.decode(Page<SportsEvent>.self)?.items : nil,
            followed: followed.code == 200 ? followed.decode(Page<SportsEvent>.self)?.items : nil,
            channels: channels.code == 200 ? channels.decode(Page<Channel>.self)?.items : nil
        )
        return true
    }
}

struct HomeView: View {
    @EnvironmentObject var store: Store
    @StateObject private var model = HomeModel()
    @State private var path: [Route] = []
    @State private var reload = 0
    @FocusState private var focused: String?

    var body: some View {
        NavigationStack(path: $path) {
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 50) {
                    header
                    content
                }
                .padding(.horizontal, 80)
                .padding(.vertical, 50)
            }
            .defaultFocus($focused, firstTile)
            .navigationDestination(for: Route.self) { route in
                switch route {
                case .options(let tile):
                    OptionsView(tile: tile) { path.append(.player($0)) }
                case .player(let option):
                    PlayerView(option: option)
                }
            }
        }
        // Refresh every 2 minutes while the home screen shows (not while playing).
        .task(id: "\(reload)/\(path.isEmpty)") {
            guard path.isEmpty else { return }
            while !Task.isCancelled {
                if !(await model.load(store.api)) {
                    store.signOut()
                    return
                }
                try? await Task.sleep(nanoseconds: 120_000_000_000)
            }
        }
    }

    private var firstTile: String? {
        guard let row = model.rows?.first, let tile = row.tiles.first else { return nil }
        return row.id + "/" + tile.key
    }

    private var header: some View {
        HStack(spacing: 30) {
            Text("Riskwatch").font(.largeTitle.bold())
            Spacer()
            Button("Refresh") { reload += 1 }
            Button("Change server") { store.editingServer = true }
            Button("Sign out") { store.signOut() }
        }
    }

    @ViewBuilder private var content: some View {
        if let rows = model.rows {
            if rows.isEmpty {
                Text(model.error.isEmpty ? "Nothing to watch right now. Games appear here once a channel or feed carries them." : model.error)
                    .foregroundStyle(Theme.muted)
            } else {
                if !model.error.isEmpty { Text(model.error).foregroundStyle(Theme.live) }
                ForEach(rows) { row in
                    VStack(alignment: .leading, spacing: 20) {
                        Text(row.title).font(.title3.weight(.semibold))
                        ScrollView(.horizontal) {
                            LazyHStack(spacing: 48) {
                                ForEach(row.tiles) { tile in
                                    Button { open(tile) } label: { TileCard(tile: tile) }
                                        .buttonStyle(.card)
                                        .focused($focused, equals: row.id + "/" + tile.key)
                                }
                            }
                            .padding(.vertical, 24)
                        }
                        .scrollClipDisabled()
                    }
                }
            }
        } else {
            ProgressView("Loading…")
        }
    }

    private func open(_ tile: Tile) {
        if tile.options.count == 1 {
            path.append(.player(tile.options[0]))
        } else {
            path.append(.options(tile))
        }
    }
}

struct TileCard: View {
    let tile: Tile

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 12) {
                Logo(url: tile.logoA)
                Logo(url: tile.logoB)
                Spacer()
                if !tile.league.isEmpty {
                    Text(tile.league).font(.caption).foregroundStyle(Theme.muted).lineLimit(1)
                }
            }
            Text(tile.title).font(.headline).lineLimit(2).multilineTextAlignment(.leading)
            Spacer(minLength: 0)
            HStack {
                Text(tile.whenText)
                    .font(.callout)
                    .foregroundStyle(tile.live ? Theme.live : Theme.muted)
                    .lineLimit(1)
                Spacer()
                if !tile.score.isEmpty { Text(tile.score).font(.callout) }
            }
        }
        .padding(24)
        .frame(width: 440, height: 250, alignment: .topLeading)
        .background(Theme.panel)
    }
}

struct Logo: View {
    let url: String

    var body: some View {
        if let u = URL(string: url), !url.isEmpty {
            AsyncImage(url: u) { image in
                image.resizable().scaledToFit()
            } placeholder: {
                Color.clear
            }
            .frame(width: 56, height: 56)
        }
    }
}

// MARK: - Ways to watch

struct OptionsView: View {
    let tile: Tile
    let onPick: (WatchOption) -> Void

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                Text(tile.title).font(.largeTitle.bold())
                Text(tile.whenText + "  ·  choose how to watch")
                    .foregroundStyle(tile.live ? Theme.live : Theme.muted)
                    .padding(.bottom, 20)
                ForEach(tile.options, id: \.self) { option in
                    Button { onPick(option) } label: {
                        Text(option.label).frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            .padding(.horizontal, 120)
            .padding(.vertical, 60)
        }
    }
}
