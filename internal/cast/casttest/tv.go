package casttest

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"sync"
)

// FakeTV is a Chromecast speaking just enough of the Cast v2 protocol for
// Riskwatch's client: it launches the Default Media Receiver, loads media
// and stops. Its wire format is written independently of the client's.
type FakeTV struct {
	FailLoad bool

	mu      sync.Mutex
	playing string
	running bool
	stopped int
	loads   int
	title   string
}

// Playing is the URL the TV plays ("" when stopped).
func (tv *FakeTV) Playing() string {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	return tv.playing
}

// Title is the last loaded media's title.
func (tv *FakeTV) Title() string {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	return tv.title
}

// Stopped counts STOP requests that ended the player.
func (tv *FakeTV) Stopped() int {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	return tv.stopped
}

// Dial connects to the fake (use as cast.Chromecast.Dial).
func (tv *FakeTV) Dial(context.Context, string) (net.Conn, error) {
	client, server := net.Pipe()
	go tv.serve(server)
	return client, nil
}

type tvMsg struct{ src, dest, ns, payload string }

func readMsg(r *bufio.Reader) (tvMsg, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return tvMsg{}, err
	}
	body := make([]byte, binary.BigEndian.Uint32(head[:]))
	if _, err := io.ReadFull(r, body); err != nil {
		return tvMsg{}, err
	}
	var m tvMsg
	for len(body) > 0 {
		key, n := binary.Uvarint(body)
		body = body[n:]
		if key&7 == 0 {
			_, n = binary.Uvarint(body)
			body = body[n:]
			continue
		}
		l64, n := binary.Uvarint(body)
		l := int(l64) //nolint:gosec // test fake
		v := string(body[n : n+l])
		body = body[n+l:]
		switch key >> 3 {
		case 2:
			m.src = v
		case 3:
			m.dest = v
		case 4:
			m.ns = v
		case 6:
			m.payload = v
		}
	}
	return m, nil
}

func frame(src, dest, ns string, v any) []byte {
	p, _ := json.Marshal(v)
	var b []byte
	b = append(b, 0x08, 0x00)
	for _, f := range []struct {
		tag byte
		s   string
	}{{2<<3 | 2, src}, {3<<3 | 2, dest}, {4<<3 | 2, ns}} {
		b = append(b, f.tag)
		b = binary.AppendUvarint(b, uint64(len(f.s)))
		b = append(b, f.s...)
	}
	b = append(b, 0x28, 0x00, 6<<3|2)
	b = binary.AppendUvarint(b, uint64(len(p)))
	b = append(b, p...)
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...) //nolint:gosec // test fake
}

const (
	nsReceiver  = "urn:x-cast:com.google.cast.receiver"
	nsMedia     = "urn:x-cast:com.google.cast.media"
	nsHeartbeat = "urn:x-cast:com.google.cast.tp.heartbeat"
)

func (tv *FakeTV) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	// A pipe has no buffer, unlike TCP: write from a goroutine so the
	// client's replies (PONG) never deadlock with ours.
	out := make(chan []byte, 64)
	defer close(out)
	go func() {
		for f := range out {
			_, _ = c.Write(f)
		}
	}()
	r := bufio.NewReader(c)
	var sender string
	send := func(src, ns string, v any) { out <- frame(src, sender, ns, v) }
	status := func(id int) {
		apps := []map[string]string{}
		tv.mu.Lock()
		if tv.running {
			apps = append(apps, map[string]string{"appId": "CC1AD845", "sessionId": "sess-1", "transportId": "web-7"})
		}
		tv.mu.Unlock()
		send("receiver-0", nsReceiver, map[string]any{"type": "RECEIVER_STATUS", "requestId": id, "status": map[string]any{"applications": apps}})
	}
	for {
		m, err := readMsg(r)
		if err != nil {
			return
		}
		sender = m.src
		var p struct {
			Type      string `json:"type"`
			RequestID int    `json:"requestId"`
			SessionID string `json:"sessionId"`
			Media     struct {
				ContentID   string `json:"contentId"`
				ContentType string `json:"contentType"`
				StreamType  string `json:"streamType"`
				Metadata    struct {
					Title string `json:"title"`
				} `json:"metadata"`
			} `json:"media"`
		}
		_ = json.Unmarshal([]byte(m.payload), &p)
		switch {
		case p.Type == "LAUNCH":
			send("receiver-0", nsHeartbeat, map[string]string{"type": "PING"})
			status(0) // an unrelated status first
			tv.mu.Lock()
			tv.running = true
			tv.mu.Unlock()
			status(p.RequestID)
		case p.Type == "GET_STATUS" && m.ns == nsReceiver:
			status(p.RequestID)
		case p.Type == "GET_STATUS" && m.ns == nsMedia:
			tv.mu.Lock()
			st := []map[string]any{{"mediaSessionId": 1, "media": map[string]string{"contentId": tv.playing}}}
			tv.mu.Unlock()
			send("web-7", nsMedia, map[string]any{"type": "MEDIA_STATUS", "requestId": p.RequestID, "status": st})
		case p.Type == "LOAD":
			if tv.FailLoad || p.SessionID != "sess-1" || p.Media.ContentType != "application/x-mpegurl" || p.Media.StreamType != "LIVE" || m.dest != "web-7" {
				send("web-7", nsMedia, map[string]any{"type": "LOAD_FAILED", "requestId": p.RequestID})
				continue
			}
			tv.mu.Lock()
			tv.playing, tv.title = p.Media.ContentID, p.Media.Metadata.Title
			tv.loads++
			tv.mu.Unlock()
			send("web-7", nsMedia, map[string]any{"type": "MEDIA_STATUS", "requestId": p.RequestID, "status": []any{}})
		case p.Type == "STOP" && p.SessionID == "sess-1":
			tv.mu.Lock()
			tv.stopped++
			tv.running, tv.playing = false, ""
			tv.mu.Unlock()
		}
	}
}
