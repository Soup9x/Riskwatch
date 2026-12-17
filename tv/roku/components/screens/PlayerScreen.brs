' The server's relay already fails over between a channel's streams, so the
' player only reconnects when its HLS stops (up to 3 times in a row; 30 s of
' play resets the count). OK tries again after that.

sub init()
    m.video = m.top.findNode("video")
    m.overlay = m.top.findNode("overlay")
    m.title = m.top.findNode("title")
    m.msg = m.top.findNode("msg")
    m.title.font = rwFont(36, true)
    m.msg.font = rwFont(28, false)
    m.video.observeField("state", "onState")
    m.top.observeField("focusedChild", "onFocusChange")
    m.retries = 0
    m.playingSince = 0
    m.tasks = []
    m.failed = false
end sub

sub onFocusChange()
    if m.top.hasFocus() then m.video.setFocus(true)
end sub

sub onTarget()
    m.title.text = rwStr(m.top.target.label)
    startCast()
end sub

sub show(text as String)
    m.msg.text = text
    m.overlay.visible = true
end sub

function api(method as String, path as String, body as Dynamic, callback as String) as Object
    t = CreateObject("roSGNode", "ApiTask")
    if callback <> "" then t.observeField("response", callback)
    t.request = { server: m.top.server, key: m.top.key, method: method, path: path, body: body }
    t.control = "RUN"
    m.tasks.Push(t)
    if m.tasks.Count() > 8 then m.tasks.Shift()
    return t
end function

sub startCast()
    m.failed = false
    show("Starting…")
    tgt = m.top.target
    api("POST", "/cast", { kind: tgt.kind, id: tgt.id, client: "tv" }, "onCast")
end sub

sub stopCast()
    if m.top.castId > 0 then api("DELETE", "/cast/" + m.top.castId.ToStr(), invalid, "")
    m.top.castId = 0
end sub

sub onCast(event as Object)
    res = event.getData()
    if res.code = 401
        m.top.unauthorized = true
        return
    end if
    if res.code <> 201 or Type(res.json) <> "roAssociativeArray"
        m.failed = true
        show(res.error + Chr(10) + "Press OK to try again, or Back.")
        return
    end if
    m.top.castId = res.json.id
    c = CreateObject("roSGNode", "ContentNode")
    c.url = rwStr(res.json.url)
    c.streamFormat = "hls"
    c.title = rwStr(m.top.target.label)
    c.live = true
    m.video.content = c
    m.video.control = "play"
end sub

sub onState()
    state = m.video.state
    if state = "playing"
        m.overlay.visible = false
        m.playingSince = rwNow()
    else if state = "buffering" and not m.overlay.visible and m.playingSince = 0
        show("Starting…")
    else if state = "error" or state = "finished"
        if m.playingSince > 0 and rwNow() - m.playingSince >= 30 then m.retries = 0
        m.playingSince = 0
        stopCast()
        if m.retries < 3
            m.retries = m.retries + 1
            show("Reconnecting…")
            startCast()
        else
            m.failed = true
            reason = m.video.errorMsg
            if state = "finished" or reason = "" then reason = "The stream stopped."
            show(reason + Chr(10) + "Press OK to try again, or Back.")
        end if
    end if
end sub

function onKeyEvent(key as String, press as Boolean) as Boolean
    if not press then return false
    if key = "back"
        m.video.control = "stop"
        ' The scene releases the cast: this screen is gone a moment later.
        m.top.closedCast = m.top.castId
        m.top.castId = 0
        m.top.closed = true
        return true
    end if
    if key = "OK" and m.failed
        m.retries = 0
        startCast()
        return true
    end if
    return false
end function
