import Foundation
import Security

/// The server address (UserDefaults) and the paired TV's API key (Keychain),
/// kept between launches. A 401 anywhere clears the key and goes back to pairing.
@MainActor
final class Store: ObservableObject {
    @Published var server: String {
        didSet { UserDefaults.standard.set(server, forKey: "server") }
    }
    @Published var key: String {
        didSet { Keychain.set(key) }
    }
    /// Change server was chosen: show the address screen even though one is saved.
    @Published var editingServer = false

    init() {
        server = UserDefaults.standard.string(forKey: "server") ?? ""
        key = Keychain.get()
    }

    var api: Api { Api(server: server, key: key.isEmpty ? nil : key) }

    func signOut() { key = "" }
}

enum Keychain {
    private static let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: "app.riskwatch.tv",
        kSecAttrAccount as String: "api-key",
    ]

    static func get() -> String {
        var q = query
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: AnyObject?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let data = out as? Data else { return "" }
        return String(data: data, encoding: .utf8) ?? ""
    }

    static func set(_ value: String) {
        SecItemDelete(query as CFDictionary)
        if value.isEmpty { return }
        var q = query
        q[kSecValueData as String] = Data(value.utf8)
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
        SecItemAdd(q as CFDictionary, nil)
    }
}
