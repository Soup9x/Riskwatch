package cast

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/cast/casttest"
)

func collect(t *testing.T, data []byte, chunk int, target time.Duration) []Segment {
	t.Helper()
	var got []Segment
	s := NewSegmenter(SegmenterOptions{Target: target, OnSegment: func(g Segment) { got = append(got, g) }})
	for len(data) > 0 {
		n := min(chunk, len(data))
		_, _ = s.Write(data[:n])
		data = data[n:]
	}
	return got
}

func TestSegmenterCutsAtKeyframes(t *testing.T) {
	cases := []struct {
		name  string
		data  []byte
		chunk int
		want  int
		dur   time.Duration
	}{
		// 25 fps, a keyframe every second, 3 s target: 3 s segments.
		{"aligned", casttest.Stream(25*10, 25, 25, 1000), 188, 3, 3 * time.Second},
		{"odd chunks", casttest.Stream(25*10, 25, 25, 1000), 1000, 3, 3 * time.Second},
		// A keyframe every 2 s: cuts at 4 s.
		{"long gop", casttest.Stream(25*13, 25, 50, 1000), 4096, 3, 4 * time.Second},
		// The clock wraps mid-stream; durations stay right.
		{"pts wrap", casttest.Stream(25*10, 25, 25, ptsWrap-ptsHz*4), 188, 3, 3 * time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := collect(t, c.data, c.chunk, 3*time.Second)
			if len(got) != c.want {
				t.Fatalf("segments = %d, want %d", len(got), c.want)
			}
			for i, g := range got {
				if g.Seq != int64(i) {
					t.Errorf("seq %d = %d", i, g.Seq)
				}
				if g.Duration != c.dur {
					t.Errorf("segment %d lasts %v, want %v", i, g.Duration, c.dur)
				}
				if len(g.Data)%tsPacket != 0 {
					t.Fatalf("segment %d is %d bytes, not whole packets", i, len(g.Data))
				}
				// Each segment decodes on its own: PAT, PMT, then a keyframe.
				if !bytes.Equal(g.Data[:tsPacket], casttest.PAT()) || !bytes.Equal(g.Data[tsPacket:2*tsPacket], casttest.PMT(true)) {
					t.Errorf("segment %d doesn't start with PAT and PMT", i)
				}
				first := g.Data[2*tsPacket : 3*tsPacket]
				if !bytes.Contains(first, []byte{0, 0, 0, 1, 0x65}) {
					t.Errorf("segment %d doesn't start at a keyframe", i)
				}
			}
		})
	}
}

func TestSegmenterSkipsUntilTablesAndKeyframe(t *testing.T) {
	// Garbage, a frame before any tables, then a stream starting mid-GOP.
	var b bytes.Buffer
	b.WriteString("not ts")
	b.Write(casttest.Packet(casttest.VideoPID, true, false, casttest.PES(0, []byte{0, 0, 1, 0x65})))
	s := casttest.Stream(25*8, 25, 25, 0)
	// Drop the first keyframe's packets: start 5 frames in, after the tables.
	b.Write(s[:2*tsPacket])
	b.Write(s[2*tsPacket+5*2*tsPacket:])
	got := collect(t, b.Bytes(), 777, 3*time.Second)
	if len(got) != 2 {
		t.Fatalf("segments = %d, want 2", len(got))
	}
	if !bytes.Contains(got[0].Data[2*tsPacket:3*tsPacket], []byte{0, 0, 0, 1, 0x65}) {
		t.Error("first segment doesn't start at a keyframe")
	}
}

func TestSegmenterRandomAccessFlagAndAudioOnly(t *testing.T) {
	// Keyframes marked only by the adaptation field's random access flag.
	var b bytes.Buffer
	b.Write(casttest.PAT())
	b.Write(casttest.PMT(true))
	for i := range 25 * 7 {
		pts := int64(i) * ptsHz / 25
		b.Write(casttest.Packet(casttest.VideoPID, true, i%25 == 0, casttest.PES(pts, []byte{0xff, 0xff})))
	}
	if got := collect(t, b.Bytes(), 188, 3*time.Second); len(got) != 2 {
		t.Errorf("random access: segments = %d, want 2", len(got))
	}

	// Audio only: any audio frame can start a segment.
	b.Reset()
	b.Write(casttest.PAT())
	b.Write(casttest.PMT(false))
	for i := range 50 * 7 {
		pts := int64(i) * ptsHz / 50
		b.Write(casttest.Packet(casttest.AudioPID, true, false, casttest.PES(pts, []byte{0xff, 0xf1})))
	}
	if got := collect(t, b.Bytes(), 188, 3*time.Second); len(got) != 2 {
		t.Errorf("audio only: segments = %d, want 2", len(got))
	}
}

func TestSegmenterNoKeyframesStillCuts(t *testing.T) {
	// Only the first frame is a keyframe: cuts are forced after 4 targets.
	got := collect(t, casttest.Stream(25*30, 25, 1<<30, 0), 188, 2*time.Second)
	if len(got) != 3 {
		t.Fatalf("segments = %d, want 3", len(got))
	}
	if got[0].Duration != 8*time.Second {
		t.Errorf("forced cut after %v, want 8s", got[0].Duration)
	}
}

// fakeSource plays data, then waits for ctx (a live stream) or ends.
type fakeSource struct {
	data   []byte
	end    bool
	mu     sync.Mutex
	closed bool
}

func (f *fakeSource) Copy(ctx context.Context, w io.Writer, _ func() error) error {
	for p := f.data; len(p) > 0; {
		n := min(4096, len(p))
		if _, err := w.Write(p[:n]); err != nil {
			return err
		}
		p = p[n:]
	}
	if f.end {
		return errors.New("upstream gone")
	}
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeSource) Close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
}

func (f *fakeSource) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func segURL(seq int64) string { return fmt.Sprintf("%d.ts", seq) }

func TestSessionPlaylistAndSegments(t *testing.T) {
	m := NewManager(Options{Target: 2 * time.Second, Keep: 5})
	src := &fakeSource{data: casttest.Stream(25*20, 25, 25, 0)}
	opened := 0
	s, err := m.Create(7, "Game", func(context.Context) (Source, error) {
		opened++
		return src, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.State() != "pending" || opened != 0 {
		t.Fatal("a new cast must not open its stream before the TV asks")
	}
	if m.Get(s.Token) != s || m.Get("short") != nil {
		t.Fatal("Get by token")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var pl string
	// Wait until the fake source has been fully segmented.
	for {
		pl, err = s.Playlist(ctx, segURL)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(pl, "8.ts") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if opened != 1 {
		t.Errorf("opened %d times", opened)
	}
	// 20 s in 2 s segments: 9 finished (the last is still open); Keep 5,
	// the playlist hides the oldest two.
	want := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:6\n" +
		"#EXTINF:2.000,\n6.ts\n#EXTINF:2.000,\n7.ts\n#EXTINF:2.000,\n8.ts\n"
	if pl != want {
		t.Errorf("playlist:\n%s\nwant:\n%s", pl, want)
	}
	if _, err := s.Segment(4); err != nil {
		t.Errorf("a hidden segment stays fetchable: %v", err)
	}
	if _, err := s.Segment(1); !errors.Is(err, ErrGone) {
		t.Errorf("old segment: %v", err)
	}
	data, err := s.Segment(8)
	if err != nil || len(data) == 0 {
		t.Fatalf("segment 8: %v", err)
	}
	if !m.Stop(7, s.ID) || m.Count() != 0 {
		t.Fatal("stop")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !src.isClosed() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !src.isClosed() {
		t.Error("stopping a cast must release its stream")
	}
	if _, err := s.Playlist(ctx, segURL); !errors.Is(err, ErrEnded) {
		t.Errorf("after stop: %v", err)
	}
}

func TestSessionEndedStreamAddsEndList(t *testing.T) {
	m := NewManager(Options{Target: 2 * time.Second})
	src := &fakeSource{data: casttest.Stream(25*7, 25, 25, 0), end: true}
	s, _ := m.Create(1, "", func(context.Context) (Source, error) { return src, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		pl, err := s.Playlist(ctx, segURL)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(pl, "#EXT-X-ENDLIST\n") {
			// The last, unfinished segment is flushed when the stream ends.
			if !strings.Contains(pl, "3.ts") {
				t.Errorf("flushed segment missing:\n%s", pl)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSessionFailedOpenRetries(t *testing.T) {
	m := NewManager(Options{})
	calls := 0
	s, _ := m.Create(1, "", func(context.Context) (Source, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("provider full")
		}
		return &fakeSource{data: casttest.Stream(25*10, 25, 25, 0)}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.Playlist(ctx, segURL); err == nil || err.Error() != "provider full" {
		t.Fatalf("first open: %v", err)
	}
	if s.State() != "pending" {
		t.Fatalf("state %s", s.State())
	}
	if _, err := s.Playlist(ctx, segURL); err != nil {
		t.Fatalf("retry: %v", err)
	}
	s.Stop()
}

func TestManagerLimitsAndExpiry(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	m := NewManager(Options{PerUser: 2, StartWithin: 20 * time.Millisecond, Idle: 20 * time.Millisecond, Now: clock})
	never := func(context.Context) (Source, error) { return nil, errors.New("unused") }
	a, _ := m.Create(1, "", never)
	b, _ := m.Create(1, "", never)
	other, _ := m.Create(2, "", never)
	c, _ := m.Create(1, "", never)
	if m.Get(a.Token) != nil || m.Get(b.Token) == nil || m.Get(c.Token) == nil {
		t.Error("a third cast must end the user's oldest")
	}
	if m.Stop(1, other.ID) {
		t.Error("a user can't stop someone else's cast")
	}
	m.StopUser(2)
	if m.Get(other.Token) != nil {
		t.Error("StopUser")
	}
	mu.Lock()
	now = now.Add(time.Minute)
	mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for m.Count() > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if m.Count() != 0 {
		t.Errorf("casts never opened must expire, %d left", m.Count())
	}
}

// Safari stalls a live playlist whose EXT-X-TARGETDURATION changes between
// reloads, so it starts at twice the target and only ever goes up.
func TestPlaylistTargetDurationIsStable(t *testing.T) {
	m := NewManager(Options{Target: 3 * time.Second, Keep: 8})
	s := &Session{m: m, state: "running"}
	seg := func(seq int64, d time.Duration) Segment { return Segment{Seq: seq, Duration: d} }
	target := func() string {
		pl := s.renderLocked(func(seq int64) string { return fmt.Sprintf("%d.ts", seq) })
		for _, line := range strings.Split(pl, "\n") {
			if v, ok := strings.CutPrefix(line, "#EXT-X-TARGETDURATION:"); ok {
				return v
			}
		}
		return ""
	}
	s.segs = []Segment{seg(0, 3*time.Second), seg(1, 3200*time.Millisecond)}
	if got := target(); got != "6" {
		t.Fatalf("first playlist: target %s, want 6", got)
	}
	s.segs = append(s.segs, seg(2, 7500*time.Millisecond))
	if got := target(); got != "8" {
		t.Fatalf("after a long segment: target %s, want 8", got)
	}
	s.segs = []Segment{seg(3, 3*time.Second), seg(4, 3*time.Second)}
	if got := target(); got != "8" {
		t.Fatalf("after the long segment left: target %s, want 8 (never lowered)", got)
	}
}

// A cast nobody opened yet (an AirPlay URL a browser prepared) gives way
// before one a TV plays; Stop tells the TV.
func TestManagerEvictsPendingFirst(t *testing.T) {
	m := NewManager(Options{PerUser: 2})
	src := &fakeSource{}
	playing, _ := m.Create(1, "", func(context.Context) (Source, error) { return src, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	_, _ = playing.Playlist(ctx, segURL) // the fake sends nothing: only the state matters
	cancel()
	if s := playing.State(); s != "starting" && s != "running" {
		t.Fatalf("state = %s", playing.State())
	}
	stopped := make(chan struct{})
	playing.SetDevice("Living room", func() { close(stopped) })
	prepared, _ := m.Create(1, "", nil)
	third, _ := m.Create(1, "", nil)
	if m.Get(prepared.Token) != nil || m.Get(playing.Token) == nil || m.Get(third.Token) == nil {
		t.Fatal("the pending cast must go first")
	}
	if playing.Device() != "Living room" || m.Find(1, playing.ID) != playing || m.Find(2, playing.ID) != nil {
		t.Fatal("Device/Find")
	}
	m.Stop(1, playing.ID)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("onStop never ran")
	}
}
