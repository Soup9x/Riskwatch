package app.riskwatch.tv

import androidx.annotation.OptIn
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.foundation.focusable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.ui.PlayerView
import androidx.tv.material3.Text
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

/**
 * Plays one channel or feed: POST /cast {client:"tv"} gives an HLS URL on
 * this server (the same segmenter Chromecast uses); the cast is released
 * with DELETE /cast/{id} when the screen closes. A dropped stream is
 * reopened up to 3 times; 30 s of play resets that count; OK retries
 * after that.
 */
@OptIn(UnstableApi::class)
@Composable
fun PlayerScreen(api: Api, option: WatchOption, keepScreenOn: (Boolean) -> Unit, onUnauthorized: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val player = remember { ExoPlayer.Builder(context).build().apply { playWhenReady = true } }
    var message by remember { mutableStateOf("Starting ${option.label}…") }
    var failed by remember { mutableStateOf(false) }
    var attempt by remember { mutableIntStateOf(0) } // bump to (re)open
    var retries by remember { mutableIntStateOf(0) }
    var castId by remember { mutableLongStateOf(0L) }
    var playingSince by remember { mutableLongStateOf(0L) }
    val focus = remember { FocusRequester() }

    fun release(scope: CoroutineScope, id: Long) {
        if (id > 0) scope.launch(NonCancellable) { api.delete("/cast/$id") }
    }

    LaunchedEffect(attempt) {
        release(this, castId)
        castId = 0
        failed = false
        val r = api.post("/cast", JSONObject().put("kind", option.kind).put("id", option.id).put("client", "tv"))
        if (r.code == 401) { onUnauthorized(); return@LaunchedEffect }
        val url = r.obj?.str("url").orEmpty()
        if (r.code != 201 || url.isEmpty()) {
            failed = true
            message = r.error.ifEmpty { "Couldn't start the stream." } + "\nPress OK to try again, or Back."
            return@LaunchedEffect
        }
        castId = r.obj?.optLong("id") ?: 0
        player.setMediaItem(MediaItem.Builder().setUri(url).setMimeType(MimeTypes.APPLICATION_M3U8).build())
        player.prepare()
    }

    DisposableEffect(player) {
        val listener = object : Player.Listener {
            override fun onPlaybackStateChanged(state: Int) {
                when (state) {
                    Player.STATE_BUFFERING -> if (!failed && playingSince == 0L) message = "Starting ${option.label}…"
                    Player.STATE_READY -> {
                        message = ""
                        if (playingSince == 0L) playingSince = System.currentTimeMillis()
                    }
                    Player.STATE_ENDED -> {
                        failed = true
                        message = "The stream ended.\nPress OK to try again, or Back."
                    }
                    else -> {}
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                if (playingSince > 0 && System.currentTimeMillis() - playingSince > 30_000) retries = 0
                playingSince = 0
                if (retries < 3) {
                    retries++
                    message = "Reconnecting…"
                    scope.launch { delay(2_000); attempt++ }
                } else {
                    failed = true
                    message = "The stream stopped (${error.errorCodeName}).\nPress OK to try again, or Back."
                }
            }
        }
        player.addListener(listener)
        keepScreenOn(true)
        onDispose {
            player.removeListener(listener)
            player.release()
            keepScreenOn(false)
            val id = castId
            if (id > 0) CoroutineScope(Dispatchers.IO).launch { withContext(NonCancellable) { api.delete("/cast/$id") } }
        }
    }

    Box(
        Modifier
            .fillMaxSize()
            .background(Color.Black)
            .focusRequester(focus)
            .onKeyEvent { e ->
                val ok = e.key == Key.DirectionCenter || e.key == Key.Enter || e.key == Key.NumPadEnter
                if (ok && e.type == KeyEventType.KeyUp && failed) {
                    retries = 0
                    attempt++
                    true
                } else false
            }
            .focusable(),
    ) {
        AndroidView(
            factory = { ctx -> PlayerView(ctx).apply { useController = false; this.player = player; this.keepScreenOn = true } },
            modifier = Modifier.fillMaxSize(),
        )
        if (message.isNotEmpty()) {
            Text(
                message,
                color = Color.White,
                fontSize = 22.sp,
                modifier = Modifier
                    .align(Alignment.Center)
                    .background(Color(0xCC000000))
                    .padding(24.dp),
            )
        }
    }
    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
}
