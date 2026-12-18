package server

import (
	"errors"
	"net/http"

	"github.com/Soup9x/Riskwatch/internal/slate"
)

// waitingScreensPage lists learned waiting screens.
type waitingScreensPage struct {
	Items []slate.Picture `json:"items"`
}

func (s *server) handleListWaitingScreens(w http.ResponseWriter, r *http.Request) {
	if s.slates == nil {
		notConfigured(w, "waiting screens")
		return
	}
	items, err := s.slates.List(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, waitingScreensPage{Items: items})
}

func (s *server) handleDeleteWaitingScreen(w http.ResponseWriter, r *http.Request) {
	if s.slates == nil {
		notConfigured(w, "waiting screens")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.slates.Delete(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type ignoredInput struct {
	Ignored bool `json:"ignored"`
}

func (s *server) handleSetWaitingScreenIgnored(w http.ResponseWriter, r *http.Request) {
	if s.slates == nil {
		notConfigured(w, "waiting screens")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in ignoredInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.slates.SetIgnored(r.Context(), id, in.Ignored); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// markInput names what the player shows: a channel (its relay's current
// stream) or one stream (a feed tile).
type markInput struct {
	ChannelID int64 `json:"channel_id"`
	StreamID  int64 `json:"stream_id"`
	// Waiting true teaches the picture as a waiting screen; false says it
	// isn't one (the pictures it matches are dismissed).
	Waiting bool `json:"waiting"`
}

type markResult struct {
	StreamID int64 `json:"stream_id"`
	Pictures int   `json:"pictures"`
	// Others is how many other streams the channel can switch to (0 for a
	// single feed, or a channel with no backups).
	Others int `json:"others"`
}

// handleMarkWaitingScreen: the player's "Waiting screen" button.
func (s *server) handleMarkWaitingScreen(w http.ResponseWriter, r *http.Request) {
	if s.slates == nil {
		notConfigured(w, "waiting screens")
		return
	}
	var in markInput
	if !decodeJSON(w, r, &in) {
		return
	}
	id := in.StreamID
	if id <= 0 && in.ChannelID != 0 && s.streams != nil {
		snap, _ := s.streams.Snapshot()
		for _, a := range snap {
			if a.ChannelID == in.ChannelID && a.Preset == "" && a.StreamID > 0 {
				id = a.StreamID
				break
			}
		}
	}
	if id <= 0 {
		writeError(w, http.StatusConflict, "not_playing", "that channel isn't playing right now")
		return
	}
	var (
		n   int
		err error
	)
	if in.Waiting {
		n, err = s.slates.Teach(r.Context(), id)
	} else {
		n, err = s.slates.NotWaiting(r.Context(), id)
	}
	if errors.Is(err, slate.ErrNothingSeen) {
		writeError(w, http.StatusConflict, "nothing_seen", err.Error())
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	res := markResult{StreamID: id, Pictures: n}
	if in.StreamID <= 0 && in.ChannelID > 0 && s.providers != nil {
		if _, list, err := s.providers.Store.ChannelSources(r.Context(), in.ChannelID); err == nil {
			res.Others = max(0, len(list)-1)
		}
	}
	writeJSON(w, http.StatusOK, res)
}
