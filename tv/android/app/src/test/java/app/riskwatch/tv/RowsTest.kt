package app.riskwatch.tv

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.time.ZoneId

class RowsTest {
    private val now = Instant.parse("2026-12-17T00:30:00Z") // 7:30 PM in New York
    private val zone = ZoneId.of("America/New_York")
    private val rows = Rows(now, zone, spoilerFree = true, logo = Rows.logoVia("http://tv.test:9191", "tok"))

    private fun game(id: Long, start: String, status: String = "scheduled", feeds: Boolean = true) = JSONObject(
        """
        {"id": $id, "name": "Game $id", "status": "$status", "start_at": "$start",
         "estimated_end": "${Instant.parse(start).plusSeconds(3 * 3600)}",
         "league_abbreviation": "NBA", "status_detail": null, "time_tbd": false,
         "home": {"name": "Home $id", "logo_url": "http://img.test/h.png"},
         "away": {"name": "Away $id", "logo_url": null},
         "home_score": 50, "away_score": 48,
         "channels": ${if (feeds) """[{"channel_id": 9, "name": "NBA: Away @ Home", "kind": "event", "feed": null}]""" else "[]"},
         "streams": ${if (feeds) """[{"stream_id": 4, "name": "x", "feed": "Driver Cam", "alternate": true, "provider_name": "P"},
                                    {"stream_id": 5, "name": "Away @ Home", "feed": null, "alternate": false, "provider_name": "P"}]""" else "[]"}}
        """,
    )

    @Test
    fun redZoneRowFirst() {
        val channels = JSONArray()
            .put(JSONObject("""{"id": 7, "name": "News", "number": 12, "enabled": true, "active_stream_count": 1}"""))
            .put(JSONObject("""{"id": 9, "name": "NFL RedZone", "number": 500, "enabled": true, "active_stream_count": 0, "redzone": true}"""))
        val built = rows.build(JSONArray(), null, channels)
        assertEquals(listOf("RedZone", "Channels"), built.map { it.title })
        assertEquals("Ch 500", built[0].tiles.single().whenText)
        assertEquals(1, built[1].tiles.size)
    }

    @Test
    fun rowsAndOrder() {
        val events = JSONArray()
            .put(game(1, "2026-12-17T00:00:00Z")) // started 30 min ago: live
            .put(game(2, "2026-12-17T01:00:00Z")) // in 30 min: up next
            .put(game(3, "2026-12-17T03:00:00Z")) // 10 PM: later today
            .put(game(4, "2026-12-17T20:00:00Z")) // tomorrow 3 PM
            .put(game(5, "2026-12-17T00:00:00Z", feeds = false)) // nothing carries it
            .put(game(6, "2026-12-16T18:00:00Z", status = "final"))
        val channels = JSONArray()
            .put(JSONObject("""{"id": 7, "name": "News", "number": 12, "enabled": true, "active_stream_count": 1, "group_name": "News", "logo_url": ""}"""))
            .put(JSONObject("""{"id": 8, "name": "Off", "number": null, "enabled": false, "active_stream_count": 1}"""))
        val built = rows.build(events, null, channels)
        assertEquals(listOf("Live now", "Up next", "Later today", "Tomorrow", "Channels"), built.map { it.title })
        assertEquals(listOf("e1"), built[0].tiles.map { it.key })
        assertEquals("Ch 12", built[4].tiles.single().whenText)
        assertEquals("Thu 3:00 PM", built[3].tiles.single().whenText)
    }

    @Test
    fun tileDetails() {
        val t = rows.eventTile(game(1, "2026-12-17T00:00:00Z"))!!
        assertEquals("Away 1 @ Home 1", t.title)
        assertTrue(t.live)
        assertEquals("LIVE", t.whenText)
        assertEquals("", t.score) // spoiler-free
        assertEquals("", t.logoA)
        assertEquals("http://tv.test:9191/o/tok/logo?url=http%3A%2F%2Fimg.test%2Fh.png", t.logoB)
        assertEquals(listOf("channel" to 9L, "stream" to 5L, "stream" to 4L), t.options.map { it.kind to it.id })
        assertEquals("Alternate: Driver Cam (P)", t.options[2].label)

        val scores = Rows(now, zone, spoilerFree = false) { it }.eventTile(game(1, "2026-12-17T00:00:00Z"))!!
        assertEquals("48 - 50", scores.score)
        assertNull(rows.eventTile(game(2, "2026-12-17T01:00:00Z", status = "canceled")))
    }

    @Test
    fun serverAddress() {
        assertEquals("http://192.168.1.20:9191", baseUrl(" 192.168.1.20:9191/ "))
        assertEquals("https://rw.test", baseUrl("https://rw.test/api/v1"))
        assertEquals("", baseUrl("   "))
    }
}
