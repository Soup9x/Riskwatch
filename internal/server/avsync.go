package server

import (
	"net/http"
	"strconv"
)

// playingStream is the stream a channel's relay plays now (its original,
// not a transcode), or 0.
func (s *server) playingStream(channelID int64) int64 {
	if s.streams == nil || channelID == 0 {
		return 0
	}
	snap, _ := s.streams.Snapshot()
	for _, a := range snap {
		if a.ChannelID == channelID && a.Preset == "" && a.StreamID > 0 {
			return a.StreamID
		}
	}
	return 0
}

// avSyncTarget reads stream_id, else channel_id (the stream it plays now).
func (s *server) avSyncTarget(w http.ResponseWriter, streamID, channelID int64) (int64, bool) {
	if streamID > 0 {
		return streamID, true
	}
	if id := s.playingStream(channelID); id > 0 {
		return id, true
	}
	writeError(w, http.StatusConflict, "not_playing", "that channel isn't playing right now")
	return 0, false
}

// handleGetAVSync: the player's sound sync control asks what it adjusts.
func (s *server) handleGetAVSync(w http.ResponseWriter, r *http.Request) {
	if s.providers == nil {
		notConfigured(w, "providers")
		return
	}
	q := r.URL.Query()
	streamID, _ := strconv.ParseInt(q.Get("stream_id"), 10, 64)
	channelID, _ := strconv.ParseInt(q.Get("channel_id"), 10, 64)
	id, ok := s.avSyncTarget(w, streamID, channelID)
	if !ok {
		return
	}
	a, err := s.providers.Store.AVSyncOf(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

type avSyncInput struct {
	ChannelID int64 `json:"channel_id"`
	StreamID  int64 `json:"stream_id"`
	OffsetMs  int   `json:"offset_ms"`
	Group     bool  `json:"group"`
}

// handleSetAVSync stores the offset and applies it to connections open now.
func (s *server) handleSetAVSync(w http.ResponseWriter, r *http.Request) {
	if s.providers == nil {
		notConfigured(w, "providers")
		return
	}
	var in avSyncInput
	if !decodeJSON(w, r, &in) {
		return
	}
	id, ok := s.avSyncTarget(w, in.StreamID, in.ChannelID)
	if !ok {
		return
	}
	ids, err := s.providers.Store.SetAVSync(r.Context(), id, in.OffsetMs, in.Group)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if s.streams != nil {
		for _, sid := range ids {
			s.streams.SetAVOffset(sid, in.OffsetMs)
		}
	}
	a, err := s.providers.Store.AVSyncOf(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}
