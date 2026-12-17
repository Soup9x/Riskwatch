' Riskwatch for Roku: a SceneGraph channel that signs in to a Riskwatch
' server with a pairing code and plays its channels and games over HLS.
sub Main(args as Dynamic)
    screen = CreateObject("roSGScreen")
    port = CreateObject("roMessagePort")
    screen.SetMessagePort(port)
    scene = screen.CreateScene("MainScene")
    screen.Show()
    scene.ObserveField("exitApp", port)
    while true
        msg = Wait(0, port)
        kind = Type(msg)
        if kind = "roSGScreenEvent"
            if msg.IsScreenClosed() then return
        else if kind = "roSGNodeEvent"
            if msg.GetField() = "exitApp" then return
        end if
    end while
end sub
