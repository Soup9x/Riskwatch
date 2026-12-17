package server

import (
	"net/http"
	"strings"

	"github.com/Soup9x/Riskwatch/internal/auto"
)

// requireAuto answers 503 when automatic channels are not wired.
func (s *server) requireAuto(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.auto == nil {
			notConfigured(w, "automatic channels")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) handleListAutoSources(w http.ResponseWriter, r *http.Request) {
	list, err := s.auto.Store.ListSources(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleCreateAutoSource(w http.ResponseWriter, r *http.Request) {
	var in auto.SourceInput
	if !decodeJSON(w, r, &in) {
		return
	}
	src, err := s.auto.Store.CreateSource(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auto.MarkDirty()
	writeJSON(w, http.StatusCreated, src)
}

func (s *server) handleGetAutoSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	src, err := s.auto.Store.GetSource(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, src)
}

func (s *server) handleUpdateAutoSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in auto.SourceInput
	if !decodeJSON(w, r, &in) {
		return
	}
	src, err := s.auto.Store.UpdateSource(r.Context(), id, in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auto.MarkDirty()
	writeJSON(w, http.StatusOK, src)
}

func (s *server) handleDeleteAutoSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.auto.Store.DeleteSource(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auto.MarkDirty()
	w.WriteHeader(http.StatusNoContent)
}

// handlePreviewAutoSourceDraft previews unsaved source settings (the
// Add/Edit form): ?source_id= names the source being edited, none is a new one.
func (s *server) handlePreviewAutoSourceDraft(w http.ResponseWriter, r *http.Request) {
	var in auto.SourceInput
	if !decodeJSON(w, r, &in) {
		return
	}
	p, err := s.auto.PreviewDraft(r.Context(), queryInt64(r, "source_id"), in, r.URL.Query().Get("kind"), queryInt(r, "limit"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handlePreviewAutoSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	p, err := s.auto.Preview(r.Context(), id, r.URL.Query().Get("kind"), queryInt(r, "limit"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handleGetAutoSettings(w http.ResponseWriter, r *http.Request) {
	set, err := s.auto.Store.Settings(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}

func (s *server) handleUpdateAutoSettings(w http.ResponseWriter, r *http.Request) {
	var in auto.SettingsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	set, err := s.auto.Store.UpdateSettings(r.Context(), in)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auto.MarkDirty()
	writeJSON(w, http.StatusOK, set)
}

// autoStatus is the last run's result.
type autoStatus struct {
	Last *auto.Result `json:"last"`
}

func (s *server) handleAutoStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, autoStatus{Last: s.auto.LastResult()})
}

func (s *server) handleRunAuto(w http.ResponseWriter, r *http.Request) {
	res, err := s.auto.Run(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// issueList is the Fix screen's list.
type issueList struct {
	Items   []auto.Issue      `json:"items"`
	Summary auto.IssueSummary `json:"summary"`
}

func (s *server) handleListAutoIssues(w http.ResponseWriter, r *http.Request) {
	list, sum, err := s.auto.Issues(r.Context(), r.URL.Query().Get("kind"), queryBool(r, "dismissed"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, issueList{Items: list, Summary: sum})
}

func (s *server) handleLinkSuggested(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MinConfidence float64 `json:"min_confidence"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &in) {
		return
	}
	res, err := s.auto.LinkSuggested(r.Context(), in.MinConfidence)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleBulkAutoIssues dismisses, restores or marks "not an event" many
// Fix screen issues at once (one league group), running automatic channels
// once at the end.
func (s *server) handleBulkAutoIssues(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs    []int64 `json:"ids"`
		Action string  `json:"action"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	res, err := s.auto.BulkIssues(r.Context(), in.IDs, in.Action)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleDismissAutoIssue(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Dismissed bool `json:"dismissed"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.auto.Store.DismissIssue(r.Context(), id, in.Dismissed); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleStreamEventCandidates(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	list, err := s.auto.Candidates(r.Context(), id, 8)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleSetStreamEventLink stores the user's fix for a stream and re-runs
// automatic management so the channel follows at once.
func (s *server) handleSetStreamEventLink(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in auto.LinkInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.auto.Store.SetLink(r.Context(), id, in); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	res, err := s.auto.Run(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleListAutoIgnored(w http.ResponseWriter, r *http.Request) {
	list, err := s.auto.Store.ListIgnored(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleRestoreAutoIgnored(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if r.URL.Query().Get("all") == "true" {
		if _, err := s.auto.Store.RestoreAllIgnored(r.Context()); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		s.auto.MarkDirty()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Query().Get("finished") == "true" {
		if _, err := s.auto.Store.ClearFinishedIgnored(r.Context()); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if key == "" {
		writeError(w, http.StatusBadRequest, "invalid", "key, all=true or finished=true is required")
		return
	}
	if err := s.auto.Store.RestoreIgnored(r.Context(), key); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.auto.MarkDirty()
	w.WriteHeader(http.StatusNoContent)
}
