import Foundation

/// Something that plays: a channel, or one provider feed of a game.
struct WatchOption: Hashable {
    var kind: String // "channel" or "stream"
    var id: Int64
    var label: String
}

/// One tile on the home screen: a game or a channel.
struct Tile: Hashable, Identifiable {
    var key: String
    var title: String
    var whenText: String
    var live: Bool
    var league: String
    var score: String
    var logoA: String
    var logoB: String
    var options: [WatchOption]

    var id: String { key }
}

struct Row: Identifiable {
    var title: String
    var tiles: [Tile]

    var id: String { title }
}

/// Builds the home rows from the API's JSON with the web UI's rules
/// (lib/sports.ts), like the Roku and Android TV apps: live = status live
/// (trusted until 3 h after the estimated end) or scheduled and between
/// start and estimated end; only games something carries are listed,
/// because a TV is for watching.
struct Rows {
    var now: Date
    var zone: TimeZone
    var spoilerFree: Bool
    var logo: (String) -> String

    func build(events: [SportsEvent]?, followed: [SportsEvent]?, channels: [Channel]?) -> [Row] {
        var live: [Tile] = [], soon: [Tile] = [], later: [Tile] = [], tomorrow: [Tile] = []
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = zone
        let today = cal.startOfDay(for: now)
        let nextDay = cal.date(byAdding: .day, value: 1, to: today)!
        for ev in events ?? [] {
            guard let tile = eventTile(ev), let start = Rows.time(ev.startAt) else { continue }
            let day = cal.startOfDay(for: start)
            if tile.live {
                live.append(tile)
            } else if start > now && start <= now.addingTimeInterval(3600) {
                soon.append(tile)
            } else if start > now && day == today {
                later.append(tile)
            } else if start > now && day == nextDay {
                tomorrow.append(tile)
            }
        }
        let mine = (followed ?? []).compactMap { ev -> Tile? in
            guard let tile = eventTile(ev) else { return nil }
            if tile.live { return tile }
            if let start = Rows.time(ev.startAt), start > now { return tile }
            return nil
        }
        let enabled = (channels ?? []).filter { $0.enabled ?? false }
        // RedZone channels play other channels' games: no streams of their own.
        let redzone = enabled.filter { $0.redzone ?? false }.map(channelTile)
        let chans = enabled.filter { !($0.redzone ?? false) && ($0.activeStreamCount ?? 0) > 0 }.map(channelTile)
        return [
            Row(title: "RedZone", tiles: redzone),
            Row(title: "Live now", tiles: live),
            Row(title: "Up next", tiles: soon),
            Row(title: "Later today", tiles: later),
            Row(title: "Tomorrow", tiles: tomorrow),
            Row(title: "My teams", tiles: mine),
            Row(title: "Channels", tiles: chans),
        ].filter { !$0.tiles.isEmpty }
    }

    /// Ways to watch: channels as the server sends them, then main feeds, alternates last.
    func options(_ ev: SportsEvent) -> [WatchOption] {
        var out: [WatchOption] = []
        for ch in ev.channels ?? [] {
            guard let id = ch.channelId else { continue }
            var label = ch.name.orEmpty
            if !ch.feed.orEmpty.isEmpty { label += " · " + ch.feed.orEmpty }
            if ch.kind == "guide" && !ch.programme.orEmpty.isEmpty { label += " (" + ch.programme.orEmpty + ")" }
            out.append(WatchOption(kind: "channel", id: id, label: label))
        }
        let streams = ev.streams ?? []
        for alt in [false, true] {
            for s in streams where (s.alternate ?? false) == alt {
                guard let id = s.streamId else { continue }
                let name = s.feed.orEmpty.isEmpty ? s.name.orEmpty : s.feed.orEmpty
                let prefix = alt ? "Alternate: " : "Feed: "
                out.append(WatchOption(kind: "stream", id: id, label: "\(prefix)\(name) (\(s.providerName.orEmpty))"))
            }
        }
        return out
    }

    func isLive(_ ev: SportsEvent) -> Bool {
        guard let start = Rows.time(ev.startAt) else { return false }
        let end = Rows.time(ev.estimatedEnd) ?? start
        switch ev.status {
        case "live": return now < end.addingTimeInterval(3 * 3600)
        case "scheduled": return start <= now && now < end
        default: return false
        }
    }

    func eventTile(_ ev: SportsEvent) -> Tile? {
        let status = ev.status.orEmpty
        if status == "postponed" || status == "canceled" { return nil }
        let options = options(ev)
        if options.isEmpty { return nil }
        let live = isLive(ev)
        guard let start = Rows.time(ev.startAt) else { return nil }
        if !live && start <= now { return nil }

        var title = ev.name.orEmpty
        var logoA = "", logoB = ""
        if let home = ev.home, let away = ev.away {
            title = away.name.orEmpty + " @ " + home.name.orEmpty
            logoA = logo(away.logoUrl.orEmpty)
            logoB = logo(home.logoUrl.orEmpty)
        } else if !ev.meeting.orEmpty.isEmpty && !ev.sessionLabel.orEmpty.isEmpty {
            title = ev.meeting.orEmpty + " - " + ev.sessionLabel.orEmpty
        }
        let whenText: String
        if live {
            whenText = "LIVE" + (ev.statusDetail.orEmpty.isEmpty ? "" : " · " + ev.statusDetail.orEmpty)
        } else if ev.timeTbd ?? false {
            whenText = "Time to be confirmed"
        } else {
            whenText = clock(start)
        }
        var score = ""
        if !spoilerFree && (live || status == "final") && !ev.homeScore.orEmpty.isEmpty {
            score = ev.awayScore.orEmpty + " - " + ev.homeScore.orEmpty
        }
        let abbr = ev.leagueAbbreviation.orEmpty
        return Tile(
            key: "e\(ev.id ?? 0)",
            title: title,
            whenText: whenText,
            live: live,
            league: abbr.isEmpty ? ev.leagueName.orEmpty : abbr,
            score: score,
            logoA: logoA,
            logoB: logoB,
            options: options
        )
    }

    func channelTile(_ ch: Channel) -> Tile {
        var live = false
        if let auto = ch.auto, auto.kind == "event" {
            let start = Rows.time(auto.startsAt) ?? Rows.time(auto.activeFrom)
            if let start, let end = Rows.time(auto.activeUntil) {
                live = start <= now && now < end
            }
        }
        let number = ch.number.map { "Ch \($0)" } ?? ""
        var whenText = number
        if live { whenText = number.isEmpty ? "LIVE" : "LIVE · " + number }
        return Tile(
            key: "c\(ch.id ?? 0)",
            title: ch.name.orEmpty,
            whenText: whenText,
            live: live,
            league: ch.groupName.orEmpty,
            score: "",
            logoA: logo(ch.logoUrl.orEmpty),
            logoB: "",
            options: [WatchOption(kind: "channel", id: ch.id ?? 0, label: ch.name.orEmpty)]
        )
    }

    /// "7:05 PM" today, "Fri 7:05 PM" another day, in the TV's time zone.
    func clock(_ t: Date) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = zone
        f.dateFormat = "h:mm a"
        let time = f.string(from: t)
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = zone
        if cal.isDate(t, inSameDayAs: now) { return time }
        f.dateFormat = "EEE"
        return f.string(from: t) + " " + time
    }

    /// Parses the API's RFC 3339 times (Go may send up to 9 fractional digits).
    static func time(_ s: String?) -> Date? {
        guard var s, !s.isEmpty else { return nil }
        if let dot = s.firstIndex(of: "."), let zone = s[dot...].firstIndex(where: { $0 == "Z" || $0 == "+" || $0 == "-" }) {
            s.removeSubrange(dot..<zone)
        }
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f.date(from: s)
    }

    /// Logos go through Riskwatch (/o/<token>/logo), so the TV only ever talks to Riskwatch.
    static func logoVia(server: String, token: String) -> (String) -> String {
        return { raw in
            if raw.isEmpty || token.isEmpty { return "" }
            return "\(server)/o/\(token)/logo?url=" + queryEscape(raw)
        }
    }

    static func queryEscape(_ s: String) -> String {
        var allowed = CharacterSet.alphanumerics
        allowed.insert(charactersIn: "-._~")
        return s.addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
    }
}

/// Tidies a typed address: adds http://, drops a trailing slash or /api/v1. Empty if hopeless.
func baseURL(_ raw: String) -> String {
    var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if s.isEmpty { return "" }
    let lower = s.lowercased()
    if !lower.hasPrefix("http://") && !lower.hasPrefix("https://") { s = "http://" + s }
    while s.hasSuffix("/") { s.removeLast() }
    if s.lowercased().hasSuffix("/api/v1") { s.removeLast(7) }
    while s.hasSuffix("/") { s.removeLast() }
    guard let scheme = s.range(of: "://") else { return "" }
    let rest = s[scheme.upperBound...]
    let host = rest.split(separator: "/", maxSplits: 1, omittingEmptySubsequences: false).first ?? ""
    if host.isEmpty || host.contains(" ") { return "" }
    return s
}
