sub init()
    m.list = m.top.findNode("list")
    m.top.findNode("heading").font = rwFont(44, true)
    m.top.findNode("note").font = rwFont(26, false)
    m.list.font = rwFont(30, false)
    m.list.focusedFont = rwFont(30, true)
    m.list.observeField("itemSelected", "onSelected")
    m.top.observeField("focusedChild", "onFocusChange")
end sub

sub onHeading()
    m.top.findNode("heading").text = m.top.heading
    m.top.findNode("note").text = m.top.note
end sub

sub onOptions()
    root = CreateObject("roSGNode", "ContentNode")
    for each o in m.top.options
        item = root.createChild("ContentNode")
        item.title = rwStr(o.label)
    end for
    m.list.content = root
end sub

sub onFocusChange()
    if m.top.hasFocus() then m.list.setFocus(true)
end sub

sub onSelected()
    m.top.chosen = m.list.itemSelected
end sub
