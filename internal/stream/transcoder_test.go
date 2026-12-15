package stream

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/transcode"
)

// TestHelperFFmpeg is not a test: it is the fake FFmpeg the transcoder tests
// start. In "copy" mode it turns every 0x47 byte into 'T' so tests can tell
// transcoded output from the original; in "fail" mode it complains and exits.
func TestHelperFFmpeg(t *testing.T) {
	mode := os.Getenv("RISKWATCH_FAKE_FFMPEG")
	if mode == "" {
		return
	}
	if mode == "fail" {
		_, _ = os.Stderr.WriteString("pipe:0: Invalid data found when processing input\n")
		os.Exit(1)
	}
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			if _, werr := os.Stdout.Write(bytes.ReplaceAll(buf[:n], []byte{0x47}, []byte{'T'})); werr != nil {
				os.Exit(0)
			}
		}
		if err != nil {
			os.Exit(0)
		}
	}
}

func fakeFFmpeg(mode string) func(ctx context.Context, _ string, _ []string) *exec.Cmd {
	return func(ctx context.Context, _ string, _ []string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperFFmpeg$")
		cmd.Env = append(os.Environ(), "RISKWATCH_FAKE_FFMPEG="+mode)
		return cmd
	}
}

var fullFFmpeg = transcode.Info{Available: true, Encoders: []string{"aac", "libx264"}}

func newTranscodeManager(t *testing.T, res Resolver, bus *events.Bus, mode string, limit int) *Manager {
	t.Helper()
	m := NewManager(Options{Resolver: res, Events: bus, Linger: 50 * time.Millisecond, StartTimeout: 3 * time.Second,
		StallTimeout: time.Second, ChunkSize: 4096, BufferChunks: 16, FFmpeg: fullFFmpeg,
		MaxTranscodes: func() int { return limit }, Command: fakeFFmpeg(mode)})
	t.Cleanup(m.Close)
	return m
}

// firstBytes reads n bytes from sub.
func firstBytes(t *testing.T, sub *Subscription, n int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var buf bytes.Buffer
	w := &limitWriter{limit: n}
	err := sub.Copy(ctx, io.MultiWriter(&buf, w), nil)
	if !errors.Is(err, errEnough) {
		t.Fatalf("copy: %v after %d bytes", err, w.n)
	}
	return buf.Bytes()
}

func TestTranscodeSharesUpstreamAndFFmpeg(t *testing.T) {
	up := &endless{}
	srv := httptest.NewServer(up)
	defer srv.Close()
	bus := events.New(50, nil)
	m := newTranscodeManager(t, fakeResolver{1: {{StreamID: 10, ProviderID: 1, ProviderName: "P", MaxConnections: 1, URL: srv.URL + "/1.ts"}}}, bus, "copy", 2)
	ctx := context.Background()

	orig, err := m.Open(ctx, 1, viewerFor(1))
	if err != nil {
		t.Fatal(err)
	}
	v2 := viewerFor(2)
	v2.Preset = "browser"
	a, err := m.Open(ctx, 1, v2)
	if err != nil {
		t.Fatal(err)
	}
	v3 := viewerFor(3)
	v3.Preset = "browser"
	b, err := m.Open(ctx, 1, v3)
	if err != nil {
		t.Fatal(err)
	}
	if got := firstBytes(t, orig, 20_000); !bytes.Contains(got, []byte{0x47}) {
		t.Fatal("original viewer got transcoded bytes")
	}
	for _, s := range []*Subscription{a, b} {
		if got := firstBytes(t, s, 20_000); bytes.Contains(got, []byte{0x47}) || !bytes.Contains(got, []byte("T")) {
			t.Fatal("transcoded viewer got original bytes")
		}
	}
	if got := up.conns.Load(); got != 1 {
		t.Errorf("upstream connections = %d, want 1 shared by original and transcode", got)
	}
	streams, used := m.Snapshot()
	if len(streams) != 2 || used[1] != 1 {
		t.Fatalf("snapshot = %+v used=%v", streams, used)
	}
	for _, s := range streams {
		want := 1
		if s.Preset == "browser" {
			want = 2
		}
		if len(s.Viewers) != want || s.ProviderName != "P" {
			t.Errorf("stream %q: %d viewers (want %d), provider %q", s.Preset, len(s.Viewers), want, s.ProviderName)
		}
	}
	orig.Close()
	a.Close()
	b.Close()
	waitFor(t, func() bool { s, _ := m.Snapshot(); return len(s) == 0 && up.active.Load() == 0 })
	for _, e := range bus.Recent(0) {
		if e.Type == events.StreamStopped && e.Data["username"] == "transcoder" {
			t.Fatal("internal viewer published an event")
		}
	}
}

func TestTranscodeErrors(t *testing.T) {
	up := &endless{}
	srv := httptest.NewServer(up)
	defer srv.Close()
	res := fakeResolver{
		1: {{StreamID: 10, ProviderID: 1, URL: srv.URL + "/1.ts"}},
		2: {{StreamID: 20, ProviderID: 1, URL: srv.URL + "/2.ts"}},
	}
	ctx := context.Background()
	with := func(id int64, preset string) Viewer { v := viewerFor(id); v.Preset = preset; return v }

	t.Run("off", func(t *testing.T) {
		m := NewManager(Options{Resolver: res})
		defer m.Close()
		if _, err := m.Open(ctx, 1, with(1, "browser")); !errors.Is(err, ErrTranscodeOff) {
			t.Fatalf("err = %v", err)
		}
		if _, err := m.Open(ctx, 1, with(1, "nope")); !errors.Is(err, ErrUnknownPreset) {
			t.Fatalf("err = %v", err)
		}
		// "original" is the same as no preset.
		sub, err := m.Open(ctx, 1, with(1, transcode.Original))
		if err != nil {
			t.Fatal(err)
		}
		sub.Close()
	})

	t.Run("missing encoder", func(t *testing.T) {
		m := NewManager(Options{Resolver: res, FFmpeg: transcode.Info{Available: true, Encoders: []string{"aac"}}, Command: fakeFFmpeg("copy")})
		defer m.Close()
		if _, err := m.Open(ctx, 1, with(1, "browser")); !errors.Is(err, ErrTranscodeOff) {
			t.Fatalf("err = %v", err)
		}
		sub, err := m.Open(ctx, 1, with(1, "audio-aac"))
		if err != nil {
			t.Fatal(err)
		}
		sub.Close()
	})

	t.Run("limit", func(t *testing.T) {
		m := newTranscodeManager(t, res, nil, "copy", 1)
		a, err := m.Open(ctx, 1, with(1, "browser"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Open(ctx, 2, with(2, "browser")); !errors.Is(err, ErrTranscodeLimit) {
			t.Fatalf("err = %v", err)
		}
		// Joining the running transcode doesn't need another slot.
		b, err := m.Open(ctx, 1, with(3, "browser"))
		if err != nil {
			t.Fatal(err)
		}
		b.Close()
		// A lingering transcode gives its slot up.
		a.Close()
		c, err := m.Open(ctx, 2, with(2, "browser"))
		if err != nil {
			t.Fatalf("after linger: %v", err)
		}
		c.Close()
	})

	t.Run("ffmpeg fails", func(t *testing.T) {
		bus := events.New(50, nil)
		m := newTranscodeManager(t, res, bus, "fail", 2)
		_, err := m.Open(ctx, 1, with(1, "browser"))
		if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "Invalid data") || strings.Contains(err.Error(), srv.URL) {
			t.Fatalf("err = %v", err)
		}
		var failed bool
		for _, e := range bus.Recent(0) {
			failed = failed || (e.Type == events.StreamFailed && e.Data["preset"] == "browser")
		}
		if !failed {
			t.Error("no stream.failed event")
		}
	})
}

func TestTailBuffer(t *testing.T) {
	tb := &tailBuffer{max: 16}
	_, _ = tb.Write([]byte("first line\nsecond line that is long\nlast"))
	if got := tb.String(); got != "last" {
		t.Fatalf("tail = %q", got)
	}
}
