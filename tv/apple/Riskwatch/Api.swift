import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

/// One answer from the Riskwatch API: `code` 0 means the server couldn't be reached.
struct Reply {
    var code: Int
    var data: Data?
    var error: String

    func decode<T: Decodable>(_ type: T.Type) -> T? {
        guard let data, !data.isEmpty else { return nil }
        return try? Api.decoder.decode(type, from: data)
    }
}

/// Calls the Riskwatch API at `server` (no trailing slash), as the paired TV when `key` is set.
struct Api {
    let server: String
    let key: String?

    static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return d
    }()

    /// Redirects are refused, like the other TV apps: the key never follows one elsewhere.
    private final class NoRedirect: NSObject, URLSessionTaskDelegate {
        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                        newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
            completionHandler(nil)
        }
    }

    private static let session: URLSession = {
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 30
        c.requestCachePolicy = .reloadIgnoringLocalCacheData
        return URLSession(configuration: c, delegate: NoRedirect(), delegateQueue: nil)
    }()

    static let userAgent: String = {
        let version = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "1.0"
        let os = ProcessInfo.processInfo.operatingSystemVersion
        return "Riskwatch-AppleTV/\(version) (tvOS \(os.majorVersion).\(os.minorVersion))"
    }()

    func get(_ path: String) async -> Reply { await call("GET", path, nil) }

    func post(_ path: String, _ body: [String: Any]) async -> Reply { await call("POST", path, body) }

    func delete(_ path: String) async -> Reply { await call("DELETE", path, nil) }

    func call(_ method: String, _ path: String, _ body: [String: Any]?) async -> Reply {
        guard let url = URL(string: "\(server)/api/v1\(path)") else {
            return Reply(code: 0, data: nil, error: "That doesn't look like a server address.")
        }
        var req = URLRequest(url: url)
        req.httpMethod = method
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        req.setValue(Api.userAgent, forHTTPHeaderField: "User-Agent")
        if let key { req.setValue("Bearer \(key)", forHTTPHeaderField: "Authorization") }
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try? JSONSerialization.data(withJSONObject: body)
        }
        do {
            let (data, response) = try await Api.session.data(for: req)
            let code = (response as? HTTPURLResponse)?.statusCode ?? 0
            var error = ""
            if code >= 400 {
                error = (try? Api.decoder.decode(ErrorBody.self, from: data))?.error?.message ?? ""
                if error.isEmpty { error = "The server answered \(code)." }
            } else if code >= 300 {
                error = "The server answered \(code) (a redirect). Use the address Riskwatch itself answers at."
            }
            return Reply(code: code, data: data, error: error)
        } catch {
            return Reply(code: 0, data: nil, error: "Can't reach \(server). Check the address and that this Apple TV is on the same network.")
        }
    }
}
