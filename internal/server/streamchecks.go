package server

import (
	"net/http"

	"github.com/Soup9x/Riskwatch/internal/verify"
)

// streamChecksPage is the list of caption checks with the streams being
// checked right now.
type streamChecksPage struct {
	Items    []verify.Check  `json:"items"`
	Total    int             `json:"total"`
	Running  []int64         `json:"running"`
	Settings verify.Settings `json:"settings"`
}

// handleListStreamChecks lists wrong-game checks, wrong ones first.
// ?verdict= keeps one verdict; ?current=true keeps those that still apply.
func (s *server) handleListStreamChecks(w http.ResponseWriter, r *http.Request) {
	if s.checks == nil {
		notConfigured(w, "stream checks")
		return
	}
	v := r.URL.Query().Get("verdict")
	if v != "" && v != verify.Match && v != verify.Wrong && v != verify.Unknown {
		writeError(w, http.StatusBadRequest, "invalid_verdict", "verdict must be match, wrong or unknown")
		return
	}
	items, total, err := s.checks.List(r.Context(), verify.Filter{Verdict: v, Current: r.URL.Query().Get("current") == "true",
		Limit: queryIntDefault(r, "limit", 100), Offset: queryInt(r, "offset")})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	p := streamChecksPage{Items: items, Total: total, Running: []int64{}, Settings: s.checks.Settings()}
	if s.checker != nil {
		p.Running = s.checker.Running()
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handleGetStreamCheckSettings(w http.ResponseWriter, _ *http.Request) {
	if s.checks == nil {
		notConfigured(w, "stream checks")
		return
	}
	writeJSON(w, http.StatusOK, s.checks.Settings())
}

func (s *server) handleUpdateStreamCheckSettings(w http.ResponseWriter, r *http.Request) {
	if s.checks == nil {
		notConfigured(w, "stream checks")
		return
	}
	var in verify.SettingsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	set, err := s.checks.UpdateSettings(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}

// handleRecheckStream starts a check of a stream in the background.
func (s *server) handleRecheckStream(w http.ResponseWriter, r *http.Request) {
	if s.checker == nil {
		notConfigured(w, "stream checks")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.checker.CheckNow(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleSetStreamCheckIgnored dismisses (or restores) a wrong verdict.
func (s *server) handleSetStreamCheckIgnored(w http.ResponseWriter, r *http.Request) {
	if s.checks == nil {
		notConfigured(w, "stream checks")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Ignored bool `json:"ignored"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	c, err := s.checks.SetIgnored(r.Context(), id, in.Ignored)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}
