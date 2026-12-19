package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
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
	// Device asks the server to play the cast on one of the TVs it knows
	// (GET /cast/devices): it tells the TV to load the URL itself, so any
	// browser or phone can cast.
	Device string `json:"device"`
	// Title is shown on the TV while it plays.
	Title string `json:"title"`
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
	// Device is the TV's name when the server cast to it.
	Device string `json:"device,omitempty"`
}

// CastStatus is how a cast is doing: pending (the TV hasn't asked yet),
// starting, running or ended.
type CastStatus struct {
	ID     int64  `json:"id"`
	State  string `json:"state"`
	Device string `json:"device,omitempty"`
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

// castBase is the address a TV the browser casts to uses:
// RISKWATCH_CAST_URL (the home network's address), else the public base.
// A caller away from home (a public address, e.g. on a friend's wifi) casts
// to a TV on that network, which can only reach the public base.
func (s *server) castBase(r *http.Request) string {
	if s.castURL != "" && !s.callerAway(r) {
		return s.castURL
	}
	return s.publicBase(r)
}

// callerAway reports whether the caller came from a public address, so
// not from the server's own network.
func (s *server) callerAway(r *http.Request) bool {
	a, err := netip.ParseAddr(s.clientIP(r))
	if err != nil {
		return false
	}
	a = a.Unmap()
	return !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast()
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
	var dev cast.Device
	if in.Device != "" {
		if s.castDevices == nil {
			notConfigured(w, "casting from the server")
			return
		}
		var err error
		if dev, err = s.castDevices.Get(r.Context(), in.Device); err != nil {
			if errors.Is(err, cast.ErrNoDevice) {
				writeError(w, http.StatusNotFound, "no_device", "that TV isn't known to Riskwatch any more: look for TVs again")
			} else {
				s.writeDomainError(w, r, err)
			}
			return
		}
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
	if in.Device != "" {
		s.castToDevice(w, r, sess, dev, in, base)
		return
	}
	link := base + "/cast/" + sess.Token + "/live.m3u8"
	writeJSON(w, http.StatusCreated, CastSession{ID: sess.ID, URL: link, Local: isLocalURL(link)})
}

// castPlayWait bounds telling a TV to play: waking its player and loading
// the first segments can take a while.
const castPlayWait = 40 * time.Second

// castToDevice tells a TV to play the new cast. The TV is on the server's
// network, so the URL is RISKWATCH_CAST_URL, else the address the caller
// used, else (localhost) this machine's address towards the TV.
func (s *server) castToDevice(w http.ResponseWriter, r *http.Request, sess *cast.Session, dev cast.Device, in CastRequest, base string) {
	if s.castURL == "" {
		base = s.requestBase(r)
	}
	if isLocalURL(base) {
		base = lanBase(r.Context(), base, dev.Addr())
	}
	link := base + "/cast/" + sess.Token + "/live.m3u8"
	title := strings.TrimSpace(in.Title)
	if title == "" || len(title) > 200 {
		title = "Riskwatch"
	}
	ctx, cancel := context.WithTimeout(r.Context(), castPlayWait)
	defer cancel()
	if err := s.castDevices.CC.Play(ctx, dev.Addr(), cast.Media{URL: link, Title: title}); err != nil {
		sess.Stop()
		s.log.Info("cast to a TV failed", "device", dev.Name, "err", err)
		msg := "Riskwatch couldn't reach " + dev.Name + ". Check that it is on and on the same network."
		switch {
		case errors.Is(err, cast.ErrLoad):
			msg = dev.Name + " couldn't play the stream. Its format may not be supported: try a converted stream."
		case errors.Is(err, cast.ErrLaunch):
			msg = dev.Name + " didn't start its player. Try again, or wake the TV first."
		case errors.Is(err, cast.ErrNoAnswer):
			msg = dev.Name + " didn't answer in time."
		}
		writeError(w, http.StatusBadGateway, "cast_failed", msg)
		return
	}
	cc, addr := s.castDevices.CC, dev.Addr()
	sess.SetDevice(dev.Name, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = cc.StopIfPlaying(ctx, addr, link)
	})
	writeJSON(w, http.StatusCreated, CastSession{ID: sess.ID, URL: link, Local: isLocalURL(link), Device: dev.Name})
}

// lanBase replaces a localhost base URL's host with this machine's address
// on the route to addr (no packet is sent), keeping scheme and port.
func lanBase(ctx context.Context, base, addr string) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		return base
	}
	defer func() { _ = c.Close() }()
	ip := c.LocalAddr().(*net.UDPAddr).IP //nolint:forcetypeassert // a UDP dial has a UDP address
	if p := u.Port(); p != "" {
		u.Host = net.JoinHostPort(ip.String(), p)
	} else {
		u.Host = ip.String()
	}
	return strings.TrimSuffix(u.String(), "/")
}

// handleCastStatus reports one of the caller's casts, so a page can follow
// a cast the server started on a TV. Ended casts are 404.
func (s *server) handleCastStatus(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid cast id")
		return
	}
	p, _ := principalFrom(r.Context())
	var sess *cast.Session
	if s.cast != nil {
		sess = s.cast.Find(p.User.ID, id)
	}
	if sess == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such cast")
		return
	}
	writeJSON(w, http.StatusOK, CastStatus{ID: sess.ID, State: sess.State(), Device: sess.Device()})
}

// handleCastDevices lists the TVs the server can cast to: saved ones and
// any a network scan finds (?refresh=true scans again).
func (s *server) handleCastDevices(w http.ResponseWriter, r *http.Request) {
	if s.castDevices == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []cast.Device{}})
		return
	}
	near, _ := netip.ParseAddr(s.clientIP(r))
	list, err := s.castDevices.List(r.Context(), r.URL.Query().Get("refresh") == "true", near)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if list == nil {
		list = []cast.Device{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

// CastDeviceInput adds a TV by address.
type CastDeviceInput struct {
	Host string `json:"host"`
	Name string `json:"name"`
}

// handleAddCastDevice saves a TV after checking a Chromecast answers there.
// Admins only: it makes the server connect to an address on its network.
func (s *server) handleAddCastDevice(w http.ResponseWriter, r *http.Request) {
	if s.castDevices == nil {
		notConfigured(w, "casting from the server")
		return
	}
	var in CastDeviceInput
	if !decodeJSON(w, r, &in) {
		return
	}
	host, port, err := cast.ParseHost(in.Host)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	dev, err := s.castDevices.Add(ctx, host, port, in.Name)
	switch {
	case errors.Is(err, cast.ErrUnreached):
		writeError(w, http.StatusUnprocessableEntity, "unreachable", err.Error())
	case err != nil:
		s.writeDomainError(w, r, err)
	default:
		writeJSON(w, http.StatusCreated, dev)
	}
}

// handleDeleteCastDevice forgets a saved TV.
func (s *server) handleDeleteCastDevice(w http.ResponseWriter, r *http.Request) {
	id, err := url.PathUnescape(chi.URLParam(r, "id"))
	if err != nil || s.castDevices == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such TV")
		return
	}
	if err := s.castDevices.Remove(r.Context(), id); err != nil {
		if errors.Is(err, cast.ErrNoDevice) {
			writeError(w, http.StatusNotFound, "not_found", "no such TV")
		} else {
			s.writeDomainError(w, r, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
