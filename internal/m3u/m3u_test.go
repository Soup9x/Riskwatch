package m3u

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func collect(t *testing.T, input string) ([]Entry, error) {
	t.Helper()
	var out []Entry
	err := Parse(strings.NewReader(input), func(e Entry) error {
		out = append(out, e)
		return nil
	})
	return out, err
}

func TestParseSample(t *testing.T) {
	raw, err := os.ReadFile("testdata/sample.m3u")
	if err != nil {
		t.Fatal(err)
	}
	got, err := collect(t, string(raw))
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Name: "News One HD", URL: "http://provider.example.test/live/user/pass/101.ts", TvgID: "news.one", TvgName: "News One", TvgLogo: "http://logos.example.test/n1.png", GroupTitle: "News"},
		{Name: "Sports, Extra", URL: "http://provider.example.test/live/user/pass/102.ts", TvgName: "Sports, Extra", GroupTitle: "Sports | US", TvgChno: "7"},
		{Name: "Plain Channel", URL: "http://provider.example.test/plain.m3u8", GroupTitle: "Misc"},
		{Name: "http://provider.example.test/live/user/pass/104.ts", URL: "http://provider.example.test/live/user/pass/104.ts", TvgID: "bare.id", GroupTitle: "Single Quoted"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		g.Attrs = nil
		if !reflect.DeepEqual(g, w) {
			t.Errorf("entry %d:\n got  %+v\n want %+v", i, g, w)
		}
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name, in string
		wantErr  error
		wantN    int
	}{
		{"html page", "<html><body>Forbidden</body></html>\n", ErrNotM3U, 0},
		{"empty", "", ErrNotM3U, 0},
		{"header only", "#EXTM3U\n", nil, 0},
		{"bom and crlf", "\ufeff#EXTM3U\r\n#EXTINF:-1,A\r\nhttp://x.test/a\r\n", nil, 1},
		{"url without extinf", "#EXTM3U\nhttp://x.test/a\n", nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := collect(t, tt.in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if len(got) != tt.wantN {
				t.Errorf("n = %d, want %d", len(got), tt.wantN)
			}
		})
	}
}

func TestParseStopsOnCallbackError(t *testing.T) {
	stop := errors.New("stop")
	n := 0
	err := Parse(strings.NewReader("#EXTM3U\n#EXTINF:-1,A\nhttp://a\n#EXTINF:-1,B\nhttp://b\n"), func(Entry) error {
		n++
		return stop
	})
	if !errors.Is(err, stop) || n != 1 {
		t.Fatalf("err=%v n=%d", err, n)
	}
}
