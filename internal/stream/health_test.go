package stream

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/health"
)

// attempts collects what the proxy records.
type attempts struct {
	mu   sync.Mutex
	list []health.Attempt
}

func (a *attempts) Record(at health.Attempt) {
	a.mu.Lock()
	a.list = append(a.list, at)
	a.mu.Unlock()
}

func (a *attempts) get() []health.Attempt {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]health.Attempt(nil), a.list...)
}

func TestRecordsAttempts(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusBadGateway) }))
	defer bad.Close()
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
	rec := &attempts{}
	m := NewManager(Options{Resolver: fakeResolver{1: {
		{StreamID: 1, ProviderID: 1, URL: bad.URL + "/b.ts"},
		{StreamID: 2, ProviderID: 2, URL: stall.URL + "/s.ts"},
		{StreamID: 3, ProviderID: 3, URL: good.URL + "/g.ts"},
	}}, Linger: 20 * time.Millisecond, StartTimeout: 3 * time.Second, StallTimeout: 200 * time.Millisecond,
		ChunkSize: 4096, BufferChunks: 16, Health: rec})
	defer m.Close()
	sub, err := m.Open(context.Background(), 1, viewerFor(1))
	if err != nil {
		t.Fatal(err)
	}
	readSome(t, sub, 60_000)
	sub.Close()
	// The relay lingers, then stops: the good stream's attempt is recorded too.
	waitFor(t, func() bool { return len(rec.get()) == 3 })
	got := rec.get()
	want := []struct {
		id  int64
		end health.Ending
	}{{1, health.Failed}, {2, health.Stall}, {3, health.Stopped}}
	for i, w := range want {
		a := got[i]
		if a.StreamID != w.id || a.End != w.end {
			t.Errorf("attempt %d = stream %d end %d, want stream %d end %d", i, a.StreamID, a.End, w.id, w.end)
		}
	}
	if got[0].Startup != 0 || got[0].Played != 0 {
		t.Errorf("failed attempt has timings: %+v", got[0])
	}
	if got[1].Startup <= 0 || got[1].Played < 150*time.Millisecond {
		t.Errorf("stalled attempt timings: %+v", got[1])
	}
	if got[2].Startup <= 0 || got[2].Played <= 0 {
		t.Errorf("good attempt timings: %+v", got[2])
	}
}
