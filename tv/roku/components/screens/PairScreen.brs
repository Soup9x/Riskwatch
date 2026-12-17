sub init()
    m.top.findNode("brand").font = rwFont(44, true)
    m.top.findNode("heading").font = rwFont(52, true)
    m.top.findNode("steps").font = rwFont(30, false)
    m.top.findNode("code").font = rwFont(96, true)
    m.top.findNode("url").font = rwFont(36, true)
    m.top.findNode("status").font = rwFont(28, false)
    m.top.findNode("server").font = rwFont(22, false)
    m.top.findNode("hint").font = rwFont(22, false)
    m.top.findNode("steps").text = "On your phone or computer, open Riskwatch, go to Account → TV apps (or the address below) and enter this code:"
    onChange()
end sub

sub onChange()
    code = m.top.code
    if code = "" then code = "…"
    m.top.findNode("code").text = code
    url = m.top.pairUrl
    q = Instr(1, url, "?")
    if q > 0 then url = Left(url, q - 1)
    m.top.findNode("url").text = url
    m.top.findNode("status").text = m.top.status
    m.top.findNode("server").text = "Server: " + m.top.server
end sub

function onKeyEvent(key as String, press as Boolean) as Boolean
    if press and key = "options"
        m.top.changeServer = true
        return true
    end if
    return false
end function
