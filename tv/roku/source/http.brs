' rwHttp calls the Riskwatch API. Tasks only: roUrlTransfer can't be
' created on the render thread.
function rwHttp(server as String, key as String, method as String, path as String, body as Dynamic) as Object
    res = { code: 0, json: invalid, error: "" }
    ut = CreateObject("roUrlTransfer")
    port = CreateObject("roMessagePort")
    ut.SetMessagePort(port)
    url = server + "/api/v1" + path
    ut.SetUrl(url)
    if LCase(Left(url, 6)) = "https:"
        ut.SetCertificatesFile("common:/certs/ca-bundle.crt")
        ut.InitClientCertificates()
    end if
    ut.EnableEncodings(true)
    ut.RetainBodyOnError(true)
    ut.AddHeader("Accept", "application/json")
    if key <> "" then ut.AddHeader("Authorization", "Bearer " + key)
    ut.SetRequest(method)
    started = false
    if method = "GET"
        started = ut.AsyncGetToString()
    else
        ut.AddHeader("Content-Type", "application/json")
        payload = "{}"
        if body <> invalid then payload = FormatJson(body)
        started = ut.AsyncPostFromString(payload)
    end if
    if not started
        res.error = "The request could not start."
        return res
    end if
    msg = Wait(30000, port)
    if Type(msg) <> "roUrlEvent"
        ut.AsyncCancel()
        res.error = "The server did not answer in time."
        return res
    end if
    res.code = msg.GetResponseCode()
    text = msg.GetString()
    if text <> "" then res.json = ParseJson(text)
    if res.code < 0
        res.error = "Can't reach the server (" + msg.GetFailureReason() + ")."
    else if res.code >= 400
        res.error = "The server answered " + res.code.ToStr() + "."
        if Type(res.json) = "roAssociativeArray" and Type(res.json.error) = "roAssociativeArray"
            res.error = rwStr(res.json.error.message)
        end if
    end if
    return res
end function
