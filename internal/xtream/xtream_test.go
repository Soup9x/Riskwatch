package xtream

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func panel(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/player_api.php" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("username") != "demo" || q.Get("password") != "s3cret" {
			_, _ = io.WriteString(w, `{"user_info":{"auth":0}}`)
			return
		}
		switch q.Get("action") {
		case "":
			_, _ = io.WriteString(w, `{"user_info":{"auth":1,"status":"Active","exp_date":"1924992000","max_connections":"2","active_cons":0},"server_info":{}}`)
		case "get_live_categories":
			_, _ = io.WriteString(w, `[{"category_id":"1","category_name":"Sports","parent_id":0},{"category_id":2,"category_name":"News"}]`)
		case "get_live_streams":
			_, _ = io.WriteString(w, `[
			 {"num":1,"name":"Sports One ","stream_type":"live","stream_id":101,"stream_icon":"http://logo.test/1.png","epg_channel_id":"sports.one","category_id":"1","category_ids":[1]},
			 {"num":"2","name":"News 24","stream_id":"102","stream_icon":null,"epg_channel_id":null,"category_id":"2"},
			 {"num":3,"name":"broken","stream_id":null}
			]`)
		default:
			_, _ = io.WriteString(w, `[]`)
		}
	}))
}

func TestClient(t *testing.T) {
	srv := panel(t)
	defer srv.Close()
	c := &Client{HTTP: srv.Client()}
	ctx := context.Background()
	acct := Account{Server: srv.URL, Username: "demo", Password: "s3cret"}

	info, err := c.Login(ctx, acct)
	if err != nil {
		t.Fatal(err)
	}
	if info.Status != "Active" || info.MaxConnections == nil || *info.MaxConnections != 2 || info.ExpiresAt == nil || info.ExpiresAt.Year() != 2031 {
		t.Errorf("info = %+v", info)
	}

	cats, err := c.LiveCategories(ctx, acct)
	if err != nil || cats["1"] != "Sports" || cats["2"] != "News" {
		t.Fatalf("cats = %v, %v", cats, err)
	}

	var got []LiveStream
	if err := c.LiveStreams(ctx, acct, func(s LiveStream) error { got = append(got, s); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("streams = %+v", got)
	}
	if got[0].StreamID != "101" || got[0].Name != "Sports One" || got[0].EPGChannelID != "sports.one" || got[1].Icon != "" {
		t.Errorf("streams = %+v", got)
	}

	bad := acct
	bad.Password = "wrong"
	if _, err := c.Login(ctx, bad); !errors.Is(err, ErrAuth) {
		t.Errorf("bad login err = %v", err)
	}
	if err := c.LiveStreams(ctx, bad, func(LiveStream) error { return nil }); err == nil {
		t.Error("expected error for object response")
	}
}

func TestNormalizeServer(t *testing.T) {
	tests := []struct{ in, want, wantErr string }{
		{"http://panel.test:8080/", "http://panel.test:8080", ""},
		{"panel.test:8080", "http://panel.test:8080", ""},
		{"https://panel.test/player_api.php?username=a", "https://panel.test", ""},
		{"http://panel.test/base/get.php", "http://panel.test/base", ""},
		{"ftp://panel.test", "", "http"},
		{"http://u:p@panel.test", "", "own fields"},
		{"", "", "required"},
	}
	for _, tt := range tests {
		got, err := NormalizeServer(tt.in)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%q: err = %v, want %q", tt.in, err, tt.wantErr)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("%q = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestStreamURL(t *testing.T) {
	a := Account{Server: "http://p.test", Username: "a b", Password: "x/y"}
	if got := StreamURL(a, "7", ""); got != "http://p.test/live/a%20b/x%2Fy/7.ts" {
		t.Errorf("got %q", got)
	}
}
