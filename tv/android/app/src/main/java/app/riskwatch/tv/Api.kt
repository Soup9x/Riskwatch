package app.riskwatch.tv

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject
import org.json.JSONTokener
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL

/** One answer from the Riskwatch API: [code] 0 means the server couldn't be reached. */
data class Reply(val code: Int, val json: Any?, val error: String) {
    val obj: JSONObject? get() = json as? JSONObject
}

/** Calls the Riskwatch API at [server] (no trailing slash), as the paired TV when [key] is set. */
class Api(val server: String, private val key: String?) {

    suspend fun get(path: String) = call("GET", path, null)

    suspend fun post(path: String, body: JSONObject) = call("POST", path, body)

    suspend fun delete(path: String) = call("DELETE", path, null)

    suspend fun call(method: String, path: String, body: JSONObject?): Reply = withContext(Dispatchers.IO) {
        try {
            val conn = URL("$server/api/v1$path").openConnection() as HttpURLConnection
            conn.requestMethod = method
            conn.connectTimeout = 10_000
            conn.readTimeout = 30_000
            conn.instanceFollowRedirects = false
            conn.setRequestProperty("Accept", "application/json")
            conn.setRequestProperty("User-Agent", "Riskwatch-AndroidTV/${BuildConfig.VERSION_NAME}")
            if (key != null) conn.setRequestProperty("Authorization", "Bearer $key")
            if (body != null) {
                conn.doOutput = true
                conn.setRequestProperty("Content-Type", "application/json")
                conn.outputStream.use { it.write(body.toString().toByteArray()) }
            }
            val code = conn.responseCode
            val stream = if (code >= 400) conn.errorStream else conn.inputStream
            val text = stream?.bufferedReader()?.use { it.readText() }.orEmpty()
            conn.disconnect()
            val json = if (text.isBlank()) null else runCatching { JSONTokener(text).nextValue() }.getOrNull()
            var error = ""
            if (code >= 400) {
                error = (json as? JSONObject)?.optJSONObject("error")?.optString("message").orEmpty()
                if (error.isEmpty()) error = "The server answered $code."
            }
            Reply(code, json, error)
        } catch (e: IOException) {
            Reply(0, null, "Can't reach $server. Check the address and that this TV is on the same network.")
        } catch (e: IllegalArgumentException) {
            Reply(0, null, "That doesn't look like a server address.")
        }
    }
}

/** Tidies a typed address: adds http://, drops a trailing slash or /api/v1. Empty if hopeless. */
fun baseUrl(raw: String): String {
    var s = raw.trim()
    if (s.isEmpty()) return ""
    if (!s.startsWith("http://", true) && !s.startsWith("https://", true)) s = "http://$s"
    s = s.trimEnd('/')
    if (s.endsWith("/api/v1", true)) s = s.dropLast(7)
    val host = s.substringAfter("://").substringBefore('/')
    return if (host.isEmpty()) "" else s
}
