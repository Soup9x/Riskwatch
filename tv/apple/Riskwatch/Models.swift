import Foundation

// The parts of the Riskwatch API the TV app reads. Every field is optional
// so an older or newer server never stops the app from decoding the rest.
// JSON keys are snake_case (decoded with .convertFromSnakeCase).

struct Page<T: Decodable>: Decodable {
    var items: [T]?
}

struct Team: Decodable {
    var name: String?
    var logoUrl: String?
}

/// A channel that carries a game (`SportsEvent.channels`).
struct WatchChannel: Decodable {
    var channelId: Int64?
    var name: String?
    var kind: String?
    var feed: String?
    var programme: String?
}

/// One provider feed of a game (`SportsEvent.streams`).
struct EventStream: Decodable {
    var streamId: Int64?
    var name: String?
    var providerName: String?
    var feed: String?
    var alternate: Bool?
}

struct SportsEvent: Decodable {
    var id: Int64?
    var name: String?
    var status: String?
    var statusDetail: String?
    var startAt: String?
    var estimatedEnd: String?
    var timeTbd: Bool?
    var home: Team?
    var away: Team?
    var meeting: String?
    var sessionLabel: String?
    var homeScore: String?
    var awayScore: String?
    var leagueName: String?
    var leagueAbbreviation: String?
    var channels: [WatchChannel]?
    var streams: [EventStream]?
}

struct ChannelAuto: Decodable {
    var kind: String?
    var startsAt: String?
    var activeFrom: String?
    var activeUntil: String?
}

struct Channel: Decodable {
    var id: Int64?
    var name: String?
    var number: Int?
    var groupName: String?
    var logoUrl: String?
    var enabled: Bool?
    var activeStreamCount: Int?
    var redzone: Bool?
    var auto: ChannelAuto?
}

struct Outputs: Decodable {
    var token: String?
}

struct SportsPrefs: Decodable {
    var spoilerFree: Bool?
}

struct PairStart: Decodable {
    var code: String?
    var deviceToken: String?
    var pairUrl: String?
    var interval: Int?
}

struct PairDone: Decodable {
    var apiKey: String?
}

struct CastSession: Decodable {
    var id: Int64?
    var url: String?
}

struct ErrorBody: Decodable {
    struct Detail: Decodable { var message: String? }
    var error: Detail?
}

extension Optional where Wrapped == String {
    /// The string, or "" for a missing or null field.
    var orEmpty: String { self ?? "" }
}
