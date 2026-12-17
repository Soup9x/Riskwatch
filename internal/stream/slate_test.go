package stream

import (
	"context"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
)

// fakeSlates says streams in waiting show a waiting screen after a few
// bytes.
type fakeSlates struct {
	mu      sync.Mutex
	waiting map[int64]bool
	watched map[int64]int
}

func (f *fakeSlates) Watch(id int64) SlateWatch {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watched[id]++
	return &fakeWatch{f: f, id: id}
}

func (f *fakeSlates) set(id int64, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waiting[id] = on
}

type fakeWatch struct {
	f  *fakeSlates
	id int64
	n  atomic.Int64
}

func (w *fakeWatch) Write(p []byte) (int, error) { w.n.Add(int64(len(p))); return len(p), nil }
func (w *fakeWatch) Waiting() bool {
	w.f.mu.Lock()
	defer w.f.mu.Unlock()
	return w.f.waiting[w.id] && w.n.Load() > 20_000
}
func (w *fakeWatch) Close() {}

func (f *fakeSlates) count(id int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.watched[id]
}

func TestSlateFailsOver(t *testing.T) {
	up := &endless{}
	srv := httptest.NewServer(up)
	defer srv.Close()
	bus := events.New(50, nil)
	slates := &fakeSlates{waiting: map[int64]bool{10: true}, watched: map[int64]int{}}
	now := time.Now()
	var clock atomic.Int64
	m := NewManager(Options{Resolver: fakeResolver{1: {
		{StreamID: 10, StreamName: "Event 29", ProviderID: 1, ProviderName: "P", MaxConnections: 1, URL: srv.URL + "/10.ts"},
		{StreamID: 11, StreamName: "P+ 13", ProviderID: 1, ProviderName: "P", MaxConnections: 1, URL: srv.URL + "/11.ts"},
	}}, Events: bus, Linger: 50 * time.Millisecond, StartTimeout: 3 * time.Second, StallTimeout: time.Second,
		ChunkSize: 4096, BufferChunks: 16, Slates: slates,
		Now: func() time.Time { return now.Add(time.Duration(clock.Load())) }})
	defer m.Close()

	sub, err := m.Open(context.Background(), 1, viewerFor(1))
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	readSome(t, sub, 200_000)
	waitFor(t, func() bool { s, _ := m.Snapshot(); return len(s) == 1 && s[0].StreamID == 11 })
	if slates.count(10) != 1 {
		t.Fatalf("stream 10 watched %d times", slates.count(10))
	}

	// Both show the waiting screen: the relay stays on 11 ...
	slates.set(11, true)
	readSome(t, sub, 200_000)
	if s, _ := m.Snapshot(); len(s) != 1 || s[0].StreamID != 11 {
		t.Fatalf("left 11 with nowhere to go: %+v", s)
	}
	// ... until 10 is due for another look; 10 is live by then.
	slates.set(10, false)
	clock.Store(int64(SlateRetry + time.Second))
	readSome(t, sub, 200_000)
	waitFor(t, func() bool { s, _ := m.Snapshot(); return len(s) == 1 && s[0].StreamID == 10 })
	readSome(t, sub, 200_000)
	if s, _ := m.Snapshot(); s[0].StreamID != 10 {
		t.Fatalf("not settled on the live stream: %+v", s)
	}
	var saw bool
	for _, e := range bus.Recent(50) {
		if e.Type == events.StreamFailover && e.Data["waiting_screen"] == true {
			saw = true
		}
	}
	if !saw {
		t.Error("no failover event for the waiting screen")
	}
}
