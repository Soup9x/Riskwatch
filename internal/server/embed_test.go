package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEmbedFraming(t *testing.T) {
	const colony = "https://colony.example.com"
	for _, tc := range []struct {
		name, path string
		origins    []string
		csp, xfo   string
	}{
		{"off by default", "/embed/watch/1", nil, "", "SAMEORIGIN"},
		{"player page", "/embed/watch/1", []string{colony}, "frame-ancestors 'self' " + colony, ""},
		{"any other page", "/watch/1", []string{colony}, "", "SAMEORIGIN"},
		{"the start page", "/", []string{colony}, "", "SAMEORIGIN"},
		{"the API", "/api/v1/health", []string{colony}, "", "SAMEORIGIN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := securityHeaders(tc.origins)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if got := w.Header().Get("Content-Security-Policy"); got != tc.csp {
				t.Errorf("CSP = %q, want %q", got, tc.csp)
			}
			if got := w.Header().Get("X-Frame-Options"); got != tc.xfo {
				t.Errorf("X-Frame-Options = %q, want %q", got, tc.xfo)
			}
		})
	}
}
