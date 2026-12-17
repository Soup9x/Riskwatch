package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Soup9x/Riskwatch/internal/cast"
	"github.com/Soup9x/Riskwatch/internal/stream"
	"github.com/Soup9x/Riskwatch/internal/transcode"
)

// CastRequest asks for a URL a TV can play (Chromecast, AirPlay).
type CastRequest struct {
	Kind   string `json:"kind"` // channel | stream
	ID     int64  `json:"id"`
	Preset string `json:"preset"`
	// Held: the browser plays it now and stops when the TV takes over, so
	// the cast may briefly hold one stream more than the user's limit.
	Held bool `json:"held"`
	// Client "tv" is a Riskwatch TV app playing the HLS itself: the
	// streaming log shows it as output "tv" with the app's User-Agent.
	// Client "phone" is the web app on an iPhone or iPad playing the HLS
	// itself in Safari's own player (picture in picture, AirPlay, lock
	// screen): the streaming log shows it as output "browser" with the
	// device's User-Agent.
	Client string `json:"client"`
}

// CastSession is a cast the TV can open.
type CastSession struct {
	ID int64 `json:"id"`
	// URL is a live HLS playlist that works without signing in. It is a
	// secret: anyone on the network who has it can watch until it ends.
	URL string `json:"url"`
	// Local is true when the URL names this computer (localhost), which a
	// TV can't reach: set RISKWATCH_CAST_URL or open Riskwatch by its
	// network address.
	Local bool `json:"local"`
}

// castPlaylistWait bounds how long the TV's first playlist request waits
// for the stream to start and the first segments to be cut.
const castPlaylistWait = 25 * time.Second

func (s *server) routesCast(r chi.Router) {
	r.Route("/cast/{token}", func(r chi.Router) {
		r.Use(castCORS)
		r.Get("/live.m3u8", s.handleCastPlaylist)
		r.Get("/{seq}.ts", s.handleCastSegment)
		r.Options("/*", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	})
}

// castCORS lets a cast receiver (a web page on the TV, served by Google)
// fetch the playlist and segments. The token in the path is the only
// credential, so no cookies are involved.
func castCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Range, Content-Type")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// castBase is the address TVs use: RISKWATCH_CAST_URL, else the public base.
func (s *server) castBase(r *http.Request) string {
	if s.castURL != "" {
		return s.castURL
	}
	return s.publicBase(r)
}

// isLocalURL reports whether a URL names this machine, which a TV can't reach.
func isLocalURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// handleCreateCast checks that the channel can play within the provider
// and user limits, then registers a cast and returns its URL. Nothing opens
// until the TV asks for the playlist.
func (s *server) handleCreateCast(w http.ResponseWriter, r *http.Request) {
	if s.streams == nil || s.cast == nil {
		notConfigured(w, "the stream proxy")
		return
	}
	var in CastRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.ID <= 0 || (in.Kind != "channel" && in.Kind != "stream") {
		writeError(w, http.StatusBadRequest, "bad_request", "kind must be channel or stream, with a positive id")
		return
	}
	if in.Preset == transcode.Original {
		in.Preset = ""
	}
	if in.Preset != "" {
		p, ok := transcode.Get(in.Preset)
		if !ok {
			writeError(w, http.StatusBadRequest, "unknown_preset", stream.ErrUnknownPreset.Error())
			return
		}
		if !s.ffmpeg.Supports(p) {
			writeError(w, http.StatusNotImplemented, "transcode_unavailable", stream.ErrTranscodeOff.Error())
			return
		}
	}
	key := in.ID
	if in.Kind == "stream" {
		ok, err := s.isEventFeed(r.Context(), in.ID)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "stream is not a feed of a scheduled event")
			return
		}
		key = -in.ID
	}
	p, _ := principalFrom(r.Context())
	u := p.User
	maxStreams := u.MaxStreams
	if in.Held && maxStreams > 0 {
		maxStreams++ // the browser hands its stream over to the TV
	}
	plan, err := s.streams.Plan(r.Context(), u.ID, maxStreams, []stream.PlanTile{{ID: key, Held: in.Held}}, nil)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if !plan.Fits {
		t := plan.Tiles[0]
		switch t.Status {
		case stream.TileUnavailable:
			writeError(w, http.StatusNotFound, "no_streams", stream.ErrNoSources.Error())
		case stream.TileBlocked:
			writeError(w, http.StatusServiceUnavailable, "provider_limit", stream.ErrProviderLimit.Error())
		default:
			writeError(w, http.StatusTooManyRequests, "user_limit", stream.ErrUserLimit.Error())
		}
		return
	}
	viewer := stream.Viewer{UserID: u.ID, Username: u.Username, MaxStreams: maxStreams,
		ClientIP: s.clientIP(r), UserAgent: "cast", Output: "cast", Preset: in.Preset}
	switch in.Client {
	case "tv":
		viewer.UserAgent, viewer.Output = r.UserAgent(), "tv"
	case "phone":
		viewer.UserAgent, viewer.Output = r.UserAgent(), "browser"
	}
	sess, err := s.cast.Create(u.ID, fmt.Sprintf("%s:%d", in.Kind, in.ID), func(ctx context.Context) (cast.Source, error) {
		sub, err := s.streams.Open(ctx, key, viewer)
		if err != nil {
			return nil, err
		}
		return sub, nil
	})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	base := s.castBase(r)
	if in.Client == "tv" {
		base = s.requestBase(r) // the app reached us here, so it can again
	}
	link := base + "/cast/" + sess.Token + "/live.m3u8"
	writeJSON(w, http.StatusCreated, CastSession{ID: sess.ID, URL: link, Local: isLocalURL(link)})
}

// handleStopCast ends one of the caller's casts and releases its stream.
func (s *server) handleStopCast(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid cast id")
		return
	}
	p, _ := principalFrom(r.Context())
	if s.cast == nil || !s.cast.Stop(p.User.ID, id) {
		writeError(w, http.StatusNotFound, "not_found", "no such cast")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// castSession finds the cast named by the URL's token; bad tokens count
// towards the same per-IP limit as bad output tokens.
func (s *server) castSession(w http.ResponseWriter, r *http.Request) *cast.Session {
	if s.cast != nil {
		if sess := s.cast.Get(chi.URLParam(r, "token")); sess != nil {
			return sess
		}
	}
	s.tokenFailed(w, r)
	return nil
}

func (s *server) handleCastPlaylist(w http.ResponseWriter, r *http.Request) {
	sess := s.castSession(w, r)
	if sess == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), castPlaylistWait)
	defer cancel()
	body, err := sess.Playlist(ctx, func(seq int64) string { return strconv.FormatInt(seq, 10) + ".ts" })
	if err != nil {
		switch {
		case r.Context().Err() != nil:
		case errors.Is(err, cast.ErrNotReady):
			w.Header().Set("Retry-After", "2")
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
		case errors.Is(err, cast.ErrEnded):
			http.Error(w, err.Error(), http.StatusGone)
		default:
			code, _ := streamErrorStatus(err)
			s.log.Debug("cast could not start", "err", err)
			http.Error(w, err.Error(), code)
		}
		return
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	_, _ = w.Write([]byte(body))
}

func (s *server) handleCastSegment(w http.ResponseWriter, r *http.Request) {
	sess := s.castSession(w, r)
	if sess == nil {
		return
	}
	seq, err := strconv.ParseInt(chi.URLParam(r, "seq"), 10, 64)
	if err != nil || seq < 0 {
		http.NotFound(w, r)
		return
	}
	data, err := sess.Segment(seq)
	if err != nil {
		code := http.StatusNotFound
		if errors.Is(err, cast.ErrEnded) {
			code = http.StatusGone
		}
		http.Error(w, err.Error(), code)
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}
