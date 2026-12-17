package quality

import (
	"os"
	"sync"
	"testing"
)

type fakeBook struct {
	mu      sync.Mutex
	known   map[uint64]bool
	sigs    []Signature
	reports []SlateReport
}

func (b *fakeBook) KnownPicture(h uint64) bool { return b.known[h] }
func (b *fakeBook) KnownSignature(s Signature) bool {
	for _, k := range b.sigs {
		if k.Matches(s) {
			return true
		}
	}
	return false
}
func (b *fakeBook) Report(_ int64, r SlateReport) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reports = append(b.reports, r)
}

func feed(t *testing.T, w *Watcher, name string, loops int) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	for range loops {
		for len(data) > 0 {
			n := min(len(data), 7*188)
			_, _ = w.Write(data[:n])
			data = data[n:]
		}
		data, _ = os.ReadFile("testdata/" + name)
	}
}

func TestWatcherStillPicture(t *testing.T) {
	b := &fakeBook{known: map[uint64]bool{}}
	w := NewWatcher(b, 1)
	feed(t, w, "still_slate.ts", 1)
	if !w.still {
		t.Fatal("still slate not judged still")
	}
	if w.Waiting() {
		t.Fatal("6 s of still picture should not be a waiting screen on its own")
	}
	if w.sig.Width != 320 || w.sig.Height != 180 || w.sig.FPS != 30 || !w.sig.Audio || w.sig.Kbps <= 0 {
		t.Fatalf("signature %+v", w.sig)
	}
	w.Close()
	last := b.reports[len(b.reports)-1]
	if !last.Ended || !last.Still || len(last.Hashes) == 0 {
		t.Fatalf("final report %+v", last)
	}

	// The same loop again: its keyframes are now known.
	known := &fakeBook{known: map[uint64]bool{}}
	for _, r := range b.reports {
		for _, h := range r.Hashes {
			known.known[h] = true
		}
	}
	w2 := NewWatcher(known, 2)
	feed(t, w2, "still_slate.ts", 1)
	if !w2.Waiting() || w2.Reason() != ReasonPicture {
		t.Fatalf("known picture: waiting %v reason %q", w2.Waiting(), w2.Reason())
	}

	// A learned signature: waiting once a still window is seen.
	w3 := NewWatcher(&fakeBook{known: map[uint64]bool{}, sigs: []Signature{w.sig}}, 3)
	feed(t, w3, "still_slate.ts", 1)
	if !w3.Waiting() || w3.Reason() != ReasonSignature {
		t.Fatalf("known signature: waiting %v reason %q", w3.Waiting(), w3.Reason())
	}
}

func TestWatcherMotionIsLive(t *testing.T) {
	b := &fakeBook{known: map[uint64]bool{}}
	w := NewWatcher(b, 1)
	feed(t, w, "motion_game.ts", 1)
	if w.still || w.Waiting() {
		t.Fatalf("moving picture judged still=%v waiting=%v", w.still, w.Waiting())
	}
	for _, r := range b.reports {
		if r.Waiting || r.Still {
			t.Fatalf("moving picture reported %+v", r)
		}
	}
}

func TestWatcherLongStill(t *testing.T) {
	b := &fakeBook{known: map[uint64]bool{}}
	w := NewWatcher(b, 1)
	feed(t, w, "still_slate.ts", 6) // timestamps start over every 6 s
	if !w.Waiting() || w.Reason() != ReasonStill {
		t.Fatalf("36 s still: waiting %v reason %q", w.Waiting(), w.Reason())
	}
	// The game starts: moving pictures clear it.
	feed(t, w, "motion_game.ts", 1)
	if w.Waiting() {
		t.Fatal("still waiting after the picture moved")
	}
	var on, off bool
	for _, r := range b.reports {
		on = on || r.Waiting
		off = off || (on && !r.Waiting)
	}
	if !on || !off {
		t.Fatalf("reports %+v", b.reports)
	}
}

func TestSignatureMatches(t *testing.T) {
	a := Signature{Codec: "H.264", Width: 1920, Height: 1080, FPS: 30, Audio: true, Kbps: 636}
	for _, c := range []struct {
		b    Signature
		want bool
	}{
		{a, true},
		{Signature{Codec: "H.264", Width: 1920, Height: 1080, FPS: 30, Audio: true, Kbps: 700}, true},
		{Signature{Codec: "H.264", Width: 1920, Height: 1080, FPS: 30, Audio: true, Kbps: 900}, false},
		{Signature{Codec: "H.264", Width: 1920, Height: 1080, FPS: 60, Audio: true, Kbps: 636}, false},
		{Signature{Codec: "H.264", Width: 1920, Height: 1080, FPS: 30, Audio: false, Kbps: 636}, false},
		{Signature{}, false},
	} {
		if got := a.Matches(c.b); got != c.want {
			t.Errorf("%+v: got %v", c.b, got)
		}
	}
}
