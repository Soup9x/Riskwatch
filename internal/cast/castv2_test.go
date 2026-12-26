package cast

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/cast/casttest"
	"github.com/Soup9x/Riskwatch/internal/db"
)

func TestMessageRoundTrip(t *testing.T) {
	in := castMessage{Source: "a", Dest: "b", Namespace: nsMedia, Payload: strings.Repeat("x", 300)}
	out, err := unmarshalMessage(in.marshal())
	if err != nil || out != in {
		t.Fatalf("got %+v, %v", out, err)
	}
	if _, err := unmarshalMessage([]byte{0x12, 0x05, 'a'}); err == nil {
		t.Fatal("truncated message accepted")
	}
}

func TestChromecastPlayAndStop(t *testing.T) {
	tv := &casttest.FakeTV{}
	cc := &Chromecast{Dial: tv.Dial, Timeout: 2 * time.Second}
	ctx := context.Background()
	if err := cc.Probe(ctx, "tv:8009"); err != nil {
		t.Fatal(err)
	}
	url := "http://192.168.1.20:9191/cast/abc/live.m3u8"
	if err := cc.Play(ctx, "tv:8009", Media{URL: url, Title: "Game"}); err != nil {
		t.Fatal(err)
	}
	if tv.Playing() != url || tv.Title() != "Game" {
		t.Fatalf("playing %q %q", tv.Playing(), tv.Title())
	}
	// Something else plays now: left alone.
	if stopped, err := cc.StopIfPlaying(ctx, "tv:8009", "http://other/live.m3u8"); err != nil || stopped {
		t.Fatalf("stopped other: %v %v", stopped, err)
	}
	if stopped, err := cc.StopIfPlaying(ctx, "tv:8009", url); err != nil || !stopped {
		t.Fatalf("stop: %v %v", stopped, err)
	}
	// A STOP gets no answer, so give the TV a moment to act on it.
	for end := time.Now().Add(2 * time.Second); tv.Stopped() == 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	// Nothing running: nothing to stop.
	if stopped, err := cc.StopIfPlaying(ctx, "tv:8009", url); err != nil || stopped {
		t.Fatalf("stop again: %v %v", stopped, err)
	}
	if tv.Stopped() != 1 {
		t.Fatalf("stopped %d times", tv.Stopped())
	}

	tv.FailLoad = true
	if err := cc.Play(ctx, "tv:8009", Media{URL: url}); !errors.Is(err, ErrLoad) {
		t.Fatalf("failed load = %v", err)
	}
}

func TestChromecastNoAnswer(t *testing.T) {
	cc := &Chromecast{Timeout: 100 * time.Millisecond, Dial: func(context.Context, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() { _, _ = bufio.NewReader(server).ReadBytes(0xff) }() // reads, never answers
		return client, nil
	}}
	if err := cc.Probe(context.Background(), "tv:8009"); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("err = %v", err)
	}
}

// dnsName writes a name, or a pointer to an earlier offset.
func dnsName(b []byte, name string) []byte {
	for _, l := range strings.Split(name, ".") {
		b = append(b, byte(len(l)))
		b = append(b, l...)
	}
	return append(b, 0)
}

func rr(b []byte, name []byte, typ uint16, data []byte) []byte {
	b = append(b, name...)
	b = binary.BigEndian.AppendUint16(b, typ)
	b = append(b, 0x80, 0x01, 0, 0, 0x11, 0x94)
	b = binary.BigEndian.AppendUint16(b, uint16(len(data))) //nolint:gosec // test
	return append(b, data...)
}

func TestParseFound(t *testing.T) {
	msg := make([]byte, 12)
	binary.BigEndian.PutUint16(msg[2:], 0x8400)
	binary.BigEndian.PutUint16(msg[6:], 1)  // answers
	binary.BigEndian.PutUint16(msg[10:], 3) // additional
	svcOff := len(msg) + 0
	// PTR _googlecast._tcp.local -> Living-Room-abc._googlecast._tcp.local
	ptrName := dnsName(nil, castService)
	inst := append([]byte{15}, "Living-Room-abc"...)
	inst = append(inst, 0xc0, byte(svcOff)) // pointer to the service name
	msg = rr(msg, ptrName, 12, inst)
	instOff := len(msg) - len(inst)
	instPtr := []byte{0xc0, byte(instOff)}
	// SRV: priority, weight, port 8009, target host.local
	srv := []byte{0, 0, 0, 0, 0x1f, 0x49}
	srv = dnsName(srv, "abc123.local")
	msg = rr(msg, instPtr, 33, srv)
	targetOff := len(msg) - len(srv) + 6
	// TXT
	var txt []byte
	for _, kv := range []string{"id=abc123", "md=Chromecast", "fn=Living Room TV"} {
		txt = append(txt, byte(len(kv)))
		txt = append(txt, kv...)
	}
	msg = rr(msg, instPtr, 16, txt)
	msg = rr(msg, []byte{0xc0, byte(targetOff)}, 1, []byte{192, 168, 1, 40})

	got := parseFound(msg)
	want := Found{ID: "abc123", Name: "Living Room TV", Model: "Chromecast", Host: "192.168.1.40", Port: 8009}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v", got)
	}
	if parseFound(msg[:40]) != nil {
		t.Fatal("truncated answer gave devices")
	}
	q := mdnsQuery()
	if recs, err := parseRecords(q); err != nil || len(recs) != 0 {
		t.Fatalf("query parse: %v %v", recs, err)
	}
}

func TestParseHost(t *testing.T) {
	for _, c := range []struct {
		in   string
		host string
		port int
		ok   bool
	}{
		{"192.168.1.40", "192.168.1.40", 8009, true},
		{" 192.168.1.40:8010 ", "192.168.1.40", 8010, true},
		{"http://10.0.0.5/", "10.0.0.5", 8009, true},
		{"fe80::1", "fe80::1", 8009, true},
		{"[fd00::2]:8009", "fd00::2", 8009, true},
		{"tv.local", "", 0, false},
		{"0.0.0.0", "", 0, false},
		{"224.0.0.251", "", 0, false},
		{"", "", 0, false},
	} {
		h, p, err := ParseHost(c.in)
		if (err == nil) != c.ok || h != c.host || p != c.port {
			t.Errorf("ParseHost(%q) = %q %d %v", c.in, h, p, err)
		}
	}
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "rw.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Migrate(ctx, conn, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestDirectory(t *testing.T) {
	tv := &casttest.FakeTV{}
	scans := 0
	d := &Directory{
		DB: openDB(t),
		CC: &Chromecast{Dial: tv.Dial, Timeout: time.Second},
		Scan: func(context.Context) ([]Found, error) {
			scans++
			return []Found{{ID: "x", Name: "Bedroom", Model: "Google TV", Host: "192.168.1.41", Port: 8009},
				{ID: "y", Name: "Kitchen", Host: "192.168.1.40", Port: 8009}}, nil
		},
		Name: func(context.Context, string) (string, string) { return "", "" },
	}
	ctx := context.Background()
	dev, err := d.Add(ctx, "192.168.1.40", 8009, "")
	if err != nil || dev.Name != "Kitchen" || dev.ID != "192.168.1.40:8009" {
		t.Fatalf("add = %+v %v", dev, err)
	}
	if _, err := d.Add(ctx, "192.168.1.42", 8009, "Den"); err != nil {
		t.Fatal(err)
	}
	list, err := d.List(ctx, false, netip.Addr{})
	if err != nil || len(list) != 3 {
		t.Fatalf("list = %+v %v", list, err)
	}
	if !list[0].Saved || !list[0].Found || list[1].Found || list[2].Saved || list[2].Name != "Bedroom" {
		t.Fatalf("list = %+v", list)
	}
	if _, _ = d.List(ctx, false, netip.Addr{}); scans != 1 {
		t.Fatalf("scans = %d, want the cached scan", scans)
	}
	if _, _ = d.List(ctx, true, netip.Addr{}); scans != 2 {
		t.Fatalf("scans = %d after refresh", scans)
	}
	if g, err := d.Get(ctx, "192.168.1.41:8009"); err != nil || g.Name != "Bedroom" {
		t.Fatalf("get found = %+v %v", g, err)
	}
	if _, err := d.Get(ctx, "10.9.9.9:8009"); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("get unknown = %v", err)
	}
	if err := d.Remove(ctx, "192.168.1.42:8009"); err != nil {
		t.Fatal(err)
	}
	if err := d.Remove(ctx, "192.168.1.42:8009"); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("remove twice = %v", err)
	}
	// No Chromecast there.
	d.CC = &Chromecast{Timeout: 50 * time.Millisecond, Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("refused") }}
	if _, err := d.Add(ctx, "192.168.1.50", 8009, ""); !errors.Is(err, ErrUnreached) {
		t.Fatalf("unreachable = %v", err)
	}
}

func TestSweep(t *testing.T) {
	if _, ok := SweepNet(netip.MustParseAddr("203.0.113.5")); ok {
		t.Fatal("public address swept")
	}
	if _, ok := SweepNet(netip.MustParseAddr("127.0.0.1")); ok {
		t.Fatal("loopback swept")
	}
	p, ok := SweepNet(netip.MustParseAddr("192.168.1.77"))
	if !ok || p.String() != "192.168.1.0/24" {
		t.Fatalf("net = %v %v", p, ok)
	}
	tv := &casttest.FakeTV{}
	// .40 is a TV, .50 listens on 8009 but isn't one, the rest are absent.
	dial := func(ctx context.Context, addr string) (net.Conn, error) {
		switch addr {
		case "192.168.1.40:8009":
			return tv.Dial(ctx, addr)
		case "192.168.1.50:8009":
			c, s := net.Pipe()
			go func() { _, _ = bufio.NewReader(s).ReadBytes(0xff) }()
			return c, nil
		}
		return nil, errors.New("refused")
	}
	sw := &Sweeper{
		CC:   &Chromecast{Dial: dial, Timeout: 200 * time.Millisecond},
		Dial: dial,
		Name: func(_ context.Context, host string) (string, string) { return "Den TV", "Chromecast" },
	}
	got := sw.Sweep(context.Background(), p)
	if len(got) != 1 || got[0].Host != "192.168.1.40" || got[0].Name != "Den TV" {
		t.Fatalf("sweep = %+v", got)
	}

	// The directory lists it for a caller on that network and can cast to it.
	d := &Directory{DB: openDB(t), CC: sw.CC, Sweeper: sw}
	ctx := context.Background()
	if list, _ := d.List(ctx, false, netip.MustParseAddr("10.0.0.2")); len(list) != 0 {
		t.Fatalf("other network = %+v", list)
	}
	list, err := d.List(ctx, false, netip.MustParseAddr("192.168.1.77"))
	if err != nil || len(list) != 1 || !list[0].Found || list[0].ID != "192.168.1.40:8009" {
		t.Fatalf("list = %+v %v", list, err)
	}
	if dev, err := d.Get(ctx, "192.168.1.40:8009"); err != nil || dev.Name != "Den TV" {
		t.Fatalf("get = %+v %v", dev, err)
	}
}
