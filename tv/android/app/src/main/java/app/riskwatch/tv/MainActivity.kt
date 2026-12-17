package app.riskwatch.tv

import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val store = Store(getSharedPreferences("riskwatch", MODE_PRIVATE))
        setContent { RiskwatchApp(store, keepScreenOn = { on ->
            if (on) window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
            else window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        }) }
    }
}

/** The server address and the paired TV's API key, kept between launches. */
class Store(private val prefs: android.content.SharedPreferences) {
    var server: String
        get() = prefs.getString("server", "").orEmpty()
        set(v) = prefs.edit().putString("server", v).apply()
    var key: String
        get() = prefs.getString("key", "").orEmpty()
        set(v) = prefs.edit().putString("key", v).apply()
}
