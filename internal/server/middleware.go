package server

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// requestLogger logs one line per request. It never logs query strings and
// redacts credentials embedded in Xtream-style stream paths.
func requestLogger(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() {
				status := ww.Status()
				if status == 0 {
					status = http.StatusOK
				}
				level := slog.LevelInfo
				switch {
				case status >= 500:
					level = slog.LevelError
				case r.URL.Path == "/healthz":
					level = slog.LevelDebug
				}
				log.LogAttrs(r.Context(), level, "http request",
					slog.String("method", r.Method),
					slog.String("path", redactPath(r.URL.Path)),
					slog.Int("status", status),
					slog.Int("bytes", ww.BytesWritten()),
					slog.Duration("duration", time.Since(start)),
					slog.String("request_id", middleware.GetReqID(r.Context())),
				)
			}()
			next.ServeHTTP(ww, r)
		})
	}
}

// credentialPathPrefixes are Xtream Codes style routes of the form
// /<kind>/<username>/<password>/<rest>.
var credentialPathPrefixes = []string{"/live/", "/movie/", "/series/", "/timeshift/"}

// redactPath hides the username and password segments of credential paths
// and the token of output paths (/o/<token>/...).
func redactPath(p string) string {
	if rest, ok := strings.CutPrefix(p, "/o/"); ok {
		if _, tail, found := strings.Cut(rest, "/"); found {
			return "/o/REDACTED/" + tail
		}
		return "/o/REDACTED"
	}
	if rest, ok := strings.CutPrefix(p, "/cast/"); ok {
		if _, tail, found := strings.Cut(rest, "/"); found {
			return "/cast/REDACTED/" + tail
		}
		return "/cast/REDACTED"
	}
	for _, prefix := range credentialPathPrefixes {
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		parts := strings.SplitN(strings.TrimPrefix(p, prefix), "/", 3)
		if len(parts) < 2 {
			return p
		}
		parts[0], parts[1] = "REDACTED", "REDACTED"
		return prefix + strings.Join(parts, "/")
	}
	return p
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		next.ServeHTTP(w, r)
	})
}
