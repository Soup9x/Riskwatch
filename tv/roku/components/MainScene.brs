' MainScene: server address → pairing code → home rows → player.
' Settings live in the registry section "riskwatch": server and key (the
' API key a pairing returned).

sub init()
    m.top.backgroundColor = rwTheme().bg
    m.top.backgroundURI = ""
    m.reg = CreateObject("roRegistrySection", "riskwatch")
    m.server = regRead("server")
    m.key = regRead("key")
    m.token = ""
    m.screens = m.top.findNode("screens")
    m.stack = []
    m.tasks = []
    m.pollTimer = m.top.findNode("pollTimer")
    m.pollTimer.observeField("fire", "pollPairing")
    m.retryTimer = m.top.findNode("retryTimer")
    m.retryTimer.observeField("fire", "startPairing")
    m.refreshTimer = m.top.findNode("refreshTimer")
    m.refreshTimer.observeField("fire", "onRefreshTimer")
    if m.server = "" then m.server = rwDefaultServer()
    start()
end sub

function regRead(name as String) as String
    if m.reg.Exists(name) then return m.reg.Read(name)
    return ""
end function

sub regWrite(name as String, value as String)
    if value = ""
        m.reg.Delete(name)
    else
        m.reg.Write(name, value)
    end if
    m.reg.Flush()
end sub

sub start()
    if m.server = ""
        askServer()
    else if m.key = ""
        showPairing()
    else
        showHome()
    end if
end sub

' ---- Screens ----

sub pushScreen(node as Object)
    top = m.stack.Peek()
    if top <> invalid then top.visible = false
    m.screens.appendChild(node)
    m.stack.Push(node)
    node.setFocus(true)
end sub

sub popScreen()
    node = m.stack.Pop()
    if node <> invalid then m.screens.removeChild(node)
    top = m.stack.Peek()
    if top <> invalid
        top.visible = true
        top.setFocus(true)
    end if
end sub

sub clearScreens()
    m.pollTimer.control = "stop"
    m.retryTimer.control = "stop"
    m.refreshTimer.control = "stop"
    while m.stack.Count() > 0
        m.screens.removeChild(m.stack.Pop())
    end while
end sub

function topScreen() as Dynamic
    return m.stack.Peek()
end function

function api(method as String, path as String, body as Dynamic, tag as String) as Object
    t = CreateObject("roSGNode", "ApiTask")
    t.observeField("response", "onApi")
    t.request = { server: m.server, key: m.key, method: method, path: path, body: body, tag: tag }
    t.control = "RUN"
    m.tasks.Push(t)
    if m.tasks.Count() > 16 then m.tasks.Shift()
    return t
end function

sub onApi(event as Object)
    res = event.getData()
    tag = rwStr(res.tag)
    if tag = "pairStart"
        onPairStarted(res)
    else if tag = "pairPoll"
        onPairPolled(res)
    end if
end sub

' ---- Server address ----

sub askServer()
    clearScreens()
    backdrop = CreateObject("roSGNode", "Rectangle")
    backdrop.width = 1920
    backdrop.height = 1080
    backdrop.color = rwTheme().bg
    pushScreen(backdrop)
    dlg = CreateObject("roSGNode", "StandardKeyboardDialog")
    dlg.title = "Riskwatch server"
    dlg.message = ["Type the address you open Riskwatch at, for example 192.168.1.20:9191 or https://riskwatch.example.com."]
    dlg.buttons = ["Continue", "Exit"]
    dlg.keyboardDomain = "generic"
    text = m.server
    if text = "" then text = "http://"
    dlg.text = text
    dlg.observeField("buttonSelected", "onServerButton")
    dlg.observeField("wasClosed", "onServerClosed")
    m.serverDialog = dlg
    m.top.dialog = dlg
end sub

sub onServerButton()
    dlg = m.serverDialog
    if dlg.buttonSelected = 1
        m.top.exitApp = true
        return
    end if
    url = rwBaseURL(dlg.text)
    if url = "" or url = "http:" or url = "https:" then return
    m.serverDialog = invalid
    dlg.close = true
    m.server = url
    regWrite("server", url)
    m.key = ""
    regWrite("key", "")
    showPairing()
end sub

sub onServerClosed()
    ' Back on the keyboard: without a server there is nothing else to show.
    if m.serverDialog <> invalid
        m.serverDialog = invalid
        if m.server = ""
            m.top.exitApp = true
        else
            showPairing()
        end if
    end if
end sub

' ---- Pairing ----

sub showPairing()
    clearScreens()
    m.token = ""
    m.pair = CreateObject("roSGNode", "PairScreen")
    m.pair.server = m.server
    m.pair.observeField("changeServer", "onChangeServer")
    pushScreen(m.pair)
    startPairing()
end sub

sub startPairing()
    if m.pair = invalid then return
    m.pair.status = "Getting a code…"
    name = CreateObject("roDeviceInfo").GetFriendlyName()
    if name = "" then name = "Roku"
    api("POST", "/tv/pair", { name: name }, "pairStart")
end sub

sub onPairStarted(res as Object)
    if m.pair = invalid then return
    if res.code <> 201
        m.pair.code = ""
        m.pair.status = res.error + Chr(10) + "Trying again in 10 seconds. Press ★ to change the server."
        m.retryTimer.control = "start"
        return
    end if
    m.device = rwStr(res.json.device_token)
    m.pair.code = rwStr(res.json.code)
    m.pair.pairUrl = rwStr(res.json.pair_url)
    m.pair.status = "Waiting for you to enter the code…"
    interval = res.json.interval
    if interval = invalid or interval < 2 then interval = 3
    m.pollTimer.duration = interval
    m.pollTimer.control = "start"
end sub

sub pollPairing()
    if m.pair = invalid then return
    api("POST", "/tv/pair/poll", { device_token: m.device }, "pairPoll")
end sub

sub onPairPolled(res as Object)
    if m.pair = invalid then return
    if res.code = 202 then return
    if res.code = 200 and Type(res.json) = "roAssociativeArray"
        m.pollTimer.control = "stop"
        m.key = rwStr(res.json.api_key)
        regWrite("key", m.key)
        m.pair = invalid
        showHome()
    else if res.code = 404
        m.pollTimer.control = "stop"
        startPairing() ' the code expired: show a new one
    end if
end sub

sub onChangeServer()
    m.pair = invalid
    askServer()
end sub

' ---- Home ----

sub showHome()
    clearScreens()
    m.home = CreateObject("roSGNode", "HomeScreen")
    m.home.observeField("selected", "onHomeSelected")
    m.home.observeField("menu", "onMenu")
    pushScreen(m.home)
    loadHome()
    m.refreshTimer.control = "start"
end sub

sub loadHome()
    if m.homeTask <> invalid then return
    t = CreateObject("roSGNode", "HomeTask")
    t.server = m.server
    t.key = m.key
    t.token = m.token
    t.observeField("result", "onHomeLoaded")
    t.control = "RUN"
    m.homeTask = t
end sub

sub onHomeLoaded()
    t = m.homeTask
    m.homeTask = invalid
    if t = invalid or m.home = invalid then return
    res = t.result
    if res.code = 401
        signOut()
        return
    end if
    m.token = rwStr(res.token)
    if t.content <> invalid and t.content.getChildCount() > 0
        m.home.content = t.content
    else if res.error <> ""
        m.home.message = res.error
    else
        m.home.content = t.content
    end if
end sub

sub onRefreshTimer()
    ' Only while the rows are on screen, so a refresh never moves focus under a player.
    if m.home <> invalid and topScreen() <> invalid and topScreen().isSameNode(m.home) then loadHome()
end sub

sub onHomeSelected()
    item = m.home.selected
    options = item.rwOptions
    if options = invalid or options.Count() = 0 then return
    if options.Count() = 1
        play(options[0])
        return
    end if
    m.watchOptions = options
    o = CreateObject("roSGNode", "OptionsScreen")
    o.heading = item.title
    o.note = "Choose a channel or feed"
    o.options = options
    o.observeField("chosen", "onWatchChosen")
    pushScreen(o)
end sub

sub onWatchChosen(event as Object)
    i = event.getData()
    if i >= 0 and i < m.watchOptions.Count() then play(m.watchOptions[i])
end sub

' ---- Menu ----

sub onMenu()
    o = CreateObject("roSGNode", "OptionsScreen")
    o.heading = "Riskwatch"
    o.note = "Signed in to " + m.server
    o.options = [{ label: "Refresh" }, { label: "Sign out" }, { label: "Change server" }, { label: "Back" }]
    o.observeField("chosen", "onMenuChosen")
    pushScreen(o)
end sub

sub onMenuChosen(event as Object)
    i = event.getData()
    popScreen()
    if i = 0
        loadHome()
    else if i = 1
        signOut()
    else if i = 2
        m.key = ""
        regWrite("key", "")
        askServer()
    end if
end sub

sub signOut()
    ' The key stays valid on the server until revoked under API keys; this
    ' TV just forgets it.
    m.key = ""
    regWrite("key", "")
    m.home = invalid
    showPairing()
end sub

' ---- Player ----

sub play(option as Object)
    p = CreateObject("roSGNode", "PlayerScreen")
    p.server = m.server
    p.key = m.key
    p.observeField("closed", "onPlayerClosed")
    p.observeField("unauthorized", "onPlayerUnauthorized")
    pushScreen(p)
    p.target = option
end sub

sub onPlayerClosed(event as Object)
    p = event.getRoSGNode()
    if p.closedCast > 0 then api("DELETE", "/cast/" + p.closedCast.ToStr(), invalid, "")
    popScreen()
end sub

sub onPlayerUnauthorized()
    signOut()
end sub

' ---- Keys ----

function onKeyEvent(key as String, press as Boolean) as Boolean
    if not press or key <> "back" then return false
    if m.stack.Count() > 1
        popScreen()
        return true
    end if
    m.top.exitApp = true
    return true
end function
