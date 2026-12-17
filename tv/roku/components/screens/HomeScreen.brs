sub init()
    m.rows = m.top.findNode("rows")
    m.msg = m.top.findNode("msg")
    m.clock = m.top.findNode("clock")
    m.top.findNode("brand").font = rwFont(44, true)
    m.clock.font = rwFont(30, false)
    m.msg.font = rwFont(30, false)
    m.top.findNode("hint").font = rwFont(22, false)
    m.rows.rowLabelFont = rwFont(30, true)
    m.rows.observeField("rowItemSelected", "onSelected")
    m.top.observeField("focusedChild", "onFocusChange")
    m.tick = m.top.findNode("tick")
    m.tick.observeField("fire", "onTick")
    m.tick.control = "start"
    onTick()
    m.msg.text = "Loading…"
end sub

sub onTick()
    m.clock.text = rwClock(rwNow())
end sub

sub onFocusChange()
    if m.top.hasFocus() then m.rows.setFocus(true)
end sub

sub onContent()
    c = m.top.content
    if c = invalid then return
    focus = m.rows.rowItemFocused
    hadContent = (m.rows.content <> invalid)
    m.rows.content = c
    if c.getChildCount() = 0
        m.msg.text = "Nothing to watch right now. Games show up here once a channel or feed carries them."
        return
    end if
    m.msg.text = ""
    ' Keep the place after a refresh.
    if hadContent and Type(focus) = "roArray" and focus.Count() = 2
        r = focus[0]
        if r >= 0 and r < c.getChildCount()
            col = focus[1]
            n = c.getChild(r).getChildCount()
            if col >= n then col = n - 1
            if col < 0 then col = 0
            m.rows.jumpToRowItem = [r, col]
        end if
    end if
end sub

sub onMessage()
    if m.top.message <> "" then m.msg.text = m.top.message
end sub

sub onSelected()
    sel = m.rows.rowItemSelected
    row = m.rows.content.getChild(sel[0])
    if row = invalid then return
    item = row.getChild(sel[1])
    if item <> invalid then m.top.selected = item
end sub

function onKeyEvent(key as String, press as Boolean) as Boolean
    if press and key = "options"
        m.top.menu = true
        return true
    end if
    return false
end function
