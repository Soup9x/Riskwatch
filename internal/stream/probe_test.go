package stream

import (
	"context"
	"errors"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
)

// countWriter counts bytes and signals once some arrived.
type countWriter struct {
	n    atomic.Int64
	some chan struct{}
	once atomic.Bool
}

func newCountWriter() *countWriter { return &countWriter{some: make(chan struct{})} }

func (w *countWriter) Write(p []byte) (int, error) {
	if w.n.Add(int64(len(p))) > 20_000 && w.once.CompareAndSwap(false, true) {
		close(w.some)
	}
	return len(p), nil
}

func TestProbe(t *testing.T) {
	up := &endless{}
	srv := httptest.NewServer(up)
	defer srv.Close()
	bus := events.New(50, nil)
	src := func(stream int64) Source {
		return Source{StreamID: stream, ProviderID: 1, ProviderName: "P", MaxConnections: 1, URL: srv.URL + "/x.ts"}
	}
	m := newTestManager(t, fakeResolver{1: {src(10)}, 2: {src(20)}, -10: {src(10)}, -20: {src(20)}}, bus)
	defer m.Close()
	ctx := context.Background()

	// Nobody plays stream 20 and opening isn't allowed.
	if _, err := m.Probe(ctx, 20, ProbeOptions{}, newCountWriter()); !errors.Is(err, ErrNotPlaying) {
		t.Fatalf("err = %v, want ErrNotPlaying", err)
	}

	// Someone watches channel 1 (stream 10): the probe shares that relay.
	a, err := m.Open(ctx, 1, viewerFor(1))
	if err != nil {
		t.Fatal(err)
	}
	pctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	w := newCountWriter()
	res, err := m.Probe(pctx, 10, ProbeOptions{Open: true}, w)
	cancel()
	if err != nil || !res.Shared || w.n.Load() == 0 || up.conns.Load() != 1 {
		t.Fatalf("shared probe: res=%+v err=%v bytes=%d conns=%d", res, err, w.n.Load(), up.conns.Load())
	}
	// The provider (limit 1) is busy: a probe of stream 20 can't open.
	if _, err := m.Probe(ctx, 20, ProbeOptions{Open: true}, newCountWriter()); !errors.Is(err, ErrProviderLimit) {
		t.Fatalf("err = %v, want ErrProviderLimit", err)
	}
	a.Close()
	waitFor(t, func() bool { s, _ := m.Snapshot(); return len(s) == 0 })

	// Free slot: the probe opens stream 20 on its own...
	pctx, cancel = context.WithCancel(ctx)
	defer cancel()
	w = newCountWriter()
	done := make(chan error, 1)
	go func() {
		_, err := m.Probe(pctx, 20, ProbeOptions{Open: true, Purpose: "picture check"}, w)
		done <- err
	}()
	<-w.some
	streams, used := m.Snapshot()
	if len(streams) != 1 || !streams[0].Checking || !streams[0].Lingering || len(streams[0].Viewers) != 0 || used[1] != 1 {
		t.Fatalf("snapshot = %+v used=%v", streams, used)
	}
	if got := streams[0].Checks; len(got) != 1 || got[0] != "picture check" {
		t.Errorf("checks = %v, want [picture check]", got)
	}
	// ...and gives the slot up as soon as a viewer needs it.
	b, err := m.Open(ctx, 1, viewerFor(2))
	if err != nil {
		t.Fatalf("viewer blocked by a probe: %v", err)
	}
	defer b.Close()
	select {
	case err := <-done:
		if err == nil || errors.Is(err, context.Canceled) {
			t.Fatalf("probe err = %v, want the relay's end", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("probe still running")
	}
	// Probes publish nothing.
	for _, e := range bus.Recent(50) {
		if d, _ := e.Data["channel_id"].(int64); d == -20 {
			t.Fatalf("probe published %+v", e)
		}
	}
}
