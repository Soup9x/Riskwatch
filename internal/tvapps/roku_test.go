package tvapps

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // checking digest auth
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRokuZip(t *testing.T) {
	files := fstest.MapFS{
		"manifest":           {Data: []byte("title=Riskwatch\n")},
		"source/main.brs":    {Data: []byte("sub Main()\nend sub\n")},
		"images/icon_hd.png": {Data: []byte("png")},
	}
	data, err := RokuZip(files, "http://192.168.1.20:9191")
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		got[f.Name] = string(b)
	}
	if got["manifest"] != "title=Riskwatch\n" || got["source/main.brs"] == "" || got["images/icon_hd.png"] != "png" ||
		got["config.json"] != `{"server":"http://192.168.1.20:9191"}` {
		t.Fatalf("zip = %v", got)
	}
}

func TestServerURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://192.168.1.20:9191/":   "http://192.168.1.20:9191",
		"https://rw.example.com":      "https://rw.example.com",
		"https://rw.example.com/sub/": "https://rw.example.com/sub",
		"192.168.1.20:9191":           "",
		"ftp://x":                     "",
		"http://user:pw@host":         "",
		"http://host/?x=1":            "",
		"javascript:alert(1)":         "",
	} {
		got, err := ServerURL(in)
		if (err != nil) != (want == "") || got != want {
			t.Errorf("%q = %q, %v", in, got, err)
		}
	}
}

// fakeRoku acts like a Roku's developer installer: digest auth, then a page.
func fakeRoku(t *testing.T, password, page string) (*httptest.Server, *[]string) {
	var uploads []string
	nonce := "abc123"
	field := regexp.MustCompile(`(\w+)="?([^",]*)"?`)
	h := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) } //nolint:gosec // test
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/plugin_install" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		p := map[string]string{}
		for _, m := range field.FindAllStringSubmatch(strings.TrimPrefix(r.Header.Get("Authorization"), "Digest "), -1) {
			p[m[1]] = m[2]
		}
		ha1 := h("rokudev:rokudev:" + password)
		ha2 := h("POST:/plugin_install")
		want := h(ha1 + ":" + nonce + ":" + p["nc"] + ":" + p["cnonce"] + ":auth:" + ha2)
		if p["response"] != want || p["username"] != "rokudev" {
			w.Header().Set("WWW-Authenticate", `Digest qop="auth", realm="rokudev", nonce="`+nonce+`"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f, hdr, err := r.FormFile("archive")
		if err != nil || r.FormValue("mysubmit") != "Install" {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(f)
		uploads = append(uploads, hdr.Filename+":"+string(b))
		_, _ = io.WriteString(w, page)
	}))
	t.Cleanup(srv.Close)
	return srv, &uploads
}

func installerFor(srv *httptest.Server) (RokuInstaller, string) {
	u, _ := url.Parse(srv.URL)
	return RokuInstaller{HTTP: srv.Client(), port: u.Port()}, u.Hostname()
}

func TestRokuInstall(t *testing.T) {
	srv, uploads := fakeRoku(t, "secret", `<font color="red">Install Success.</font>`)
	in, host := installerFor(srv)
	if err := in.Install(context.Background(), host, "secret", []byte("zip!")); err != nil {
		t.Fatal(err)
	}
	if len(*uploads) != 1 || (*uploads)[0] != "riskwatch-roku.zip:zip!" {
		t.Fatalf("uploads = %v", *uploads)
	}
	if err := in.Install(context.Background(), host, "wrong", []byte("zip!")); !errors.Is(err, ErrRokuPassword) {
		t.Fatalf("wrong password = %v", err)
	}
	for _, bad := range []string{"", "http://1.2.3.4", "1.2.3.4/x", "a b", "host:80"} {
		if err := in.Install(context.Background(), bad, "secret", nil); !errors.Is(err, ErrRokuHost) {
			t.Errorf("host %q = %v", bad, err)
		}
	}
}

func TestRokuInstallFailure(t *testing.T) {
	srv, _ := fakeRoku(t, "pw", `<script>trigger('Set message content', 'Install Failure: Compilation Failed.')</script>`)
	in, host := installerFor(srv)
	err := in.Install(context.Background(), host, "pw", []byte("zip"))
	if err == nil || !strings.Contains(err.Error(), "Install Failure: Compilation Failed.") {
		t.Fatalf("err = %v", err)
	}
}

func TestRokuUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	in, host := installerFor(srv)
	srv.Close()
	if err := in.Install(context.Background(), host, "pw", nil); !errors.Is(err, ErrRokuDevMode) {
		t.Fatalf("err = %v", err)
	}
}
