sub init()
    m.theme = rwTheme()
    m.bg = m.top.findNode("bg")
    m.liveBar = m.top.findNode("liveBar")
    m.when = m.top.findNode("when")
    m.league = m.top.findNode("league")
    m.logoA = m.top.findNode("logoA")
    m.logoB = m.top.findNode("logoB")
    m.score = m.top.findNode("score")
    m.title = m.top.findNode("title")
    m.when.font = rwFont(22, true)
    m.league.font = rwFont(20, false)
    m.score.font = rwFont(30, true)
    m.title.font = rwFont(26, true)
end sub

sub onContent()
    c = m.top.itemContent
    if c = invalid then return
    m.title.text = c.title
    m.when.text = c.rwWhen
    m.league.text = c.rwLeague
    m.score.text = c.rwScore
    m.liveBar.visible = c.rwLive
    if c.rwLive
        m.when.color = m.theme.live
    else
        m.when.color = m.theme.muted
    end if
    m.logoA.uri = c.rwLogoA
    m.logoB.uri = c.rwLogoB
    m.logoB.visible = (c.rwLogoB <> "")
end sub

sub onFocus()
    if m.top.rowListHasFocus and m.top.focusPercent > 0.5
        m.bg.color = m.theme.raised
    else
        m.bg.color = m.theme.panel
    end if
end sub
