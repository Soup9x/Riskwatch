package verify

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/captions/captest"
	"github.com/Soup9x/Riskwatch/internal/stream"
)

type resolver map[int64]stream.Source

func (r resolver) ChannelSources(_ context.Context, id int64) (string, []stream.Source, error) {
	s, ok := r[id]
	if !ok {
		return "", nil, stream.ErrNotFound
	}
	return fmt.Sprint(id), []stream.Source{s}, nil
}

// TestThroughProxy runs real checks through the stream proxy: an upstream
// loops a caption stream, the checker opens it on the free connection,
// reads the captions and stops as soon as it is sure.
func TestThroughProxy(t *testing.T) {
	f := newFixture(t)
	ts := map[string][]byte{
		"/1.ts": captest.Stream(captest.Options{CC1: rightText + " " + rightText, BFrames: true}),
		"/2.ts": captest.Stream(captest.Options{Service1: wrongText + " " + wrongText}),
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := ts[r.URL.Path]
		rc := http.NewResponseController(w)
		for r.Context().Err() == nil {
			if _, err := w.Write(b); err != nil {
				return
			}
			_ = rc.Flush()
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer up.Close()
	src := func(id int64) stream.Source {
		return stream.Source{StreamID: id, ProviderID: 1, ProviderName: "Prov", MaxConnections: 2, URL: fmt.Sprintf("%s/%d.ts", up.URL, id)}
	}
	mgr := stream.NewManager(stream.Options{Resolver: resolver{-1: src(1), -2: src(2)}, StartTimeout: 3 * time.Second,
		ChunkSize: 4096, BufferChunks: 64})
	defer mgr.Close()

	start := time.Now()
	clock := func() time.Time { return now0.Add(time.Since(start)) }
	c := New(Options{DB: f.db, Store: f.store, Prober: mgr, Rosters: playersOnly{f.db}, Events: f.bus, Now: clock})
	defer c.Close()
	c.sampleFor = 20 * time.Second
	if _, err := f.db.Exec(`UPDATE providers SET max_connections = 2`); err != nil {
		t.Fatal(err)
	}
	// Two ticks: one check per provider at a time.
	for range 2 {
		if err := c.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		c.Wait()
	}
	if time.Since(start) > 15*time.Second {
		t.Errorf("checks didn't stop early: %v", time.Since(start))
	}
	if ck := f.check(t, 1); ck.Verdict != Match || ck.Shared {
		t.Fatalf("stream 1 = %+v", ck)
	}
	if ck := f.check(t, 2); ck.Verdict != Wrong || ck.DetectedEventID == nil || *ck.DetectedEventID != 11 {
		t.Fatalf("stream 2 = %+v", ck)
	}
	// Probe relays end with the check.
	waitGone := time.Now().Add(3 * time.Second)
	for {
		if s, _ := mgr.Snapshot(); len(s) == 0 {
			break
		}
		if time.Now().After(waitGone) {
			s, _ := mgr.Snapshot()
			t.Fatalf("relays left: %+v", s)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
