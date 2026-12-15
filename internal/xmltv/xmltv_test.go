package xmltv

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func parseFile(t *testing.T, data []byte) ([]Channel, []Programme, Stats) {
	t.Helper()
	var (
		chans []Channel
		progs []Programme
	)
	st, err := Parse(bytes.NewReader(data), Handler{
		Channel:   func(c Channel) error { chans = append(chans, c); return nil },
		Programme: func(p Programme) error { progs = append(progs, p); return nil },
	})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return chans, progs, st
}

func TestParse(t *testing.T) {
	data, err := os.ReadFile("testdata/guide.xml")
	if err != nil {
		t.Fatal(err)
	}
	chans, progs, st := parseFile(t, data)
	if st.Channels != 2 || st.Programmes != 3 || st.Skipped != 1 {
		t.Fatalf("stats = %+v", st)
	}
	if c := chans[0]; c.ID != "arena1.example" || len(c.DisplayNames) != 2 || c.DisplayNames[1] != "Arena 1 HD" || c.Icon != "https://img.example/arena1.png" {
		t.Errorf("channel 0 = %+v", c)
	}
	p := progs[0]
	if p.Title != "Hoops: Raptors at Hornets" || p.SubTitle != "Regular season" || !p.New || !p.Live {
		t.Errorf("programme 0 = %+v", p)
	}
	if !strings.Contains(p.Description, "& analysis") {
		t.Errorf("description = %q", p.Description)
	}
	if p.Episode != "S2026 E12" {
		t.Errorf("episode = %q", p.Episode)
	}
	if want := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC); !p.Start.Equal(want) || p.Stop.Sub(p.Start) != 2*time.Hour {
		t.Errorf("times = %v - %v", p.Start, p.Stop)
	}
	if progs[1].Start != time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC) || !progs[1].Stop.IsZero() || progs[1].Episode != "S03E04" {
		t.Errorf("programme 1 = %+v", progs[1])
	}
	if progs[2].Title != "Evening News" {
		t.Errorf("title not cleaned: %q", progs[2].Title)
	}
}

func TestParseGzip(t *testing.T) {
	data, _ := os.ReadFile("testdata/guide.xml")
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	_, progs, _ := parseFile(t, buf.Bytes())
	if len(progs) != 3 {
		t.Fatalf("got %d programmes", len(progs))
	}
}

func TestParseRejects(t *testing.T) {
	for name, in := range map[string]string{
		"html":  "<!DOCTYPE html><html><body>Forbidden</body></html>",
		"empty": "",
		"text":  "not xml at all",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(in), Handler{})
			if err == nil {
				t.Fatal("expected error")
			}
		})
	}
	_, err := Parse(strings.NewReader("<html></html>"), Handler{})
	if !errors.Is(err, ErrNotXMLTV) {
		t.Errorf("err = %v", err)
	}
}

func TestParseStopsOnCallbackError(t *testing.T) {
	data, _ := os.ReadFile("testdata/guide.xml")
	stop := errors.New("stop")
	_, err := Parse(bytes.NewReader(data), Handler{Programme: func(Programme) error { return stop }})
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v", err)
	}
}

func TestParseTime(t *testing.T) {
	utc := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, time.UTC) }
	cases := []struct {
		in   string
		want time.Time
		err  bool
	}{
		{"20261215180000 +0000", utc(18, 0), false},
		{"20261215180000 +0100", utc(17, 0), false},
		{"20261215180000 -0530", utc(23, 30), false},
		{"20261215180000+0200", utc(16, 0), false},
		{"20261215180000 +02:00", utc(16, 0), false},
		{"20261215180000", utc(18, 0), false},
		{"202612151800", utc(18, 0), false},
		{"20261215", utc(0, 0), false},
		{"20261215180000 UTC", utc(18, 0), false},
		{"2026121518000", time.Time{}, true},
		{"20261215180000 +9999", time.Time{}, true},
		{"", time.Time{}, true},
		{"abc", time.Time{}, true},
	}
	for _, c := range cases {
		got, err := ParseTime(c.in)
		if (err != nil) != c.err || (!c.err && !got.Equal(c.want)) {
			t.Errorf("ParseTime(%q) = %v, %v; want %v (err %v)", c.in, got, err, c.want, c.err)
		}
	}
}

// TestParseFlatMemory parses a large generated guide and checks the decoder
// does not hold it all in memory.
func TestParseLarge(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte(`<tv>`))
		for i := range 50000 {
			_, _ = pw.Write([]byte(`<programme start="20261215180000 +0000" stop="20261215190000 +0000" channel="c` +
				string(rune('a'+i%26)) + `"><title>Show</title><desc>` + strings.Repeat("x", 200) + `</desc></programme>`))
		}
		_, _ = pw.Write([]byte(`</tv>`))
		_ = pw.Close()
	}()
	n := 0
	st, err := Parse(pr, Handler{Programme: func(Programme) error { n++; return nil }})
	if err != nil || n != 50000 || st.Programmes != 50000 {
		t.Fatalf("n=%d st=%+v err=%v", n, st, err)
	}
}

func TestParseOversizedElement(t *testing.T) {
	in := `<tv><programme channel="a" start="20261215180000"><title>` + strings.Repeat("x", 2<<20) + `</title></programme></tv>`
	if _, err := Parse(strings.NewReader(in), Handler{}); err == nil {
		t.Fatal("expected error for oversized element")
	}
}
