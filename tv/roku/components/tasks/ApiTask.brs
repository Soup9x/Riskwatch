sub init()
    m.top.functionName = "work"
end sub

sub work()
    req = m.top.request
    key = rwStr(req.key)
    res = rwHttp(rwStr(req.server), key, rwStr(req.method), rwStr(req.path), req.body)
    res.tag = req.tag
    m.top.response = res
end sub
