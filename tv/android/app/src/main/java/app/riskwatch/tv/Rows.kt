package app.riskwatch.tv

import org.json.JSONArray
import org.json.JSONObject
import java.net.URLEncoder
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.TextStyle
import java.util.Locale

/** Something that plays: a channel, or one provider feed of a game. */
data class WatchOption(val kind: String, val id: Long, val label: String)

/** One tile on the home screen: a game or a channel. */
data class Tile(
    val key: String,
    val title: String,
    val whenText: String,
    val live: Boolean,
    val league: String,
    val score: String,
    val logoA: String,
    val logoB: String,
    val options: List<WatchOption>,
)

data class Row(val title: String, val tiles: List<Tile>)

/**
 * Builds the home rows from the API's JSON, with the web UI's rules
 * (lib/sports.ts): live = status live (trusted until 3 h after the
 * estimated end) or scheduled and between start and estimated end; only
 * games something carries are listed, because a TV is for watching.
 */
class Rows(
    private val now: Instant,
    private val zone: ZoneId,
    private val spoilerFree: Boolean,
    private val logo: (String) -> String,
) {
    fun build(events: JSONArray?, followed: JSONArray?, channels: JSONArray?): List<Row> {
        val live = mutableListOf<Tile>()
        val soon = mutableListOf<Tile>()
        val later = mutableListOf<Tile>()
        val tomorrow = mutableListOf<Tile>()
        val today = now.atZone(zone).toLocalDate()
        events.objects().forEach { ev ->
            val tile = eventTile(ev) ?: return@forEach
            val start = time(ev.optString("start_at")) ?: return@forEach
            val day = start.atZone(zone).toLocalDate()
            when {
                tile.live -> live += tile
                start.isAfter(now) && !start.isAfter(now.plusSeconds(3600)) -> soon += tile
                start.isAfter(now) && day == today -> later += tile
                start.isAfter(now) && day == today.plusDays(1) -> tomorrow += tile
            }
        }
        val mine = followed.objects().mapNotNull { ev ->
            eventTile(ev)?.takeIf { it.live || (time(ev.optString("start_at"))?.isAfter(now) ?: false) }
        }
        val enabled = channels.objects().filter { it.optBoolean("enabled") }
        // RedZone channels play other channels' games: no streams of their own.
        val redzone = enabled.filter { it.optBoolean("redzone") }.map { channelTile(it) }
        val chans = enabled
            .filter { !it.optBoolean("redzone") && it.optInt("active_stream_count") > 0 }
            .map { channelTile(it) }
        return listOf(
            Row("RedZone", redzone),
            Row("Live now", live),
            Row("Up next", soon),
            Row("Later today", later),
            Row("Tomorrow", tomorrow),
            Row("My teams", mine),
            Row("Channels", chans),
        ).filter { it.tiles.isNotEmpty() }
    }

    /** Ways to watch: channels as the server sends them, then main feeds, alternates last. */
    fun options(ev: JSONObject): List<WatchOption> {
        val out = mutableListOf<WatchOption>()
        ev.optJSONArray("channels").objects().forEach { ch ->
            var label = ch.optString("name")
            if (ch.str("feed").isNotEmpty()) label += " · " + ch.str("feed")
            if (ch.optString("kind") == "guide" && ch.str("programme").isNotEmpty()) label += " (" + ch.str("programme") + ")"
            out += WatchOption("channel", ch.optLong("channel_id"), label)
        }
        val streams = ev.optJSONArray("streams").objects()
        for (alt in listOf(false, true)) {
            streams.filter { it.optBoolean("alternate") == alt }.forEach { s ->
                val name = s.str("feed").ifEmpty { s.str("name") }
                val prefix = if (alt) "Alternate: " else "Feed: "
                out += WatchOption("stream", s.optLong("stream_id"), "$prefix$name (${s.str("provider_name")})")
            }
        }
        return out
    }

    fun isLive(ev: JSONObject): Boolean {
        val start = time(ev.optString("start_at")) ?: return false
        val end = time(ev.optString("estimated_end")) ?: start
        return when (ev.optString("status")) {
            "live" -> now.isBefore(end.plusSeconds(3 * 3600))
            "scheduled" -> !start.isAfter(now) && now.isBefore(end)
            else -> false
        }
    }

    fun eventTile(ev: JSONObject): Tile? {
        val status = ev.optString("status")
        if (status == "postponed" || status == "canceled") return null
        val options = options(ev)
        if (options.isEmpty()) return null
        val live = isLive(ev)
        val start = time(ev.optString("start_at")) ?: return null
        if (!live && !start.isAfter(now)) return null

        var title = ev.str("name")
        var logoA = ""
        var logoB = ""
        val home = ev.optJSONObject("home")
        val away = ev.optJSONObject("away")
        if (home != null && away != null) {
            title = away.str("name") + " @ " + home.str("name")
            logoA = logo(away.str("logo_url"))
            logoB = logo(home.str("logo_url"))
        } else if (ev.str("meeting").isNotEmpty() && ev.str("session_label").isNotEmpty()) {
            title = ev.str("meeting") + " - " + ev.str("session_label")
        }
        val whenText = when {
            live -> "LIVE" + ev.str("status_detail").let { if (it.isEmpty()) "" else " · $it" }
            ev.optBoolean("time_tbd") -> "Time to be confirmed"
            else -> clock(start)
        }
        val score = if (!spoilerFree && (live || status == "final") && ev.str("home_score").isNotEmpty()) {
            ev.str("away_score") + " - " + ev.str("home_score")
        } else ""
        return Tile(
            key = "e" + ev.optLong("id"),
            title = title,
            whenText = whenText,
            live = live,
            league = ev.str("league_abbreviation").ifEmpty { ev.str("league_name") },
            score = score,
            logoA = logoA,
            logoB = logoB,
            options = options,
        )
    }

    fun channelTile(ch: JSONObject): Tile {
        var live = false
        val auto = ch.optJSONObject("auto")
        if (auto != null && auto.optString("kind") == "event") {
            val start = time(auto.str("starts_at")) ?: time(auto.str("active_from"))
            val end = time(auto.str("active_until"))
            live = start != null && end != null && !start.isAfter(now) && now.isBefore(end)
        }
        val number = if (ch.isNull("number")) "" else "Ch " + ch.optInt("number")
        return Tile(
            key = "c" + ch.optLong("id"),
            title = ch.str("name"),
            whenText = if (live) "LIVE · $number".trimEnd(' ', '·') else number,
            live = live,
            league = ch.str("group_name"),
            score = "",
            logoA = logo(ch.str("logo_url")),
            logoB = "",
            options = listOf(WatchOption("channel", ch.optLong("id"), ch.str("name"))),
        )
    }

    /** "7:05 PM" today, "Fri 7:05 PM" another day, in the TV's time zone. */
    fun clock(t: Instant): String {
        val local = t.atZone(zone)
        val time = local.format(DateTimeFormatter.ofPattern("h:mm a", Locale.US))
        return if (local.toLocalDate() == now.atZone(zone).toLocalDate()) time
        else local.dayOfWeek.getDisplayName(TextStyle.SHORT, Locale.US) + " " + time
    }

    companion object {
        fun time(s: String?): Instant? =
            if (s.isNullOrEmpty() || s == "null") null else runCatching { Instant.parse(s) }.getOrNull()

        /** Logos go through Riskwatch (/o/<token>/logo), so the TV only ever talks to Riskwatch. */
        fun logoVia(server: String, token: String): (String) -> String = { raw ->
            if (raw.isEmpty() || token.isEmpty()) "" else "$server/o/$token/logo?url=" + URLEncoder.encode(raw, "UTF-8")
        }
    }
}

/** optString that treats JSON null as empty (org.json returns "null"). */
fun JSONObject.str(name: String): String = if (isNull(name)) "" else optString(name)

fun JSONArray?.objects(): List<JSONObject> =
    if (this == null) emptyList() else (0 until length()).mapNotNull { optJSONObject(it) }
