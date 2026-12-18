import Foundation
import XCTest
@testable import RiskwatchCore

final class RowsTests: XCTestCase {
    let now = Rows.time("2026-12-17T00:30:00Z")! // 7:30 PM in New York
    let zone = TimeZone(identifier: "America/New_York")!

    func rows(spoilerFree: Bool = true, logo: ((String) -> String)? = nil) -> Rows {
        Rows(now: now, zone: zone, spoilerFree: spoilerFree,
             logo: logo ?? Rows.logoVia(server: "http://tv.test:9191", token: "tok"))
    }

    func decode<T: Decodable>(_ type: T.Type, _ json: String) -> T {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return try! d.decode(type, from: Data(json.utf8))
    }

    func game(_ id: Int, _ start: String, status: String = "scheduled", feeds: Bool = true) -> SportsEvent {
        let end = ISO8601DateFormatter().string(from: Rows.time(start)!.addingTimeInterval(3 * 3600))
        let channels = feeds ? #"[{"channel_id": 9, "name": "NBA: Away @ Home", "kind": "event", "feed": ""}]"# : "[]"
        let streams = feeds ? #"""
            [{"stream_id": 4, "name": "x", "feed": "Driver Cam", "alternate": true, "provider_name": "P"},
             {"stream_id": 5, "name": "Away @ Home", "feed": "", "alternate": false, "provider_name": "P"}]
            """# : "[]"
        return decode(SportsEvent.self, """
            {"id": \(id), "name": "Game \(id)", "status": "\(status)", "start_at": "\(start)",
             "estimated_end": "\(end)", "league_abbreviation": "NBA", "status_detail": "", "time_tbd": false,
             "home": {"name": "Home \(id)", "logo_url": "http://img.test/h.png"},
             "away": {"name": "Away \(id)", "logo_url": ""},
             "home_score": "50", "away_score": "48", "end_at": null, "session": null,
             "channels": \(channels), "streams": \(streams)}
            """)
    }

    func testRedZoneRowFirst() {
        let channels = decode([Channel].self, """
            [{"id": 7, "name": "News", "number": 12, "enabled": true, "active_stream_count": 1, "auto": null},
             {"id": 9, "name": "NFL RedZone", "number": 500, "enabled": true, "active_stream_count": 0, "redzone": true}]
            """)
        let built = rows().build(events: [], followed: nil, channels: channels)
        XCTAssertEqual(built.map(\.title), ["RedZone", "Channels"])
        XCTAssertEqual(built[0].tiles.first?.whenText, "Ch 500")
        XCTAssertEqual(built[1].tiles.count, 1)
    }

    func testRowsAndOrder() {
        let events = [
            game(1, "2026-12-17T00:00:00Z"), // started 30 min ago: live
            game(2, "2026-12-17T01:00:00Z"), // in 30 min: up next
            game(3, "2026-12-17T03:00:00Z"), // 10 PM: later today
            game(4, "2026-12-17T20:00:00Z"), // tomorrow 3 PM
            game(5, "2026-12-17T00:00:00Z", feeds: false), // nothing carries it
            game(6, "2026-12-16T18:00:00Z", status: "final"),
        ]
        let channels = decode([Channel].self, """
            [{"id": 7, "name": "News", "number": 12, "enabled": true, "active_stream_count": 1, "group_name": "News", "logo_url": ""},
             {"id": 8, "name": "Off", "number": null, "enabled": false, "active_stream_count": 1}]
            """)
        let built = rows().build(events: events, followed: [game(3, "2026-12-17T03:00:00Z"), game(6, "2026-12-16T18:00:00Z")], channels: channels)
        XCTAssertEqual(built.map(\.title), ["Live now", "Up next", "Later today", "Tomorrow", "My teams", "Channels"])
        XCTAssertEqual(built[0].tiles.map(\.key), ["e1"])
        XCTAssertEqual(built[4].tiles.map(\.key), ["e3"])
        XCTAssertEqual(built[5].tiles.first?.whenText, "Ch 12")
        XCTAssertEqual(built[3].tiles.first?.whenText, "Thu 3:00 PM")
        XCTAssertEqual(built[2].tiles.first?.whenText, "10:00 PM")
    }

    func testTileDetails() {
        let t = rows().eventTile(game(1, "2026-12-17T00:00:00Z"))!
        XCTAssertEqual(t.title, "Away 1 @ Home 1")
        XCTAssertTrue(t.live)
        XCTAssertEqual(t.whenText, "LIVE")
        XCTAssertEqual(t.score, "") // spoiler-free
        XCTAssertEqual(t.logoA, "")
        XCTAssertEqual(t.logoB, "http://tv.test:9191/o/tok/logo?url=http%3A%2F%2Fimg.test%2Fh.png")
        XCTAssertEqual(t.options.map(\.kind), ["channel", "stream", "stream"])
        XCTAssertEqual(t.options.map(\.id), [9, 5, 4])
        XCTAssertEqual(t.options[1].label, "Feed: Away @ Home (P)")
        XCTAssertEqual(t.options[2].label, "Alternate: Driver Cam (P)")

        let scores = rows(spoilerFree: false, logo: { $0 }).eventTile(game(1, "2026-12-17T00:00:00Z"))!
        XCTAssertEqual(scores.score, "48 - 50")
        XCTAssertNil(rows().eventTile(game(2, "2026-12-17T01:00:00Z", status: "canceled")))
    }

    func testLiveEventChannel() {
        let ch = decode(Channel.self, """
            {"id": 3, "name": "NBA: A @ B", "number": 9001, "enabled": true, "active_stream_count": 2,
             "auto": {"kind": "event", "starts_at": "2026-12-17T00:00:00Z", "active_from": "2026-12-16T21:00:00Z",
                      "active_until": "2026-12-17T04:00:00.123456789Z"}}
            """)
        let t = rows().channelTile(ch)
        XCTAssertTrue(t.live)
        XCTAssertEqual(t.whenText, "LIVE · Ch 9001")
    }

    func testTimes() {
        XCTAssertNotNil(Rows.time("2026-12-17T04:00:00.123456789Z"))
        XCTAssertEqual(Rows.time("2026-12-17T04:00:00.5-05:00"), Rows.time("2026-12-17T09:00:00Z"))
        XCTAssertNil(Rows.time(""))
        XCTAssertNil(Rows.time(nil))
    }

    func testServerAddress() {
        XCTAssertEqual(baseURL(" 192.168.1.20:9191/ "), "http://192.168.1.20:9191")
        XCTAssertEqual(baseURL("https://rw.test/api/v1"), "https://rw.test")
        XCTAssertEqual(baseURL("HTTP://rw.test"), "HTTP://rw.test")
        XCTAssertEqual(baseURL("   "), "")
        XCTAssertEqual(baseURL("http://"), "")
    }
}
