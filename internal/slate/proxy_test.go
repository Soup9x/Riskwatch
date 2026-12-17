package slate

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/quality"
	"github.com/Soup9x/Riskwatch/internal/stream"
)

type resolver map[int64][]stream.Source

func (r resolver) ChannelSources(_ context.Context, id int64) (string, []stream.Source, error) {
	s, ok := r[id]
	if !ok {
		return "", nil, stream.ErrNotFound
	}
	return "ch", s, nil
}

// loop serves a TS file over and over.
func loop(t *testing.T, name string) http.HandlerFunc {
	data, err := os.ReadFile("../quality/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		for {
			for off := 0; off < len(data); off += 188 * 50 {
				if _, err := w.Write(data[off:min(off+188*50, len(data))]); err != nil {
					return
				}
				_ = rc.Flush()
				select {
				case <-r.Context().Done():
					return
				case <-time.After(time.Millisecond):
				}
			}
		}
	}
}

// TestProxyLeavesWaitingScreen: a channel whose first stream shows a
// learned waiting screen plays its second stream; a recheck notices when
// the first one goes live.
func TestProxyLeavesWaitingScreen(t *testing.T) {
	s, conn, c := newStore(t)
	ctx := context.Background()
	// Learn the slate the way the player's button does.
	data, _ := os.ReadFile("../quality/testdata/still_slate.ts")
	w := quality.NewWatcher(s, 3)
	_, _ = w.Write(data)
	w.Close()
	if n, err := s.Teach(ctx, 3); err != nil || n == 0 {
		t.Fatalf("teach: %d %v", n, err)
	}

	mux := http.NewServeMux()
	mux.Handle("/slate.ts", loop(t, "still_slate.ts"))
	mux.Handle("/game.ts", loop(t, "motion_game.ts"))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	m := stream.NewManager(stream.Options{Resolver: resolver{
		1:  {{StreamID: 1, ProviderID: 1, MaxConnections: 2, URL: srv.URL + "/slate.ts"}, {StreamID: 2, ProviderID: 1, MaxConnections: 2, URL: srv.URL + "/game.ts"}},
		-1: {{StreamID: 1, ProviderID: 1, MaxConnections: 2, URL: srv.URL + "/game.ts"}}, // relabelled: live now
	}, Slates: s, Linger: 20 * time.Millisecond})
	defer m.Close()

	sub, err := m.Open(ctx, 1, stream.Viewer{UserID: 1, Username: "u"})
	if err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	go func() { _ = sub.Copy(cctx, io.Discard, nil) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		snap, _ := m.Snapshot()
		if len(snap) == 1 && snap[0].StreamID == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still on %+v", snap)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	sub.Close()
	s.Flush()
	if got, _ := Waiting(ctx, conn, c.now(), []int64{1, 2}); !got[1] || got[2] {
		t.Fatalf("waiting %v", got)
	}

	// Stream 1 belongs to an event channel on air; 6 minutes later it is
	// due for a recheck, which finds the game.
	now := c.now()
	exec(t, conn, `INSERT INTO channel_auto (channel_id, kind, auto_key, active_from, active_until, updated_at)
		VALUES (1, 'event', 'e:1', ?, ?, ?)`, now.Add(-time.Hour), now.Add(3*time.Hour), now)
	c.add(6 * time.Minute)
	ch := NewChecker(CheckerOptions{DB: conn, Prober: m, Open: func() bool { return true }, Now: c.now})
	ch.probe = 2 * time.Second
	defer ch.Close()
	list, err := ch.due(ctx)
	if err != nil || len(list) != 1 || list[0].streamID != 1 {
		t.Fatalf("due %+v %v", list, err)
	}
	if err := ch.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	ch.Wait()
	s.Flush()
	if got, _ := Waiting(ctx, conn, c.now(), []int64{1}); got[1] {
		t.Fatal("recheck didn't clear the waiting status")
	}
	if list, _ := ch.due(ctx); len(list) != 0 {
		t.Fatalf("still due: %+v", list)
	}
}
