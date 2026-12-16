package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestLogoProxy(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	images := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(png) }))
	defer images.Close()
	env := newEnv(t, "test-key")
	admin := env.asAdmin()
	_, viewer := env.viewer(t, "viewer", 0)
	q := "?url=" + url.QueryEscape(images.URL+"/a.png")

	rec := send(admin, "GET", "/api/v1/logo"+q, "", nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || rec.Body.Len() != len(png) ||
		rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("admin logo = %d %v", rec.Code, rec.Header())
	}
	etag := rec.Header().Get("ETag")
	if rec := send(admin, "GET", "/api/v1/logo"+q, "", map[string]string{"If-None-Match": etag}); rec.Code != 304 {
		t.Fatalf("If-None-Match = %d", rec.Code)
	}
	// Viewers can't make the server reach local addresses (here a fresh
	// URL, since an image an admin already loaded is served from cache).
	q2 := "?url=" + url.QueryEscape(images.URL+"/b.png")
	if rec := send(viewer, "GET", "/api/v1/logo"+q2, "", nil); rec.Code != 403 {
		t.Fatalf("viewer local logo = %d", rec.Code)
	}
	if rec := send(viewer, "GET", "/api/v1/logo"+q, "", nil); rec.Code != 200 {
		t.Fatalf("viewer cached logo = %d", rec.Code)
	}
	if rec := send(admin, "GET", "/api/v1/logo?url=file:///etc/passwd", "", nil); rec.Code != 400 {
		t.Fatalf("file URL = %d", rec.Code)
	}
	if rec := send(env.h, "GET", "/api/v1/logo"+q, "", nil); rec.Code != 401 {
		t.Fatalf("signed out = %d", rec.Code)
	}

	// Output clients use the token route.
	var out Outputs
	call(t, admin, "GET", "/api/v1/me/outputs", "", 200, &out)
	if rec := send(env.h, "GET", "/o/"+out.Token+"/logo"+q2, "", nil); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("output logo = %d", rec.Code)
	}
	if rec := send(env.h, "GET", "/o/0000000000000000000000000000000000000000/logo"+q, "", nil); rec.Code != 401 {
		t.Fatalf("bad token logo = %d", rec.Code)
	}
}
