package captions

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Soup9x/Riskwatch/internal/captions/captest"
	"github.com/Soup9x/Riskwatch/internal/cast/casttest"
)

func extract(t *testing.T, ts []byte, chunk int) (*Extractor, string) {
	t.Helper()
	e := NewExtractor()
	for len(ts) > 0 {
		n := min(chunk, len(ts))
		if _, err := e.Write(ts[:n]); err != nil {
			t.Fatal(err)
		}
		ts = ts[n:]
	}
	return e, e.Text()
}

func TestExtract(t *testing.T) {
	const line = "LAKERS LEAD THE WARRIORS 54-50 AT THE HALF, LEBRON WITH 22."
	for _, tc := range []struct {
		name string
		opt  captest.Options
		want string
		vid  string
	}{
		{"h264 608", captest.Options{CC1: line}, line, "h264"},
		{"b-frames reordered", captest.Options{CC1: line, BFrames: true}, line, "h264"},
		{"hevc", captest.Options{CC1: line, Codec: "hevc"}, line, "hevc"},
		{"mpeg2", captest.Options{CC1: line, Codec: "mpeg2"}, line, "mpeg2"},
		{"708 only", captest.Options{Service1: line}, line, "h264"},
		{"cc2 ignored", captest.Options{CC1: "CELTICS BALL", CC2: "PELOTA PARA LOS CELTICS"}, "CELTICS BALL", "h264"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, chunk := range []int{188 * 7, 1000, 4096} {
				e, got := extract(t, captest.Stream(tc.opt), chunk)
				if norm(got) != norm(tc.want) {
					t.Fatalf("chunk %d: text = %q, want %q", chunk, got, tc.want)
				}
				if e.Stats().Video != tc.vid || e.Stats().CaptionPackets == 0 {
					t.Fatalf("stats = %+v", e.Stats())
				}
			}
		})
	}
}

func norm(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestNoCaptions(t *testing.T) {
	e, got := extract(t, casttest.Stream(120, 30, 30, 0), 4096)
	if got != "" || e.Stats().Video != "h264" || e.Stats().CaptionPackets != 0 {
		t.Fatalf("got %q %+v", got, e.Stats())
	}
	e, got = extract(t, bytes.Repeat([]byte{0x47, 1, 2, 3}, 5000), 999)
	if got != "" || e.Stats().Video != "" {
		t.Fatalf("junk: %q %+v", got, e.Stats())
	}
}

func Test608Controls(t *testing.T) {
	var d decoder608
	feed := func(p ...byte) {
		for i := 0; i+1 < len(p); i += 2 {
			d.pair(p[i], p[i+1])
		}
	}
	feed('H', 'I', 0x14, 0x21, 0x14, 0x21)                       // backspace sent twice = once
	feed('!', 0, 0x11, 0x37, 0x11, 0x37)                         // special: music note
	feed(0x14, 0x2f, 0x14, 0x2f, 'e', 0, 0x12, 0x21, 0x12, 0x21) // EOC, then e + extended É replaces it
	feed(0x14, 0x2a, 0x14, 0x2a, 'X', 'X')                       // text mode: skipped
	feed(0x14, 0x25, 0x14, 0x25, 'O', 'K')                       // roll-up: captions again
	if got := d.text(); got != "H!♪ É OK" {
		t.Fatalf("text = %q", got)
	}
}

func TestCharsetTables(t *testing.T) {
	if len(special608) != 16 || len(extended608[0]) != 32 || len(extended608[1]) != 32 {
		t.Fatal("charset tables have the wrong size")
	}
}

func TestTextBounded(t *testing.T) {
	var b textBuf
	for range maxText * 2 {
		b.char('a')
	}
	if n := len(b.text()); n > maxText+1 {
		t.Fatalf("kept %d bytes", n)
	}
}
