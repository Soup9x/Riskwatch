package server

import (
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const uiNotBuilt = `<!doctype html><html><head><meta charset="utf-8"><title>Riskwatch</title></head>
<body style="font-family:sans-serif;background:#0b0f17;color:#e5e7eb;padding:2rem">
<h1>Riskwatch is running</h1><p>The web UI has not been built into this binary. Run <code>make web</code> and rebuild.</p>
</body></html>`

// spaHandler serves files from the built UI and falls back to index.html for
// client-side routes. Hashed files under /assets/ are cached forever.
func spaHandler(ui fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")

		if ui != nil && name != "" && name != "index.html" {
			if st, err := fs.Stat(ui, name); err == nil && !st.IsDir() {
				switch {
				case strings.HasPrefix(name, "assets/"):
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				default:
					// The service worker and web app manifest must be
					// rechecked, or an update never reaches installed apps.
					w.Header().Set("Cache-Control", "no-cache")
				}
				if path.Ext(name) == ".webmanifest" {
					w.Header().Set("Content-Type", "application/manifest+json")
				}
				http.ServeFileFS(w, r, ui, name) //nolint:gosec // name is path.Clean-ed and fs.FS rejects ".." segments
				return
			}
			// A missing file with an extension (e.g. a stale .js chunk) is a
			// real 404, not a client-side route.
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
		}

		index, err := readIndex(ui)
		if err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(uiNotBuilt))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	}
}

func readIndex(ui fs.FS) ([]byte, error) {
	if ui == nil {
		return nil, errors.New("no ui")
	}
	return fs.ReadFile(ui, "index.html")
}
