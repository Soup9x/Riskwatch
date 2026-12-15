package server

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

// handleWatch streams a channel to the built-in browser player as MPEG-TS,
// through the same shared relay, failover and limits as every other output.
// The player (mpegts.js) remuxes it to fragmented MP4 in the browser, so the
// server needs no FFmpeg. HLS upstreams arrive here already joined into TS by
// the proxy. Nothing here records: it is live playback only.
func (s *server) handleWatch(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid channel id")
		return
	}
	// Another site must not use a signed-in browser to spend this user's
	// stream slots. SameSite=Lax already withholds the session cookie from
	// cross-site media requests; this is a second check.
	if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
		writeError(w, http.StatusForbidden, "cross_origin", "cross-site request refused")
		return
	}
	p, _ := principalFrom(r.Context())
	s.serveStream(w, r, p.User, id, "browser", true)
}

// handleWatchStream plays one provider stream in the browser: a feed of a
// scheduled event (such as a driver cam) that has no channel of its own.
// Only streams linked to an event can be watched this way.
func (s *server) handleWatchStream(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid stream id")
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
		writeError(w, http.StatusForbidden, "cross_origin", "cross-site request refused")
		return
	}
	var n int
	if err := s.db.QueryRowContext(r.Context(), `SELECT
		(SELECT COUNT(*) FROM event_stream_links WHERE stream_id = ? AND mode <> 'ignored') +
		(SELECT COUNT(*) FROM sports_event_streams WHERE stream_id = ?)`, id, id).Scan(&n); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if n == 0 {
		writeError(w, http.StatusNotFound, "not_found", "stream is not a feed of a scheduled event")
		return
	}
	p, _ := principalFrom(r.Context())
	s.serveStream(w, r, p.User, -id, "browser", true)
}
