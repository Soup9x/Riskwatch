package server

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Soup9x/Riskwatch/internal/auth"
	"github.com/Soup9x/Riskwatch/internal/epg"
	"github.com/Soup9x/Riskwatch/internal/health"
	"github.com/Soup9x/Riskwatch/internal/outputs"
	"github.com/Soup9x/Riskwatch/internal/providers"
	"github.com/Soup9x/Riskwatch/internal/stream"
)

// Guide window served to clients.
const (
	guidePast   = 2 * time.Hour
	guideFuture = 7 * 24 * time.Hour
)

// routesOutputs registers the client-facing routes. They authenticate with
// the per-user output token (or Xtream username + token) instead of a
// session, and have no timeout because streams are long-lived.
func (s *server) routesOutputs(r chi.Router) {
	r.Route("/o/{token}", func(r chi.Router) {
		r.Use(s.outputAuth)
		r.Get("/playlist.m3u", s.handleM3U)
		r.Get("/guide.xml", s.handleXMLTV)
		r.Get("/guide.xml.gz", s.handleXMLTV)
		r.Get("/sports.ics", s.handleSportsICal)
		r.Get("/logo", s.handleLogo)
		r.Get("/channel/{id}.m3u", s.handleChannelM3U)
		r.Get("/stream/{id}", s.handleTokenStream)
		r.Head("/stream/{id}", s.handleTokenStream)
		r.Get("/hdhr", s.handleHDHRDiscover)
		r.Get("/hdhr/discover.json", s.handleHDHRDiscover)
		r.Get("/hdhr/device.xml", s.handleHDHRDeviceXML)
		r.Get("/hdhr/lineup.json", s.handleHDHRLineup)
		r.Get("/hdhr/lineup_status.json", s.handleHDHRLineupStatus)
		r.Post("/hdhr/lineup.post", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		r.Get("/hdhr/auto/{number}", s.handleHDHRTune)
		r.Head("/hdhr/auto/{number}", s.handleHDHRTune)
	})
	// Xtream Codes compatible API: the username is the Riskwatch username
	// and the password is the user's output token.
	r.Get("/player_api.php", s.handleXtreamAPI)
	r.Post("/player_api.php", s.handleXtreamAPI)
	r.Get("/get.php", s.handleXtreamPlaylist)
	r.Get("/xmltv.php", s.handleXtreamGuide)
	r.Get("/live/{user}/{pass}/{file}", s.handleXtreamStream)
	r.Head("/live/{user}/{pass}/{file}", s.handleXtreamStream)
}

type outputUserKey struct{}

func outputUser(ctx context.Context) auth.User {
	u, _ := ctx.Value(outputUserKey{}).(auth.User)
	return u
}

// tokenFailed counts a bad output token or Xtream login per client IP and
// answers 429 once the IP is over the limit (valid tokens are never blocked:
// they are 160-bit random values, so the limit only sheds load).
func (s *server) tokenFailed(w http.ResponseWriter, r *http.Request) {
	if s.tokenLimit.Fail("ip:" + s.clientIP(r)) {
		_, wait := s.tokenLimit.Blocked("ip:" + s.clientIP(r))
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		http.Error(w, "too many invalid requests", http.StatusTooManyRequests)
		return
	}
	http.Error(w, "invalid or revoked URL", http.StatusUnauthorized)
}

func (s *server) outputAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil || s.channels == nil {
			http.Error(w, "outputs are not configured", http.StatusServiceUnavailable)
			return
		}
		u, err := s.auth.OutputUser(r.Context(), chi.URLParam(r, "token"))
		if errors.Is(err, auth.ErrUnauthorized) {
			s.tokenFailed(w, r)
			return
		}
		if err != nil {
			s.log.Error("output auth", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), outputUserKey{}, u)))
	})
}

func (s *server) tokenBase(r *http.Request) string {
	return s.publicBase(r) + "/o/" + chi.URLParam(r, "token")
}

func (s *server) lineup(w http.ResponseWriter, r *http.Request) ([]outputs.Channel, bool) {
	chans, err := outputs.Lineup(r.Context(), s.db, s.now())
	if err != nil {
		s.log.Error("lineup", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil, false
	}
	return chans, true
}

func (s *server) handleM3U(w http.ResponseWriter, r *http.Request) {
	chans, ok := s.lineup(w, r)
	if !ok {
		return
	}
	preset, ok := playlistPreset(w, r)
	if !ok {
		return
	}
	base := s.tokenBase(r)
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="riskwatch.m3u"`)
	_ = outputs.WriteM3U(w, proxiedLogos(chans, base), base+"/guide.xml", func(c outputs.Channel) string {
		return withPreset(base+"/stream/"+strconv.FormatInt(c.ID, 10)+".ts", preset)
	})
}

// handleChannelM3U is a one-channel playlist: opening it in a media player
// plays the channel (the guide's Play button). It never records anything.
func (s *server) handleChannelM3U(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	preset, ok := playlistPreset(w, r)
	if !ok {
		return
	}
	chans, ok := s.lineup(w, r)
	if !ok {
		return
	}
	for _, c := range chans {
		if c.ID == id {
			w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="channel-%d.m3u"`, id))
			base := s.tokenBase(r)
			_ = outputs.WriteM3U(w, proxiedLogos([]outputs.Channel{c}, base), "", func(c outputs.Channel) string {
				return withPreset(base+"/stream/"+strconv.FormatInt(c.ID, 10)+".ts", preset)
			})
			return
		}
	}
	http.NotFound(w, r)
}

// writeGuide writes the XMLTV guide; images are served under logoBase.
func (s *server) writeGuide(w http.ResponseWriter, r *http.Request, gz bool, logoBase string) {
	if s.epg == nil {
		http.Error(w, "the guide is not configured", http.StatusServiceUnavailable)
		return
	}
	chans, ok := s.lineup(w, r)
	if !ok {
		return
	}
	now := s.now().UTC()
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	var out io.Writer = w
	if gz {
		w.Header().Set("Content-Type", "application/gzip")
		zw := gzip.NewWriter(w)
		defer func() { _ = zw.Close() }()
		out = zw
	}
	icon := func(raw string) string { return logoURL(logoBase, raw) }
	if err := outputs.WriteXMLTV(r.Context(), out, proxiedLogos(chans, logoBase), now.Add(-guidePast), now.Add(guideFuture), s.guideExport, icon); err != nil &&
		r.Context().Err() == nil {
		s.log.Warn("writing XMLTV failed", "err", err)
	}
}

func (s *server) handleXMLTV(w http.ResponseWriter, r *http.Request) {
	s.writeGuide(w, r, strings.HasSuffix(r.URL.Path, ".gz"), s.tokenBase(r))
}

// ---- Streams ----

func (s *server) handleTokenStream(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimSuffix(chi.URLParam(r, "id"), ".ts"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	output := "m3u"
	if r.URL.Query().Get("from") == "ui" {
		output = "ui"
	}
	s.serveStream(w, r, outputUser(r.Context()), id, output, false)
}

// serveStream proxies a channel to the client through the shared relay.
// apiErrors answers failures as /api/v1 JSON errors instead of plain text.
func (s *server) serveStream(w http.ResponseWriter, r *http.Request, u auth.User, channelID int64, output string, apiErrors bool) {
	if s.streams == nil {
		if apiErrors {
			notConfigured(w, "the stream proxy")
			return
		}
		http.Error(w, "the stream proxy is not configured", http.StatusServiceUnavailable)
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "video/mp2t")
		w.WriteHeader(http.StatusOK)
		return
	}
	sub, err := s.streams.Open(r.Context(), channelID, stream.Viewer{
		UserID: u.ID, Username: u.Username, MaxStreams: u.MaxStreams,
		ClientIP: s.clientIP(r), UserAgent: r.UserAgent(), Output: output, Preset: s.streamPreset(r, output),
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		code, apiCode := streamErrorStatus(err)
		if apiErrors {
			writeError(w, code, apiCode, err.Error())
			return
		}
		http.Error(w, err.Error(), code)
		return
	}
	defer sub.Close()
	h := w.Header()
	h.Set("Content-Type", "video/mp2t")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	dw := &deadlineWriter{w: w, rc: rc}
	if err := sub.Copy(r.Context(), dw, rc.Flush); err != nil && r.Context().Err() == nil {
		s.log.Debug("stream ended", "channel_id", channelID, "user", u.Username, "err", err)
	}
}

// streamErrorStatus maps an error from opening a stream to an HTTP status
// and API error code.
func streamErrorStatus(err error) (int, string) {
	switch {
	case errors.Is(err, stream.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, stream.ErrNoSources):
		return http.StatusNotFound, "no_streams"
	case errors.Is(err, stream.ErrUserLimit):
		return http.StatusTooManyRequests, "user_limit"
	case errors.Is(err, stream.ErrProviderLimit):
		return http.StatusServiceUnavailable, "provider_limit"
	case errors.Is(err, stream.ErrNoGame):
		return http.StatusServiceUnavailable, "no_game"
	case errors.Is(err, stream.ErrUnknownPreset):
		return http.StatusBadRequest, "unknown_preset"
	case errors.Is(err, stream.ErrTranscodeOff):
		return http.StatusNotImplemented, "transcode_unavailable"
	case errors.Is(err, stream.ErrTranscodeLimit):
		return http.StatusServiceUnavailable, "transcode_limit"
	}
	return http.StatusBadGateway, "stream_unavailable"
}

// deadlineWriter drops clients that stop reading for 30 seconds.
type deadlineWriter struct {
	w  io.Writer
	rc *http.ResponseController
}

func (d *deadlineWriter) Write(p []byte) (int, error) {
	_ = d.rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return d.w.Write(p)
}

// StreamResolver adapts the provider store to the stream proxy. With a
// health store, a channel's streams come in failover order (pinned first,
// then most reliable; see package health); nil keeps the listed order.
func StreamResolver(st *providers.Store, h *health.Store) stream.Resolver { return resolver{st, h} }

type resolver struct {
	st *providers.Store
	h  *health.Store
}

// ChannelSources resolves a channel. A negative id is a single stream (the
// browser player's "watch this feed"), relayed like a one-stream channel.
func (r resolver) ChannelSources(ctx context.Context, id int64) (string, []stream.Source, error) {
	get, single := r.st.ChannelSources, id < 0
	if single {
		id, get = -id, r.st.StreamSource
	}
	name, list, err := get(ctx, id)
	if errors.Is(err, providers.ErrChannelNotFound) {
		return "", nil, stream.ErrNotFound
	}
	if err != nil {
		return "", nil, err
	}
	out := make([]stream.Source, len(list))
	for i, c := range list {
		out[i] = stream.Source(c)
	}
	if r.h != nil && !single && len(out) > 1 {
		ids := make([]int64, len(out))
		for i, c := range out {
			ids[i] = c.StreamID
		}
		// A ranking failure keeps the listed order rather than failing playback.
		if rank, err := r.h.Rank(ctx, id, ids); err == nil {
			ordered := make([]stream.Source, len(out))
			for i, j := range rank.Order {
				ordered[i] = out[j]
			}
			out = ordered
		}
	}
	return name, out, nil
}

// ---- HDHomeRun ----

// tunerCount is what we advertise to Plex/Jellyfin/Channels: the user's
// stream limit, else the sum of enabled providers' connection limits.
func (s *server) tunerCount(ctx context.Context, u auth.User) int {
	if u.MaxStreams > 0 {
		return min(u.MaxStreams, 32)
	}
	var total, unlimited int
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(max_connections), 0), COALESCE(SUM(CASE WHEN max_connections = 0 THEN 1 ELSE 0 END), 0)
		FROM providers WHERE enabled = ?`, true).Scan(&total, &unlimited)
	if unlimited > 0 || total == 0 {
		return 6
	}
	return min(total, 32)
}

// deviceID is stable per output token, so each user's virtual tuner is a
// distinct device and a rotated token appears as a new one.
func deviceID(token string) string {
	sum := sha256.Sum256([]byte("riskwatch-hdhr:" + token))
	return strings.ToUpper(hex.EncodeToString(sum[:4]))
}

type hdhrDiscover struct {
	FriendlyName    string
	Manufacturer    string
	ModelNumber     string
	FirmwareName    string
	FirmwareVersion string
	DeviceID        string
	DeviceAuth      string
	BaseURL         string
	LineupURL       string
	TunerCount      int
}

func (s *server) handleHDHRDiscover(w http.ResponseWriter, r *http.Request) {
	base := s.tokenBase(r) + "/hdhr"
	token := chi.URLParam(r, "token")
	writeJSON(w, http.StatusOK, hdhrDiscover{
		FriendlyName: "Riskwatch", Manufacturer: "Riskwatch", ModelNumber: "HDTC-2US",
		FirmwareName: "hdhomeruntc_atsc", FirmwareVersion: "20200101", DeviceID: deviceID(token), DeviceAuth: "riskwatch",
		BaseURL: base, LineupURL: base + "/lineup.json", TunerCount: s.tunerCount(r.Context(), outputUser(r.Context())),
	})
}

func (s *server) handleHDHRDeviceXML(w http.ResponseWriter, r *http.Request) {
	base := s.tokenBase(r) + "/hdhr"
	var b strings.Builder
	b.WriteString(xml.Header)
	b.WriteString(`<root xmlns="urn:schemas-upnp-org:device-1-0"><specVersion><major>1</major><minor>0</minor></specVersion><URLBase>`)
	_ = xml.EscapeText(&b, []byte(base))
	b.WriteString(`</URLBase><device><deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>` +
		`<friendlyName>Riskwatch</friendlyName><manufacturer>Riskwatch</manufacturer><modelName>HDTC-2US</modelName>` +
		`<modelNumber>HDTC-2US</modelNumber><serialNumber></serialNumber><UDN>uuid:riskwatch-`)
	b.WriteString(deviceID(chi.URLParam(r, "token")))
	b.WriteString(`</UDN></device></root>`)
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = io.WriteString(w, b.String())
}

type hdhrLineupEntry struct {
	GuideNumber string
	GuideName   string
	URL         string
}

func (s *server) handleHDHRLineup(w http.ResponseWriter, r *http.Request) {
	chans, ok := s.lineup(w, r)
	if !ok {
		return
	}
	base := s.tokenBase(r) + "/hdhr/auto/v"
	out := make([]hdhrLineupEntry, len(chans))
	for i, c := range chans {
		n := strconv.Itoa(c.Number)
		out[i] = hdhrLineupEntry{GuideNumber: n, GuideName: c.Name, URL: base + n}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleHDHRLineupStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ScanInProgress": 0, "ScanPossible": 1, "Source": "Cable", "SourceList": []string{"Cable"}})
}

func (s *server) handleHDHRTune(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(strings.TrimPrefix(chi.URLParam(r, "number"), "v"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	chans, ok := s.lineup(w, r)
	if !ok {
		return
	}
	for _, c := range chans {
		if c.Number == n {
			s.serveStream(w, r, outputUser(r.Context()), c.ID, "hdhr", false)
			return
		}
	}
	http.NotFound(w, r)
}

// ---- Xtream Codes API ----

// xtreamUser authenticates username/password query parameters.
func (s *server) xtreamUser(w http.ResponseWriter, r *http.Request, user, pass string) (auth.User, bool) {
	if s.auth == nil || s.channels == nil {
		http.Error(w, "outputs are not configured", http.StatusServiceUnavailable)
		return auth.User{}, false
	}
	u, err := s.auth.XtreamUser(r.Context(), user, pass)
	if errors.Is(err, auth.ErrUnauthorized) {
		s.tokenFailed(w, r)
		return u, false
	}
	if err != nil {
		s.log.Error("xtream auth", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return u, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return u, true
}

func xtreamCreds(r *http.Request) (string, string) {
	q := r.URL.Query()
	user, pass := q.Get("username"), q.Get("password")
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err == nil {
			if v := r.PostForm.Get("username"); v != "" {
				user = v
			}
			if v := r.PostForm.Get("password"); v != "" {
				pass = v
			}
		}
	}
	return user, pass
}

func (s *server) xtreamBase(r *http.Request, u auth.User, token string) string {
	return s.publicBase(r) + "/live/" + u.Username + "/" + token + "/"
}

func categoryID(c outputs.Channel) string { return strconv.FormatInt(c.GroupID, 10) }

func (s *server) handleXtreamAPI(w http.ResponseWriter, r *http.Request) {
	user, pass := xtreamCreds(r)
	u, ok := s.xtreamUser(w, r, user, pass)
	if !ok {
		return
	}
	q := r.URL.Query()
	action := q.Get("action")
	if action == "" && r.Method == http.MethodPost {
		action = r.PostForm.Get("action")
	}
	switch action {
	case "":
		s.xtreamLogin(w, r, u, pass)
	case "get_live_categories":
		chans, ok := s.lineup(w, r)
		if !ok {
			return
		}
		seen := map[int64]bool{}
		out := []map[string]any{}
		for _, c := range chans {
			if seen[c.GroupID] {
				continue
			}
			seen[c.GroupID] = true
			name := c.Group
			if name == "" {
				name = "Uncategorised"
			}
			out = append(out, map[string]any{"category_id": categoryID(c), "category_name": name, "parent_id": 0})
		}
		writeJSON(w, http.StatusOK, out)
	case "get_live_streams":
		chans, ok := s.lineup(w, r)
		if !ok {
			return
		}
		cat := q.Get("category_id")
		out := []map[string]any{}
		for _, c := range chans {
			if cat != "" && cat != categoryID(c) {
				continue
			}
			out = append(out, map[string]any{
				"num": c.Number, "name": c.Name, "stream_type": "live", "stream_id": c.ID, "stream_icon": logoURL(s.publicBase(r)+"/o/"+pass, c.Logo),
				"epg_channel_id": c.XMLTVID(), "added": "0", "is_adult": "0", "category_id": categoryID(c),
				"category_ids": []int64{c.GroupID}, "custom_sid": "", "tv_archive": 0, "direct_source": "", "tv_archive_duration": 0,
			})
		}
		writeJSON(w, http.StatusOK, out)
	case "get_short_epg", "get_simple_data_table":
		s.xtreamEPG(w, r, action == "get_simple_data_table")
	case "get_vod_categories", "get_vod_streams", "get_series_categories", "get_series":
		// Riskwatch is live TV only.
		writeJSON(w, http.StatusOK, []any{})
	case "get_vod_info", "get_series_info":
		writeJSON(w, http.StatusOK, map[string]any{})
	default:
		writeJSON(w, http.StatusOK, []any{})
	}
}

func (s *server) xtreamLogin(w http.ResponseWriter, r *http.Request, u auth.User, token string) {
	now := s.now()
	host, port, err := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(s.publicBase(r), "https://"), "http://"))
	scheme := "http"
	if strings.HasPrefix(s.publicBase(r), "https://") {
		scheme = "https"
	}
	if err != nil {
		host = strings.TrimPrefix(strings.TrimPrefix(s.publicBase(r), "https://"), "http://")
		port = "80"
		if scheme == "https" {
			port = "443"
		}
	}
	httpsPort := ""
	if scheme == "https" {
		httpsPort = port
	}
	active := 0
	if s.streams != nil {
		streams, _ := s.streams.Snapshot()
		for _, a := range streams {
			for _, v := range a.Viewers {
				if v.UserID == u.ID {
					active++
				}
			}
		}
	}
	maxConns := s.tunerCount(r.Context(), u)
	writeJSON(w, http.StatusOK, map[string]any{
		"user_info": map[string]any{
			"username": u.Username, "password": token, "message": "Riskwatch", "auth": 1, "status": "Active",
			"exp_date": nil, "is_trial": "0", "active_cons": strconv.Itoa(active), "created_at": strconv.FormatInt(u.CreatedAt.Unix(), 10),
			"max_connections": strconv.Itoa(maxConns), "allowed_output_formats": []string{"ts"},
		},
		"server_info": map[string]any{
			"url": host, "port": port, "https_port": httpsPort, "server_protocol": scheme, "rtmp_port": "",
			"timezone": "UTC", "timestamp_now": now.Unix(), "time_now": now.UTC().Format(time.DateTime), "process": true,
		},
	})
}

func (s *server) xtreamEPG(w http.ResponseWriter, r *http.Request, full bool) {
	q := r.URL.Query()
	id, err := strconv.ParseInt(q.Get("stream_id"), 10, 64)
	if err != nil || s.epg == nil {
		writeJSON(w, http.StatusOK, map[string]any{"epg_listings": []any{}})
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 4
	}
	now := s.now().UTC()
	from, to := now, now.Add(24*time.Hour)
	if full {
		from, to = now.Add(-12*time.Hour), now.Add(guideFuture)
	}
	xid := "riskwatch." + strconv.FormatInt(id, 10)
	list := []map[string]any{}
	err = s.guideExport(r.Context(), []int64{id}, from, to, func(ec epg.ExportChannel) error {
		for _, p := range ec.Programmes {
			if !full && len(list) >= limit {
				break
			}
			e := map[string]any{
				"id": strconv.FormatInt(p.ID, 10), "epg_id": "", "title": b64(p.Title), "lang": "",
				"start": p.Start.Format(time.DateTime), "end": p.Stop.Format(time.DateTime), "description": b64(p.Description),
				"channel_id": xid, "start_timestamp": strconv.FormatInt(p.Start.Unix(), 10), "stop_timestamp": strconv.FormatInt(p.Stop.Unix(), 10),
			}
			if full {
				e["now_playing"] = boolInt(!now.Before(p.Start) && now.Before(p.Stop))
				e["has_archive"] = 0
			}
			list = append(list, e)
		}
		return nil
	})
	if err != nil {
		s.log.Warn("xtream epg", "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"epg_listings": list})
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *server) handleXtreamPlaylist(w http.ResponseWriter, r *http.Request) {
	user, pass := xtreamCreds(r)
	u, ok := s.xtreamUser(w, r, user, pass)
	if !ok {
		return
	}
	chans, ok := s.lineup(w, r)
	if !ok {
		return
	}
	preset, ok := playlistPreset(w, r)
	if !ok {
		return
	}
	base := s.xtreamBase(r, u, pass)
	guide := s.publicBase(r) + "/o/" + pass + "/guide.xml"
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="riskwatch.m3u"`)
	_ = outputs.WriteM3U(w, proxiedLogos(chans, s.publicBase(r)+"/o/"+pass), guide, func(c outputs.Channel) string {
		return withPreset(base+strconv.FormatInt(c.ID, 10)+".ts", preset)
	})
}

func (s *server) handleXtreamGuide(w http.ResponseWriter, r *http.Request) {
	user, pass := xtreamCreds(r)
	if _, ok := s.xtreamUser(w, r, user, pass); !ok {
		return
	}
	s.writeGuide(w, r, false, s.publicBase(r)+"/o/"+pass)
}

func (s *server) handleXtreamStream(w http.ResponseWriter, r *http.Request) {
	u, ok := s.xtreamUser(w, r, chi.URLParam(r, "user"), chi.URLParam(r, "pass"))
	if !ok {
		return
	}
	file := chi.URLParam(r, "file")
	if i := strings.LastIndexByte(file, '.'); i > 0 {
		file = file[:i]
	}
	id, err := strconv.ParseInt(file, 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveStream(w, r, u, id, "xtream", false)
}
