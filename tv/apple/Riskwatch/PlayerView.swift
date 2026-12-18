import AVKit
import SwiftUI
import UIKit

/// Plays one channel or feed: POST /cast {client:"tv"} gives an HLS URL on
/// this server (the segmenter Chromecast and the Roku use) and Apple's own
/// player plays it. The cast is released with DELETE /cast/{id} when the
/// screen closes. A dropped stream is reopened up to 3 times; 30 s of play
/// resets that count; Try again starts over after that.
struct PlayerView: View {
    @EnvironmentObject var store: Store
    @StateObject private var model = PlayerModel()
    let option: WatchOption

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()
            VideoPlayer(player: model.player).ignoresSafeArea()
            if !model.message.isEmpty {
                VStack(spacing: 30) {
                    Text(model.message).font(.title3).multilineTextAlignment(.center)
                    if model.failed {
                        Button("Try again") { model.retry() }
                    }
                }
                .padding(40)
                .background(Color.black.opacity(0.8))
                .clipShape(RoundedRectangle(cornerRadius: 16))
            }
        }
        .toolbar(.hidden, for: .navigationBar)
        .onAppear {
            UIApplication.shared.isIdleTimerDisabled = true
            model.start(api: store.api, option: option) { store.signOut() }
        }
        .onDisappear {
            UIApplication.shared.isIdleTimerDisabled = false
            model.stop()
        }
    }
}

@MainActor
final class PlayerModel: ObservableObject {
    let player = AVPlayer()
    @Published var message = ""
    @Published var failed = false

    private var api: Api?
    private var option: WatchOption?
    private var onUnauthorized: () -> Void = {}
    private var castId: Int64 = 0
    private var retries = 0
    private var playingSince: Date?
    private var closed = false
    private var pending: Task<Void, Never>?
    private var observations: [NSKeyValueObservation] = []
    private var notes: [NSObjectProtocol] = []

    func start(api: Api, option: WatchOption, onUnauthorized: @escaping () -> Void) {
        self.api = api
        self.option = option
        self.onUnauthorized = onUnauthorized
        closed = false
        retries = 0
        message = "Starting \(option.label)…"
        open()
    }

    func retry() {
        retries = 0
        message = "Starting \(option?.label ?? "")…"
        open()
    }

    func stop() {
        closed = true
        pending?.cancel()
        unobserve()
        player.pause()
        player.replaceCurrentItem(with: nil)
        release()
    }

    private func open() {
        pending?.cancel()
        pending = Task { [weak self] in await self?.openNow() }
    }

    private func openNow() async {
        guard let api, let option, !closed else { return }
        release()
        unobserve()
        failed = false
        let r = await api.post("/cast", ["kind": option.kind, "id": option.id, "client": "tv"])
        if closed || Task.isCancelled { return }
        if r.code == 401 {
            onUnauthorized()
            return
        }
        guard r.code == 200 || r.code == 201, let cast = r.decode(CastSession.self),
              let s = cast.url, let url = URL(string: s)
        else {
            failed = true
            message = r.error.isEmpty ? "Couldn't start the stream." : r.error
            return
        }
        castId = cast.id ?? 0
        let item = AVPlayerItem(url: url)
        observe(item)
        player.replaceCurrentItem(with: item)
        player.play()
    }

    /// Releases the server's cast session (frees the provider connection at once).
    private func release() {
        let id = castId
        castId = 0
        guard id > 0, let api else { return }
        Task.detached { _ = await api.delete("/cast/\(id)") }
    }

    private func observe(_ item: AVPlayerItem) {
        observations.append(item.observe(\.status, options: [.new]) { [weak self] item, _ in
            let status = item.status
            let error = item.error
            Task { @MainActor in
                guard let self, self.player.currentItem === item else { return }
                switch status {
                case .readyToPlay: self.playing()
                case .failed: self.dropped(error)
                default: break
                }
            }
        })
        // A live stream isn't always reported "ready" before it plays; playing counts too.
        observations.append(player.observe(\.timeControlStatus, options: [.new]) { [weak self] player, _ in
            let playing = player.timeControlStatus == .playing
            Task { @MainActor in if playing { self?.playing() } }
        })
        let center = NotificationCenter.default
        notes.append(center.addObserver(forName: .AVPlayerItemFailedToPlayToEndTime, object: item, queue: .main) { [weak self] note in
            let error = note.userInfo?[AVPlayerItemFailedToPlayToEndTimeErrorKey] as? Error
            Task { @MainActor in self?.dropped(error) }
        })
        notes.append(center.addObserver(forName: .AVPlayerItemDidPlayToEndTime, object: item, queue: .main) { [weak self] _ in
            Task { @MainActor in
                guard let self, !self.closed else { return }
                self.failed = true
                self.message = "The stream ended."
            }
        })
    }

    private func unobserve() {
        observations.forEach { $0.invalidate() }
        observations = []
        notes.forEach { NotificationCenter.default.removeObserver($0) }
        notes = []
    }

    private func playing() {
        guard !closed, !failed else { return }
        message = ""
        if playingSince == nil { playingSince = Date() }
    }

    private func dropped(_ error: Error?) {
        guard !closed, !failed else { return }
        if let since = playingSince, Date().timeIntervalSince(since) > 30 { retries = 0 }
        playingSince = nil
        if retries < 3 {
            retries += 1
            message = "Reconnecting…"
            pending?.cancel()
            pending = Task { [weak self] in
                try? await Task.sleep(nanoseconds: 2_000_000_000)
                if Task.isCancelled { return }
                await self?.openNow()
            }
        } else {
            failed = true
            let reason = error.map { " (\($0.localizedDescription))" } ?? ""
            message = "The stream stopped\(reason)."
        }
    }
}
