package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
)

// fakeResolver serves fixed sources per channel.
type fakeResolver map[int64][]Source

func (f fakeResolver) ChannelSources(_ context.Context, id int64) (string, []Source, error) {
	s, ok := f[id]
	if !ok {
		return "", nil, ErrNotFound
	}
	return fmt.Sprintf("Channel %d", id), s, nil
}

// endless serves an endless byte stream and counts connections.
type endless struct {
	conns  atomic.Int32
	active atomic.Int32
}

func (e *endless) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.conns.Add(1)
	e.active.Add(1)
	defer e.active.Add(-1)
	w.Header().Set("Content-Type", "video/mp2t")
	chunk := bytes.Repeat([]byte{0x47}, 8192)
	rc := http.NewResponseController(w)
	for {
		if _, err := w.Write(chunk); err != nil {
			return
		}
		_ = rc.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func newTestManager(t *testing.T, res Resolver, bus *events.Bus) *Manager {
	t.Helper()
	m := NewManager(Options{Resolver: res, Events: bus, Linger: 50 * time.Millisecond, StartTimeout: 3 * time.Second,
		StallTimeout: time.Second, ChunkSize: 4096, BufferChunks: 16})
	return m
}

// readSome copies from sub until n bytes arrived.
func readSome(t *testing.T, sub *Subscription, n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	w := &limitWriter{limit: n}
	err := sub.Copy(ctx, w, nil)
	if !errors.Is(err, errEnough) {
		t.Fatalf("copy: %v after %d bytes", err, w.n)
	}
}

var errEnough = errors.New("enough")

type limitWriter struct{ n, limit int }

func (w *limitWriter) Write(p []byte) (int, error) {
	w.n += len(p)
	if w.n >= w.limit {
		return len(p), errEnough
	}
	return len(p), nil
}

func viewerFor(id int64) Viewer { return Viewer{UserID: id, Username: fmt.Sprintf("user%d", id)} }

func TestSharedConnection(t *testing.T) {
	up := &endless{}
	srv := httptest.NewServer(up)
	defer srv.Close()
	bus := events.New(50, nil)
	m := newTestManager(t, fakeResolver{1: {{StreamID: 10, ProviderID: 1, ProviderName: "P", MaxConnections: 1, URL: srv.URL + "/1.ts"}}}, bus)
	defer m.Close()

	ctx := context.Background()
	a, err := m.Open(ctx, 1, viewerFor(1))
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Open(ctx, 1, viewerFor(2))
	if err != nil {
		t.Fatal(err)
	}
	readSome(t, a, 50_000)
	readSome(t, b, 50_000)
	if got := up.conns.Load(); got != 1 {
		t.Errorf("upstream connections = %d, want 1 shared", got)
	}
	streams, used := m.Snapshot()
	if len(streams) != 1 || len(streams[0].Viewers) != 2 || used[1] != 1 {
		t.Fatalf("snapshot = %+v used=%v", streams, used)
	}
	a.Close()
	b.Close()
	// The relay lingers, then closes its upstream.
	waitFor(t, func() bool { s, _ := m.Snapshot(); return len(s) == 0 && up.active.Load() == 0 })

	var started int
	for _, e := range bus.Recent(0) {
		if e.Type == events.StreamStarted {
			started++
		}
	}
	if started != 2 {
		t.Errorf("stream.started events = %d, want 2", started)
	}
}

func TestFailover(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusBadGateway) }))
	defer bad.Close()
	up := &endless{}
	good := httptest.NewServer(up)
	defer good.Close()
	bus := events.New(50, nil)
	m := newTestManager(t, fakeResolver{1: {
		{StreamID: 1, ProviderID: 1, ProviderName: "Bad", URL: bad.URL + "/x.ts"},
		{StreamID: 2, ProviderID: 2, ProviderName: "Good", URL: good.URL + "/y.ts"},
	}}, bus)
	defer m.Close()
	sub, err := m.Open(context.Background(), 1, viewerFor(1))
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	readSome(t, sub, 20_000)
	streams, _ := m.Snapshot()
	if streams[0].ProviderName != "Good" || streams[0].Failovers != 1 {
		t.Errorf("stream = %+v", streams[0])
	}
	found := false
	for _, e := range bus.Recent(0) {
		if e.Type == events.StreamFailover {
			found = true
			if strings.Contains(fmt.Sprint(e.Data), bad.URL) {
				t.Errorf("event leaks the upstream URL: %v", e.Data)
			}
		}
	}
	if !found {
		t.Error("no failover event")
	}
}

func TestAllSourcesFail(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusNotFound) }))
	defer bad.Close()
	m := newTestManager(t, fakeResolver{1: {{StreamID: 1, ProviderID: 1, URL: bad.URL + "/secret-user/secret-pass/1.ts"}}}, nil)
	defer m.Close()
	_, err := m.Open(context.Background(), 1, viewerFor(1))
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error leaks the URL: %v", err)
	}
	if _, err := m.Open(context.Background(), 2, viewerFor(1)); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown channel err = %v", err)
	}
}

func TestProviderLimitAndPreemption(t *testing.T) {
	up := &endless{}
	srv := httptest.NewServer(up)
	defer srv.Close()
	src := func(id int64) []Source {
		return []Source{{StreamID: id, ProviderID: 7, ProviderName: "One", MaxConnections: 1, URL: fmt.Sprintf("%s/%d.ts", srv.URL, id)}}
	}
	bus := events.New(50, nil)
	m := newTestManager(t, fakeResolver{1: src(1), 2: src(2)}, bus)
	defer m.Close()
	m.opt.Linger = time.Hour // keep A lingering until preempted

	a, err := m.Open(context.Background(), 1, viewerFor(1))
	if err != nil {
		t.Fatal(err)
	}
	readSome(t, a, 10_000)
	if _, err := m.Open(context.Background(), 2, viewerFor(2)); !errors.Is(err, ErrProviderLimit) {
		t.Fatalf("second channel err = %v, want ErrProviderLimit", err)
	}
	// Once A has no viewers its lingering connection is handed over.
	a.Close()
	b, err := m.Open(context.Background(), 2, viewerFor(2))
	if err != nil {
		t.Fatalf("after A closed: %v", err)
	}
	defer b.Close()
	readSome(t, b, 10_000)
	streams, used := m.Snapshot()
	if len(streams) != 1 || streams[0].ChannelID != 2 || used[7] != 1 {
		t.Errorf("snapshot = %+v used=%v", streams, used)
	}
	hit := false
	for _, e := range bus.Recent(0) {
		hit = hit || e.Type == events.LimitProvider
	}
	if !hit {
		t.Error("no limit.provider event")
	}
}

func TestUserLimitAndKick(t *testing.T) {
	up := &endless{}
	srv := httptest.NewServer(up)
	defer srv.Close()
	res := fakeResolver{}
	for i := int64(1); i <= 2; i++ {
		res[i] = []Source{{StreamID: i, ProviderID: i, URL: fmt.Sprintf("%s/%d.ts", srv.URL, i)}}
	}
	m := newTestManager(t, res, nil)
	defer m.Close()
	v := Viewer{UserID: 3, Username: "kid", MaxStreams: 1}
	a, err := m.Open(context.Background(), 1, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Open(context.Background(), 2, v); !errors.Is(err, ErrUserLimit) {
		t.Fatalf("err = %v, want ErrUserLimit", err)
	}
	done := make(chan error, 1)
	go func() { done <- a.Copy(context.Background(), io.Discard, nil) }()
	time.Sleep(20 * time.Millisecond)
	m.KickUser(3)
	select {
	case err := <-done:
		if !errors.Is(err, ErrStopped) {
			t.Errorf("copy after kick = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("kick did not stop the viewer")
	}
	a.Close()
	b, err := m.Open(context.Background(), 2, v)
	if err != nil {
		t.Fatalf("after closing the first stream: %v", err)
	}
	b.Close()
}

func TestStallFailsOver(t *testing.T) {
	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		_, _ = w.Write(bytes.Repeat([]byte{1}, 5000))
		http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer stall.Close()
	up := &endless{}
	good := httptest.NewServer(up)
	defer good.Close()
	m := newTestManager(t, fakeResolver{1: {
		{StreamID: 1, ProviderID: 1, ProviderName: "Stall", URL: stall.URL + "/s.ts"},
		{StreamID: 2, ProviderID: 2, ProviderName: "Good", URL: good.URL + "/g.ts"},
	}}, nil)
	defer m.Close()
	m.opt.StallTimeout = 200 * time.Millisecond
	sub, err := m.Open(context.Background(), 1, viewerFor(1))
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	readSome(t, sub, 60_000)
	waitFor(t, func() bool { s, _ := m.Snapshot(); return len(s) == 1 && s[0].ProviderName == "Good" })
}

func TestHLSPassthrough(t *testing.T) {
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=100000\nlow/index.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=900000\nhigh/index.m3u8\n")
	})
	mux.HandleFunc("/high/index.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-mpegURL")
		_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:5\n#EXTINF:1,\nseg5.ts\n#EXTINF:1,\nseg6.ts\n#EXT-X-ENDLIST\n")
	})
	mux.HandleFunc("/high/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = io.WriteString(w, "["+strings.TrimPrefix(r.URL.Path, "/high/")+"]")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp, err := get(context.Background(), srv.Client(), srv.URL+"/master.m3u8", "")
	if err != nil {
		t.Fatal(err)
	}
	if !isPlaylist(resp) {
		t.Fatal("playlist not detected")
	}
	rc, err := newHLSReader(context.Background(), srv.Client(), "", resp)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "[seg5.ts][seg6.ts]" {
		t.Errorf("got %q", got)
	}
}

func TestParsePlaylist(t *testing.T) {
	base, _ := url.Parse("http://h.test/a/b.m3u8")
	tests := []struct {
		name, in string
		wantErr  error
		wantSegs int
		wantVar  string
	}{
		{"media", "#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:9\n#EXTINF:6,\n1.ts\n#EXTINF:6,\nhttp://cdn.test/2.ts\n", nil, 2, ""},
		{"master picks highest", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=5,RESOLUTION=1x1\nlo.m3u8\n#EXT-X-STREAM-INF:CODECS=\"a,b\",BANDWIDTH=50\nhi.m3u8\n", nil, 0, "http://h.test/a/hi.m3u8"},
		{"master prefers muxed audio", "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aud\",NAME=\"English\",URI=\"audio/en.m3u8\"\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=9000,AUDIO=\"aud\"\nvideo-only.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=3000\nmuxed.m3u8\n", nil, 0,
			"http://h.test/a/muxed.m3u8"},
		{"master audio group without URI is muxed", "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"Main\"\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=9000,AUDIO=\"a\"\nbig.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=3000\nsmall.m3u8\n", nil, 0,
			"http://h.test/a/big.m3u8"},
		{"encrypted", "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXTINF:6,\n1.ts\n", ErrUnsupportedHLS, 0, ""},
		{"key none ok", "#EXTM3U\n#EXT-X-KEY:METHOD=NONE\n#EXTINF:6,\n1.ts\n", nil, 1, ""},
		{"fmp4", "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n", ErrUnsupportedHLS, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pl, v, err := parsePlaylist(strings.NewReader(tt.in), base)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if tt.wantVar != "" {
				if v == nil || v.String() != tt.wantVar {
					t.Fatalf("variant = %v", v)
				}
				return
			}
			if len(pl.segments) != tt.wantSegs {
				t.Fatalf("segments = %d", len(pl.segments))
			}
		})
	}
	if _, _, err := parsePlaylist(strings.NewReader("<html>"), base); err == nil {
		t.Error("non-playlist accepted")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}
