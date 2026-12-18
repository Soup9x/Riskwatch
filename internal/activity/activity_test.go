package activity

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/db"
	"github.com/Soup9x/Riskwatch/internal/events"
)

func TestParseDevice(t *testing.T) {
	for _, tt := range []struct{ ua, want, kind string }{
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36", "Chrome on Windows", "browser"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36 Edg/141.0", "Edge on Windows", "browser"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.1 Safari/605.1.15", "Safari on macOS", "browser"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 19_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.1 Mobile/15E148 Safari/604.1", "Safari on iOS", "browser"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0", "Firefox on Linux", "browser"},
		{"TiviMate/5.1.6 (Android 11; AFTKA)", "TiviMate on Fire TV", "tv"},
		{"VLC/3.0.21 LibVLC/3.0.21", "VLC", "app"},
		{"Lavf/61.7.100", "FFmpeg", "app"},
		{"okhttp/4.12.0", "Android app", "app"},
		{"Kodi/21.1 (Linux; Android 12.0; SHIELD Android TV Build/SR1A) Android/12.0.0", "Kodi on Android TV", "tv"},
		{"PlexMediaServer/1.41.0", "Plex", "app"},
		{"cast", "Cast to a TV", "tv"},
		{"Riskwatch-AppleTV/1.0 (tvOS 26.1)", "Riskwatch on Apple TV", "tv"},
		{"Riskwatch-AndroidTV/1.0", "Riskwatch on Android TV", "tv"},
		{"", "Unknown device", "app"},
		{"SomePlayer/2.0", "SomePlayer", "app"},
	} {
		d := ParseDevice(tt.ua)
		if d.Label != tt.want || d.Kind != tt.kind {
			t.Errorf("%q = %q (%s), want %q (%s)", tt.ua, d.Label, d.Kind, tt.want, tt.kind)
		}
	}
}

func TestPlace(t *testing.T) {
	for _, tt := range []struct{ ip, want string }{
		{"192.168.1.20", "local"}, {"10.0.0.5", "local"}, {"127.0.0.1", "local"},
		{"203.0.113.9", "203.0.113.9"}, {"2001:db8:1:2:aaaa::1", "2001:db8:1:2::/64"}, {"2001:db8:1:2:bbbb::9", "2001:db8:1:2::/64"},
	} {
		if got := place(tt.ip); got != tt.want {
			t.Errorf("place(%s) = %s, want %s", tt.ip, got, tt.want)
		}
	}
}

func newTestStore(t *testing.T, now func() time.Time, bus *events.Bus) *Store {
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
	if _, err := conn.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, role, output_token, created_at, updated_at)
		VALUES (1, 'nolan', 'x', 'viewer', 'tok', ?, ?)`, now(), now()); err != nil {
		t.Fatal(err)
	}
	return New(Options{DB: conn, Events: bus, Now: now})
}

func TestLogAndSharing(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	bus := events.New(10, clock)
	var alerts []events.Event
	bus.Subscribe(func(e events.Event) {
		if e.Type == SharingSuspected {
			alerts = append(alerts, e)
		}
	})
	s := newTestStore(t, clock, bus)
	start := func(viewer int64, ip, ua, output string) {
		s.StreamStarted(Start{ViewerID: viewer, UserID: 1, Username: "nolan", ChannelID: 5, Channel: "Sports 1", Output: output, ClientIP: ip, UserAgent: ua})
	}
	// Home: a TV on the LAN and a phone through the public address are
	// two places; a third place raises one alert.
	start(1, "192.168.1.20", "TiviMate/5.1 (Android 11; AFTKA)", "xtream")
	start(2, "198.51.100.7", "Mozilla/5.0 (iPhone; CPU iPhone OS 19_1 like Mac OS X) Version/19.1 Safari/604.1", "browser")
	start(3, "192.168.1.30", "VLC/3.0.21", "m3u")
	if len(alerts) != 0 {
		t.Fatalf("alerted at two places: %v", alerts)
	}
	start(4, "203.0.113.50", "Kodi/21.1", "m3u")
	start(5, "203.0.113.60", "Kodi/21.1", "m3u")
	if len(alerts) != 1 || alerts[0].Data["places"] != 3 {
		t.Fatalf("alerts = %+v", alerts)
	}
	now = now.Add(10 * time.Minute)
	s.StreamEnded(1, 12345)
	// Let the writer catch up: Close drains the queue.
	s.Close()

	list, err := s.List(ctx, Query{UserID: 1})
	if err != nil || len(list) != 5 {
		t.Fatalf("list = %d, %v", len(list), err)
	}
	first := list[len(list)-1]
	if first.EndedAt == nil || first.Seconds != 600 || first.Bytes != 12345 || first.Device.Label != "TiviMate on Fire TV" || first.Live {
		t.Fatalf("first = %+v", first)
	}
	if !list[0].Live {
		t.Fatalf("open viewer not live: %+v", list[0])
	}
	devs, err := s.Devices(ctx, 1, now.Add(-time.Hour))
	if err != nil || len(devs) != 5 {
		t.Fatalf("devices = %+v, %v", devs, err)
	}
	if page, _ := s.List(ctx, Query{UserID: 1, Before: list[1].ID, Limit: 2}); len(page) != 2 || page[0].ID != list[2].ID {
		t.Fatalf("page = %+v", page)
	}
}
