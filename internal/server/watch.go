package server

import (
	"context"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/Soup9x/Riskwatch/internal/stream"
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
	ok, err := s.isEventFeed(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "stream is not a feed of a scheduled event")
		return
	}
	p, _ := principalFrom(r.Context())
	s.serveStream(w, r, p.User, -id, "browser", true)
}

// WatchPlanTile is a channel or event feed the browser plays or wants to.
type WatchPlanTile struct {
	Kind string `json:"kind"` // channel | stream
	ID   int64  `json:"id"`
	// Held: the browser already plays it.
	Held bool `json:"held"`
}

// WatchPlanRequest asks whether a set of tiles can play.
type WatchPlanRequest struct {
	Tiles []WatchPlanTile `json:"tiles"`
	// Drop are tiles the browser stops as part of the change.
	Drop []WatchPlanTile `json:"drop"`
}

// maxPlanTiles bounds a plan; multiview shows at most 4 tiles.
const maxPlanTiles = 8

// handleWatchPlan tells the browser player, before it opens anything,
// whether a multiview layout (or a switch of channel) fits the provider
// connection limits and the caller's stream limit, and which tiles reuse a
// connection that is already open.
func (s *server) handleWatchPlan(w http.ResponseWriter, r *http.Request) {
	if s.streams == nil {
		notConfigured(w, "the stream proxy")
		return
	}
	var in WatchPlanRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if len(in.Tiles) > maxPlanTiles || len(in.Drop) > maxPlanTiles {
		writeError(w, http.StatusBadRequest, "bad_request", "too many tiles")
		return
	}
	key := func(t WatchPlanTile) (int64, bool) {
		switch {
		case t.ID <= 0:
			return 0, false
		case t.Kind == "channel":
			return t.ID, true
		case t.Kind == "stream":
			return -t.ID, true
		}
		return 0, false
	}
	tiles := make([]stream.PlanTile, 0, len(in.Tiles))
	for _, t := range in.Tiles {
		id, ok := key(t)
		if !ok {
			writeError(w, http.StatusBadRequest, "bad_request", "each tile needs kind channel or stream and a positive id")
			return
		}
		tiles = append(tiles, stream.PlanTile{ID: id, Held: t.Held})
	}
	drop := make([]int64, 0, len(in.Drop))
	for _, t := range in.Drop {
		id, ok := key(t)
		if !ok {
			writeError(w, http.StatusBadRequest, "bad_request", "each dropped tile needs kind channel or stream and a positive id")
			return
		}
		drop = append(drop, id)
	}
	p, _ := principalFrom(r.Context())
	plan, err := s.streams.Plan(r.Context(), p.User.ID, p.User.MaxStreams, tiles, drop)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// Feeds are keyed by negative ids inside the proxy; answer with the
	// ids the browser sent.
	for i := range plan.Tiles {
		plan.Tiles[i].ID = in.Tiles[i].ID
	}
	writeJSON(w, http.StatusOK, plan)
}

// isEventFeed reports whether a provider stream is linked to a scheduled
// event, the only single streams the browser player (and casting) serve.
func (s *server) isEventFeed(ctx context.Context, id int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM event_stream_links WHERE stream_id = ? AND mode <> 'ignored') +
		(SELECT COUNT(*) FROM sports_event_streams WHERE stream_id = ?)`, id, id).Scan(&n)
	return n > 0, err
}
