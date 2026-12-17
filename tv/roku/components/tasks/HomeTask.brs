' Builds the home screen: Live now, Up next, Later today, Tomorrow, My
' teams and Channels. Only games something carries are listed: the TV is
' for watching. Mirrors the web UI's rules (lib/sports.ts).

sub init()
    m.top.functionName = "work"
end sub

sub work()
    m.server = m.top.server
    m.key = m.top.key
    token = m.top.token
    if token = ""
        r = apiGet("/me/outputs")
        if r.code = 401 then return
        if r.code = 200 then token = rwStr(r.json.token)
    end if
    m.token = token

    spoilerFree = true
    r = apiGet("/me/sports")
    if r.code = 401 then return
    if r.code = 200 and r.json.spoiler_free = false then spoilerFree = false

    now = rwNow()
    root = CreateObject("roSGNode", "ContentNode")
    live = newRow("Live now")
    soon = newRow("Up next")
    later = newRow("Later today")
    tomorrow = newRow("Tomorrow")
    mine = newRow("My teams")
    channels = newRow("Channels")
    redzone = newRow("RedZone")
    today = rwDayKey(now)
    nextDay = rwDayKey(now + 86400)
    errText = ""

    window = "&from=" + rwEscape(rwISO(now - 12 * 3600)) + "&to=" + rwEscape(rwISO(now + 36 * 3600))
    r = apiGet("/sports/events?watch=true&limit=1000" + window)
    if r.code = 401 then return
    if r.code = 200
        for each ev in r.json.items
            item = eventItem(ev, now, spoilerFree)
            if item <> invalid
                start = rwParseTime(ev.start_at)
                if item.rwLive
                    live.appendChild(item)
                else if start > now and start <= now + 3600
                    soon.appendChild(item)
                else if start > now and rwDayKey(start) = today
                    later.appendChild(item)
                else if start > now and rwDayKey(start) = nextDay
                    tomorrow.appendChild(item)
                end if
            end if
        end for
    else
        errText = r.error
    end if

    window = "&from=" + rwEscape(rwISO(now - 12 * 3600)) + "&to=" + rwEscape(rwISO(now + 4 * 86400))
    r = apiGet("/sports/events?watch=true&followed=true&limit=200" + window)
    if r.code = 200
        for each ev in r.json.items
            item = eventItem(ev, now, spoilerFree)
            if item <> invalid and (item.rwLive or rwParseTime(ev.start_at) > now) then mine.appendChild(item)
        end for
    end if

    r = apiGet("/channels?state=live,regular&limit=1000")
    if r.code = 401 then return
    if r.code = 200
        for each ch in r.json.items
            isRedZone = false
            if type(ch.redzone) = "roBoolean" or type(ch.redzone) = "Boolean" then isRedZone = ch.redzone
            if ch.enabled = true
                ' RedZone channels play other channels' games: no streams of their own.
                if isRedZone
                    redzone.appendChild(channelItem(ch, now))
                else if ch.active_stream_count > 0
                    channels.appendChild(channelItem(ch, now))
                end if
            end if
        end for
    else if errText = ""
        errText = r.error
    end if

    for each row in [redzone, live, soon, later, tomorrow, mine, channels]
        if row.getChildCount() > 0 then root.appendChild(row)
    end for
    m.top.content = root
    m.top.result = { code: 200, error: errText, token: token }
end sub

function apiGet(path as String) as Object
    r = rwHttp(m.server, m.key, "GET", path, invalid)
    if r.code = 401 then m.top.result = { code: 401, error: r.error, token: "" }
    return r
end function

function newRow(title as String) as Object
    row = CreateObject("roSGNode", "ContentNode")
    row.title = title
    return row
end function

' logo routes a provider or league image through Riskwatch (/o/<token>/logo):
' the TV never contacts anyone else, and Roku posters can't send a key.
function logo(raw as Dynamic) as String
    s = rwStr(raw)
    if s = "" or m.token = "" then return ""
    return m.server + "/o/" + m.token + "/logo?url=" + rwEscape(s)
end function

' watchOptions lists what plays a game: its channels (event channels first,
' as the server sends them), then provider feeds, alternates last.
function watchOptions(ev as Object) as Object
    out = []
    if Type(ev.channels) = "roArray"
        for each ch in ev.channels
            label = rwStr(ch.name)
            if rwStr(ch.feed) <> "" then label = label + " · " + rwStr(ch.feed)
            if rwStr(ch.programme) <> "" and ch.kind = "guide" then label = label + " (" + rwStr(ch.programme) + ")"
            out.Push({ kind: "channel", id: ch.channel_id, label: label })
        end for
    end if
    if Type(ev.streams) = "roArray"
        for pass = 0 to 1
            for each s in ev.streams
                alt = (s.alternate = true)
                if (pass = 0 and not alt) or (pass = 1 and alt)
                    label = rwStr(s.feed)
                    if label = "" then label = rwStr(s.name)
                    prefix = "Feed: "
                    if alt then prefix = "Alternate: "
                    out.Push({ kind: "stream", id: s.stream_id, label: prefix + label + " (" + rwStr(s.provider_name) + ")" })
                end if
            end for
        end for
    end if
    return out
end function

function isLive(ev as Object, now as Integer) as Boolean
    status = rwStr(ev.status)
    start = rwParseTime(ev.start_at)
    ending = rwParseTime(ev.estimated_end)
    if status = "live" then return now < ending + 3 * 3600 ' the UI's STALE_LIVE
    if status = "scheduled" then return start <= now and now < ending
    return false
end function

function eventItem(ev as Object, now as Integer, spoilerFree as Boolean) as Dynamic
    status = rwStr(ev.status)
    if status = "postponed" or status = "canceled" then return invalid
    options = watchOptions(ev)
    if options.Count() = 0 then return invalid
    live = isLive(ev, now)
    start = rwParseTime(ev.start_at)
    if not live and start <= now then return invalid ' over

    item = CreateObject("roSGNode", "ContentNode")
    title = rwStr(ev.name)
    logoA = ""
    logoB = ""
    if Type(ev.home) = "roAssociativeArray" and Type(ev.away) = "roAssociativeArray"
        title = rwStr(ev.away.name) + " @ " + rwStr(ev.home.name)
        logoA = logo(ev.away.logo_url)
        logoB = logo(ev.home.logo_url)
    else if rwStr(ev.meeting) <> "" and rwStr(ev.session_label) <> ""
        title = rwStr(ev.meeting) + " - " + rwStr(ev.session_label)
    end if
    item.title = title

    whenText = ""
    if live
        whenText = "LIVE"
        if rwStr(ev.status_detail) <> "" then whenText = whenText + " · " + rwStr(ev.status_detail)
    else if ev.time_tbd = true
        whenText = "Time to be confirmed"
    else if rwDayKey(start) = rwDayKey(now)
        whenText = rwClock(start)
    else
        whenText = Left(rwWeekday(start), 3) + " " + rwClock(start)
    end if

    score = ""
    if not spoilerFree and (live or status = "final") and rwStr(ev.home_score) <> ""
        score = rwStr(ev.away_score) + " - " + rwStr(ev.home_score)
    end if
    league = rwStr(ev.league_abbreviation)
    if league = "" then league = rwStr(ev.league_name)

    item.addFields({
        rwKind: "event"
        rwLive: live
        rwWhen: whenText
        rwLeague: league
        rwScore: score
        rwLogoA: logoA
        rwLogoB: logoB
        rwOptions: options
    })
    return item
end function

function channelItem(ch as Object, now as Integer) as Object
    item = CreateObject("roSGNode", "ContentNode")
    item.title = rwStr(ch.name)
    whenText = ""
    if ch.number <> invalid then whenText = "Ch " + rwStr(ch.number)
    live = false
    ' An event channel is live from its game's start until its window ends.
    if Type(ch.auto) = "roAssociativeArray" and rwStr(ch.auto.kind) = "event"
        start = rwParseTime(ch.auto.starts_at)
        if start = 0 then start = rwParseTime(ch.auto.active_from)
        ending = rwParseTime(ch.auto.active_until)
        live = start > 0 and start <= now and now < ending
    end if
    if live then whenText = "LIVE · " + whenText
    item.addFields({
        rwKind: "channel"
        rwLive: live
        rwWhen: whenText
        rwLeague: rwStr(ch.group_name)
        rwScore: ""
        rwLogoA: logo(ch.logo_url)
        rwLogoB: ""
        rwOptions: [{ kind: "channel", id: ch.id, label: rwStr(ch.name) }]
    })
    return item
end function
