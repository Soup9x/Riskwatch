package app.riskwatch.tv

import android.os.Build
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.tv.material3.Button
import androidx.tv.material3.Card
import androidx.tv.material3.ClickableSurfaceDefaults
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.OutlinedButton
import androidx.tv.material3.Surface
import androidx.tv.material3.Text
import androidx.tv.material3.darkColorScheme
import coil3.compose.AsyncImage
import kotlinx.coroutines.delay
import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant
import java.time.ZoneId

val Bg = Color(0xFF0B0B0C)
val Panel = Color(0xFF17171A)
val Muted = Color(0xFF9A9AA2)
val Accent = Color(0xFFF26B1D)
val LiveRed = Color(0xFFFF7426)

private sealed interface Screen {
    data object Setup : Screen
    data object Pair : Screen
    data object Home : Screen
    data class Options(val tile: Tile) : Screen
    data class Player(val option: WatchOption, val from: Tile?) : Screen
}

@Composable
fun RiskwatchApp(store: Store, keepScreenOn: (Boolean) -> Unit) {
    var screen by remember {
        mutableStateOf<Screen>(
            when {
                store.server.isEmpty() -> Screen.Setup
                store.key.isEmpty() -> Screen.Pair
                else -> Screen.Home
            },
        )
    }
    val signOut = {
        store.key = ""
        screen = Screen.Pair
    }
    MaterialTheme(colorScheme = darkColorScheme(primary = Accent, background = Bg, surface = Panel)) {
        Box(Modifier.fillMaxSize().background(Bg)) {
            when (val s = screen) {
                Screen.Setup -> SetupScreen(store.server) { server ->
                    store.server = server
                    store.key = ""
                    screen = Screen.Pair
                }
                Screen.Pair -> PairScreen(
                    server = store.server,
                    onPaired = { key ->
                        store.key = key
                        screen = Screen.Home
                    },
                    onChangeServer = { screen = Screen.Setup },
                )
                Screen.Home -> HomeScreen(
                    api = Api(store.server, store.key),
                    onOpen = { tile ->
                        screen = if (tile.options.size == 1) Screen.Player(tile.options[0], null) else Screen.Options(tile)
                    },
                    onSignOut = signOut,
                    onChangeServer = { screen = Screen.Setup },
                )
                is Screen.Options -> {
                    BackHandler { screen = Screen.Home }
                    OptionsScreen(s.tile) { screen = Screen.Player(it, s.tile) }
                }
                is Screen.Player -> {
                    val back = { screen = if (s.from != null) Screen.Options(s.from) else Screen.Home }
                    BackHandler { back() }
                    PlayerScreen(Api(store.server, store.key), s.option, keepScreenOn, onUnauthorized = signOut)
                }
            }
        }
    }
}

@Composable
private fun Title(text: String) {
    Text(text, color = Color.White, fontSize = 30.sp, fontWeight = FontWeight.Bold)
}

@Composable
private fun Note(text: String, color: Color = Muted) {
    Text(text, color = color, fontSize = 18.sp)
}

@Composable
private fun SetupScreen(current: String, onDone: (String) -> Unit) {
    var text by remember { mutableStateOf(current) }
    var error by remember { mutableStateOf("") }
    val focus = remember { FocusRequester() }
    val submit = {
        val url = baseUrl(text)
        if (url.isEmpty()) error = "Type the address you open Riskwatch at, like 192.168.1.20:9191." else onDone(url)
    }
    Column(Modifier.fillMaxSize().padding(80.dp), verticalArrangement = Arrangement.spacedBy(20.dp)) {
        Title("Riskwatch")
        Note("Server address: the address you open Riskwatch at in a browser, for example 192.168.1.20:9191 or https://riskwatch.example.com.")
        BasicTextField(
            value = text,
            onValueChange = { text = it; error = "" },
            singleLine = true,
            textStyle = TextStyle(color = Color.White, fontSize = 24.sp),
            cursorBrush = SolidColor(Color.White),
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Done, autoCorrectEnabled = false),
            keyboardActions = KeyboardActions(onDone = { submit() }),
            modifier = Modifier
                .width(720.dp)
                .background(Panel, RoundedCornerShape(8.dp))
                .padding(16.dp)
                .focusRequester(focus),
        )
        Button(onClick = { submit() }) { Text("Continue") }
        if (error.isNotEmpty()) Note(error, LiveRed)
    }
    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
}

@Composable
private fun PairScreen(server: String, onPaired: (String) -> Unit, onChangeServer: () -> Unit) {
    var code by remember { mutableStateOf("") }
    var pairUrl by remember { mutableStateOf("") }
    var status by remember { mutableStateOf("Getting a code…") }
    val focus = remember { FocusRequester() }
    LaunchedEffect(server) {
        val api = Api(server, null)
        val name = listOf(Build.MANUFACTURER, Build.MODEL).filter { it.isNotBlank() }.distinct().joinToString(" ").ifEmpty { "Android TV" }
        while (true) {
            val start = api.post("/tv/pair", JSONObject().put("name", name))
            val body = start.obj
            if (start.code != 201 && start.code != 200 || body == null) {
                code = ""
                status = start.error + "\nTrying again in 10 seconds."
                delay(10_000)
                continue
            }
            code = body.str("code")
            pairUrl = body.str("pair_url")
            status = "Waiting for you to enter the code…"
            val device = body.str("device_token")
            val every = body.optLong("interval", 3).coerceIn(1, 30) * 1000
            while (true) {
                delay(every)
                val poll = api.post("/tv/pair/poll", JSONObject().put("device_token", device))
                if (poll.code == 200) {
                    val key = poll.obj?.str("api_key").orEmpty()
                    if (key.isNotEmpty()) { onPaired(key); return@LaunchedEffect }
                }
                if (poll.code == 404) break // expired: get a new code
            }
        }
    }
    Column(Modifier.fillMaxSize().padding(80.dp), verticalArrangement = Arrangement.spacedBy(20.dp)) {
        Title("Sign in this TV")
        Note("On your phone or computer, open")
        Text(pairUrl.substringBefore("?code=").ifEmpty { "$server/pair" }, color = Color.White, fontSize = 24.sp)
        Note("signed in to Riskwatch, and enter this code:")
        Text(code.ifEmpty { "…" }, color = Color.White, fontSize = 64.sp, fontWeight = FontWeight.Bold)
        Note(status)
        Spacer(Modifier.height(12.dp))
        OutlinedButton(onClick = onChangeServer, modifier = Modifier.focusRequester(focus)) { Text("Change server ($server)") }
    }
    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
}

@Composable
private fun HomeScreen(api: Api, onOpen: (Tile) -> Unit, onSignOut: () -> Unit, onChangeServer: () -> Unit) {
    var rows by remember { mutableStateOf<List<Row>?>(null) }
    var error by remember { mutableStateOf("") }
    var reload by remember { mutableIntStateOf(0) }
    val first = remember { FocusRequester() }
    var focused by remember { mutableStateOf(false) }

    LaunchedEffect(reload) {
        while (true) {
            when (val r = loadHome(api)) {
                is HomeResult.Unauthorized -> { onSignOut(); return@LaunchedEffect }
                is HomeResult.Ok -> { rows = r.rows; error = r.error }
            }
            delay(120_000)
        }
    }
    LaunchedEffect(rows) {
        if (!focused && !rows.isNullOrEmpty()) {
            delay(50)
            focused = runCatching { first.requestFocus() }.isSuccess
        }
    }

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(start = 48.dp, end = 48.dp, top = 32.dp, bottom = 48.dp),
        verticalArrangement = Arrangement.spacedBy(28.dp),
    ) {
        item {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                Title("Riskwatch")
                Spacer(Modifier.weight(1f))
                OutlinedButton(onClick = { reload++ }) { Text("Refresh") }
                OutlinedButton(onClick = onChangeServer) { Text("Change server") }
                OutlinedButton(onClick = onSignOut) { Text("Sign out") }
            }
        }
        val list = rows
        when {
            list == null -> item { Note("Loading…") }
            list.isEmpty() -> item { Note(error.ifEmpty { "Nothing to watch right now. Games appear here once a channel or feed carries them." }) }
            else -> {
                if (error.isNotEmpty()) item { Note(error, LiveRed) }
                itemsIndexed(list, key = { _, r -> r.title }) { ri, row ->
                    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(row.title, color = Color.White, fontSize = 22.sp, fontWeight = FontWeight.SemiBold)
                        LazyRow(horizontalArrangement = Arrangement.spacedBy(20.dp), contentPadding = PaddingValues(vertical = 8.dp)) {
                            itemsIndexed(row.tiles, key = { _, t -> t.key }) { ti, tile ->
                                val mod = if (ri == 0 && ti == 0) Modifier.focusRequester(first) else Modifier
                                TileCard(tile, mod) { onOpen(tile) }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun TileCard(tile: Tile, modifier: Modifier, onClick: () -> Unit) {
    Card(onClick = onClick, modifier = modifier.size(width = 300.dp, height = 168.dp)) {
        Column(Modifier.fillMaxSize().background(Panel).padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (tile.logoA.isNotEmpty()) AsyncImage(tile.logoA, null, Modifier.size(40.dp))
                if (tile.logoB.isNotEmpty()) AsyncImage(tile.logoB, null, Modifier.size(40.dp))
                Spacer(Modifier.weight(1f))
                if (tile.league.isNotEmpty()) Text(tile.league, color = Muted, fontSize = 14.sp, maxLines = 1)
            }
            Text(tile.title, color = Color.White, fontSize = 18.sp, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
            Spacer(Modifier.weight(1f))
            Row {
                Text(tile.whenText, color = if (tile.live) LiveRed else Muted, fontSize = 15.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Spacer(Modifier.weight(1f))
                if (tile.score.isNotEmpty()) Text(tile.score, color = Color.White, fontSize = 15.sp)
            }
        }
    }
}

@Composable
private fun OptionsScreen(tile: Tile, onPick: (WatchOption) -> Unit) {
    val first = remember { FocusRequester() }
    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(horizontal = 80.dp, vertical = 48.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        item { Title(tile.title) }
        item { Note(tile.whenText + "  ·  choose how to watch", if (tile.live) LiveRed else Muted) }
        itemsIndexed(tile.options) { i, option ->
            Surface(
                onClick = { onPick(option) },
                modifier = (if (i == 0) Modifier.focusRequester(first) else Modifier).fillMaxWidth(),
                colors = ClickableSurfaceDefaults.colors(containerColor = Panel, focusedContainerColor = Accent),
                shape = ClickableSurfaceDefaults.shape(RoundedCornerShape(8.dp)),
            ) {
                Text(option.label, color = Color.White, fontSize = 20.sp, modifier = Modifier.padding(18.dp))
            }
        }
    }
    LaunchedEffect(Unit) { delay(50); runCatching { first.requestFocus() } }
}

private sealed interface HomeResult {
    data object Unauthorized : HomeResult
    data class Ok(val rows: List<Row>, val error: String) : HomeResult
}

/** The same calls as the Roku channel's HomeTask. */
private suspend fun loadHome(api: Api): HomeResult {
    val outputs = api.get("/me/outputs")
    if (outputs.code == 401) return HomeResult.Unauthorized
    val token = outputs.obj?.str("token").orEmpty()
    val sports = api.get("/me/sports")
    if (sports.code == 401) return HomeResult.Unauthorized
    val spoilerFree = sports.obj?.optBoolean("spoiler_free", true) ?: true

    val now = Instant.now()
    fun window(back: Long, ahead: Long) =
        "&from=" + enc(now.minusSeconds(back).toString()) + "&to=" + enc(now.plusSeconds(ahead).toString())
    val events = api.get("/sports/events?watch=true&limit=1000" + window(12 * 3600, 36 * 3600))
    if (events.code == 401) return HomeResult.Unauthorized
    val followed = api.get("/sports/events?watch=true&followed=true&limit=200" + window(12 * 3600, 4 * 86400))
    val channels = api.get("/channels?state=live,regular&limit=1000")
    if (channels.code == 401) return HomeResult.Unauthorized

    val error = listOf(events, channels).firstOrNull { it.code != 200 }?.error.orEmpty()
    val rows = Rows(now, ZoneId.systemDefault(), spoilerFree, Rows.logoVia(api.server, token))
        .build(items(events), items(followed), items(channels))
    return HomeResult.Ok(rows, error)
}

private fun items(r: Reply): JSONArray? = if (r.code == 200) r.obj?.optJSONArray("items") else null

private fun enc(s: String): String = java.net.URLEncoder.encode(s, "UTF-8")
