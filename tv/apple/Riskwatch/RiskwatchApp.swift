import SwiftUI

@main
struct RiskwatchApp: App {
    @StateObject private var store = Store()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environmentObject(store)
                .preferredColorScheme(.dark)
        }
    }
}

enum Theme {
    static let bg = Color(red: 0x0B / 255, green: 0x0B / 255, blue: 0x0C / 255)
    static let panel = Color(red: 0x17 / 255, green: 0x17 / 255, blue: 0x1A / 255)
    static let muted = Color(red: 0x9A / 255, green: 0x9A / 255, blue: 0xA2 / 255)
    static let accent = Color(red: 0xB3 / 255, green: 0x20 / 255, blue: 0x2A / 255)
    static let live = Color(red: 0xE5 / 255, green: 0x48 / 255, blue: 0x4D / 255)
}

/// Setup (server address) → Pair (code) → Home, like the Roku and Android TV apps.
struct RootView: View {
    @EnvironmentObject var store: Store

    var body: some View {
        ZStack {
            Theme.bg.ignoresSafeArea()
            if store.server.isEmpty || store.editingServer {
                SetupView()
            } else if store.key.isEmpty {
                PairView()
            } else {
                HomeView()
            }
        }
    }
}
