package stream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/cast/casttest"
	"github.com/Soup9x/Riskwatch/internal/events"
)

// tsServer serves a synthetic live TS (30 fps, a keyframe every 10
// frames) at real time, looping.
type tsServer struct {
	conns, active atomic.Int32
	start         int64
}

func (s *tsServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.conns.Add(1)
	s.active.Add(1)
	defer s.active.Add(-1)
	w.Header().Set("Content-Type", "video/mp2t")
	rc := http.NewResponseController(w)
	pts := s.start
	for {
		// A tenth of a second of video per write.
		b := casttest.Stream(3, 30, 10, pts)
		pts += 9000
		if _, err := w.Write(b); err != nil {
			return
		}
		_ = rc.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

type fakeDirector struct {
	id     int64
	target atomic.Int64
	mu     sync.Mutex
	onAir  []int64
	failed []int64
}

func (d *fakeDirector) Directed(_ context.Context, id int64) (string, bool, error) {
	return "RedZone", id == d.id, nil
}
func (d *fakeDirector) Target(context.Context, int64) int64  { return d.target.Load() }
func (d *fakeDirector) Preview(context.Context, int64) int64 { return d.target.Load() }
func (d *fakeDirector) OnAir(_, t int64) {
	d.mu.Lock()
	d.onAir = append(d.onAir, t)
	d.mu.Unlock()
}
func (d *fakeDirector) Failed(_, t int64) {
	d.mu.Lock()
	d.failed = append(d.failed, t)
	d.mu.Unlock()
}
func (d *fakeDirector) lastOnAir() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.onAir) == 0 {
		return -1
	}
	return d.onAir[len(d.onAir)-1]
}

// pidWriter checks the output is one continuous stream: only the splice
// PIDs, continuity counters without gaps.
type pidWriter struct {
	mu    sync.Mutex
	buf   []byte
	pids  map[int]bool
	cc    map[int]int
	errs  int
	bytes int
}

func (w *pidWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.bytes += len(p)
	w.buf = append(w.buf, p...)
	for len(w.buf) >= 188 {
		pkt := w.buf[:188]
		w.buf = w.buf[188:]
		pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
		w.pids[pid] = true
		if pkt[3]&0x10 != 0 {
			c := int(pkt[3] & 0x0f)
			if l, ok := w.cc[pid]; ok && c != (l+1)&0x0f {
				w.errs++
			}
			w.cc[pid] = c
		}
	}
	return len(p), nil
}

func (w *pidWriter) total() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bytes
}

func TestDirectedChannelCuts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sameLimit bool // both games on one provider with one connection
	}{
		{"seamless", false},
		{"close first at the limit", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := &tsServer{start: 1000}, &tsServer{start: 5_000_000}
			sa, sb := httptest.NewServer(a), httptest.NewServer(b)
			defer sa.Close()
			defer sb.Close()
			provB := int64(2)
			if tc.sameLimit {
				provB = 1
			}
			res := fakeResolver{
				1: {{StreamID: 11, ProviderID: 1, ProviderName: "P1", MaxConnections: 1, URL: sa.URL + "/a.ts"}},
				2: {{StreamID: 22, ProviderID: provB, ProviderName: "P2", MaxConnections: 1, URL: sb.URL + "/b.ts"}},
			}
			d := &fakeDirector{id: 100}
			d.target.Store(1)
			m := NewManager(Options{Resolver: res, Events: events.New(50, nil), Linger: 50 * time.Millisecond,
				StartTimeout: 3 * time.Second, StallTimeout: 2 * time.Second, ChunkSize: 4096, BufferChunks: 256, Director: d})
			defer m.Close()

			sub, err := m.Open(context.Background(), 100, viewerFor(7))
			if err != nil {
				t.Fatal(err)
			}
			w := &pidWriter{pids: map[int]bool{}, cc: map[int]int{}}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { _ = sub.Copy(ctx, w, nil); close(done) }()

			waitFor(t, func() bool { return d.lastOnAir() == 1 && w.total() > 20_000 })
			d.target.Store(2)
			waitFor(t, func() bool { return d.lastOnAir() == 2 })
			before := w.total()
			waitFor(t, func() bool { return w.total() > before+20_000 })
			// Game 1's relay lets go of its connection.
			waitFor(t, func() bool { return a.active.Load() == 0 })
			// The target it shows says so, so the dashboard can name who watches.
			streams, _ := m.Snapshot()
			fed := false
			for _, s := range streams {
				for _, f := range s.Feeds {
					if f.RedZone && f.ChannelID == 100 && s.ChannelID == 2 {
						fed = true
					}
				}
			}
			if !fed {
				t.Errorf("game 2's relay doesn't feed the RedZone channel: %+v", streams)
			}

			cancel()
			<-done
			sub.Close()
			w.mu.Lock()
			defer w.mu.Unlock()
			for pid := range w.pids {
				switch pid {
				case 0, 0x1000, 0x100, 0x101:
				default:
					t.Errorf("unexpected PID %#x in the output", pid)
				}
			}
			if w.errs != 0 {
				t.Errorf("%d continuity errors", w.errs)
			}
			d.mu.Lock()
			if len(d.failed) != 0 {
				t.Errorf("failed targets %v", d.failed)
			}
			d.mu.Unlock()
			// The user counts once, whatever the relay reads.
			streams, _ = m.Snapshot()
			for _, s := range streams {
				for _, v := range s.Viewers {
					if v.Username == directedViewer.Username {
						t.Errorf("internal viewer listed on %s", s.ChannelName)
					}
				}
			}
		})
	}
}

func TestDirectedChannelWithoutGame(t *testing.T) {
	d := &fakeDirector{id: 100}
	m := NewManager(Options{Resolver: fakeResolver{}, Events: events.New(50, nil), StartTimeout: time.Second, Director: d})
	defer m.Close()
	if _, err := m.Open(context.Background(), 100, viewerFor(1)); err == nil {
		t.Fatal("want an error with no game to show")
	}
}
