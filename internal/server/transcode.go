package server

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/Soup9x/Riskwatch/internal/stream"
	"github.com/Soup9x/Riskwatch/internal/transcode"
)

// requireTranscode answers 503 when transcoding settings are not wired.
func (s *server) requireTranscode(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.transcode == nil {
			notConfigured(w, "transcoding")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// PresetStatus is a preset and whether this server can run it.
type PresetStatus struct {
	transcode.Preset
	Available bool `json:"available"`
}

func (s *server) transcodeStatus() map[string]any {
	presets := []PresetStatus{}
	for _, p := range transcode.Presets() {
		presets = append(presets, PresetStatus{Preset: p, Available: s.ffmpeg.Supports(p)})
	}
	active := 0
	if s.streams != nil {
		list, _ := s.streams.Snapshot()
		for _, a := range list {
			if a.Preset != "" {
				active++
			}
		}
	}
	set := s.transcode.Get()
	return map[string]any{"ffmpeg": s.ffmpeg, "presets": presets, "default_preset": set.DefaultPreset,
		"max_sessions": set.MaxSessions, "active": active}
}

func (s *server) handleGetTranscode(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.transcodeStatus())
}

func (s *server) handleUpdateTranscode(w http.ResponseWriter, r *http.Request) {
	var in transcode.SettingsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if _, err := s.transcode.Update(r.Context(), in); err != nil {
		var ve *transcode.ValidationError
		if errors.As(err, &ve) {
			writeError(w, http.StatusBadRequest, "invalid", ve.Msg)
			return
		}
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.transcodeStatus())
}

// appOutputs are the outputs the admin's default preset applies to. The
// browser player and "play in app" links ask for a preset explicitly.
var appOutputs = map[string]bool{"m3u": true, "xtream": true, "hdhr": true}

// streamPreset picks the preset for a stream request: ?preset= wins, then
// the default for app outputs.
func (s *server) streamPreset(r *http.Request, output string) string {
	if p := r.URL.Query().Get("preset"); p != "" {
		return p
	}
	if appOutputs[output] && s.transcode != nil {
		return s.transcode.Get().DefaultPreset
	}
	return ""
}

// playlistPreset validates ?preset= on a playlist request, so it can be
// passed on to every stream URL in it. ok is false after an error reply.
func playlistPreset(w http.ResponseWriter, r *http.Request) (string, bool) {
	p := r.URL.Query().Get("preset")
	if p == "" {
		return "", true
	}
	if _, known := transcode.Get(p); !known && p != transcode.Original {
		http.Error(w, stream.ErrUnknownPreset.Error(), http.StatusBadRequest)
		return "", false
	}
	return p, true
}

// withPreset appends ?preset= to a stream URL.
func withPreset(u, preset string) string {
	if preset == "" {
		return u
	}
	return u + "?preset=" + url.QueryEscape(preset)
}
