' Helpers shared by the scene, the screens and the tasks. Nothing here may
' create roUrlTransfer: the render thread can't (see http.brs).

' Colours from the web UI's theme (near-black with dark red accents).
function rwTheme() as Object
    return {
        bg: "0x0B0B0CFF"
        panel: "0x17171BFF"
        raised: "0x2A2A31FF"
        accent: "0xB91C1CFF"
        accentFg: "0xF87171FF"
        text: "0xF4F4F5FF"
        muted: "0x9CA3AFFF"
        faint: "0x6B7280FF"
        live: "0xEF4444FF"
    }
end function

' rwEscape percent-encodes s for a URL query (UTF-8).
function rwEscape(s as String) as String
    bytes = CreateObject("roByteArray")
    bytes.FromAsciiString(s)
    safe = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.~"
    hexDigits = "0123456789ABCDEF"
    out = ""
    for each b in bytes
        c = Chr(b)
        if b < 128 and Instr(1, safe, c) > 0
            out = out + c
        else
            out = out + "%" + Mid(hexDigits, Int(b / 16) + 1, 1) + Mid(hexDigits, (b mod 16) + 1, 1)
        end if
    end for
    return out
end function

' rwStr turns a JSON value into a string ("" for null).
function rwStr(v as Dynamic) as String
    if v = invalid then return ""
    t = Type(v)
    if t = "roString" or t = "String" then return v
    if t = "roInteger" or t = "Integer" or t = "roLongInteger" or t = "LongInteger" then return v.ToStr()
    if t = "roFloat" or t = "Float" or t = "roDouble" or t = "Double" then return Str(v).Trim()
    if t = "roBoolean" or t = "Boolean"
        if v then return "true"
        return "false"
    end if
    return ""
end function

' rwParseTime reads an RFC 3339 UTC time into seconds since 1970 (0 if none).
function rwParseTime(v as Dynamic) as Integer
    s = rwStr(v)
    if s = "" then return 0
    dot = Instr(1, s, ".")
    if dot > 0 then s = Left(s, dot - 1) + "Z"
    dt = CreateObject("roDateTime")
    dt.FromISO8601String(s)
    return dt.AsSeconds()
end function

function rwNow() as Integer
    return CreateObject("roDateTime").AsSeconds()
end function

' rwISO formats seconds since 1970 as an RFC 3339 UTC time.
function rwISO(secs as Integer) as String
    dt = CreateObject("roDateTime")
    dt.FromSeconds(secs)
    return dt.ToISOString()
end function

function rwLocal(secs as Integer) as Object
    dt = CreateObject("roDateTime")
    dt.FromSeconds(secs)
    dt.ToLocalTime()
    return dt
end function

' rwClock is a local 12-hour time like 7:05 PM.
function rwClock(secs as Integer) as String
    dt = rwLocal(secs)
    h = dt.GetHours()
    mins = dt.GetMinutes()
    suffix = "AM"
    if h >= 12 then suffix = "PM"
    h = h mod 12
    if h = 0 then h = 12
    mm = mins.ToStr()
    if mins < 10 then mm = "0" + mm
    return h.ToStr() + ":" + mm + " " + suffix
end function

' rwDayKey identifies the local calendar day of secs.
function rwDayKey(secs as Integer) as Integer
    dt = rwLocal(secs)
    return dt.GetYear() * 10000 + dt.GetMonth() * 100 + dt.GetDayOfMonth()
end function

function rwWeekday(secs as Integer) as String
    return rwLocal(secs).GetWeekday()
end function

' rwBaseURL tidies a typed server address: adds http:// and drops a
' trailing slash or /api/v1.
function rwBaseURL(raw as String) as String
    s = raw.Trim()
    if s = "" then return ""
    lower = LCase(s)
    if Left(lower, 7) <> "http://" and Left(lower, 8) <> "https://" then s = "http://" + s
    while Right(s, 1) = "/"
        s = Left(s, Len(s) - 1)
    end while
    if LCase(Right(s, 7)) = "/api/v1" then s = Left(s, Len(s) - 7)
    return s
end function

' rwDefaultServer is the address Riskwatch wrote into the package it served
' (pkg:/config.json), so most installs never type it.
function rwDefaultServer() as String
    text = ReadAsciiFile("pkg:/config.json")
    if text = "" then return ""
    cfg = ParseJson(text)
    if Type(cfg) <> "roAssociativeArray" then return ""
    return rwBaseURL(rwStr(cfg.server))
end function

function rwFont(size as Integer, bold as Boolean) as Object
    f = CreateObject("roSGNode", "Font")
    if bold
        f.uri = "font:BoldSystemFontFile"
    else
        f.uri = "font:SystemFontFile"
    end if
    f.size = size
    return f
end function
