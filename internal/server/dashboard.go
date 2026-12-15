package server

import (
	"net/http"

	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/stream"
)

// ProviderUsage is a provider's open upstream connections.
type ProviderUsage struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
	MaxConnections int    `json:"max_connections"`
	InUse          int    `json:"in_use"`
	LastError      string `json:"last_error"`
}

// DashboardCounts summarises the catalog.
type DashboardCounts struct {
	Channels        int `json:"channels"`
	EnabledChannels int `json:"enabled_channels"`
	Providers       int `json:"providers"`
	GuideSources    int `json:"guide_sources"`
	Users           int `json:"users"`
	Viewers         int `json:"viewers"`
}

// Dashboard is the admin overview.
type Dashboard struct {
	Streams   []stream.ActiveStream `json:"streams"`
	Providers []ProviderUsage       `json:"providers"`
	Counts    DashboardCounts       `json:"counts"`
	Events    []events.Event        `json:"events"`
}

func (s *server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	d := Dashboard{Streams: []stream.ActiveStream{}, Providers: []ProviderUsage{}}
	used := map[int64]int{}
	if s.streams != nil {
		d.Streams, used = s.streams.Snapshot()
	}
	for _, a := range d.Streams {
		d.Counts.Viewers += len(a.Viewers)
	}
	ctx := r.Context()
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, enabled, max_connections, last_error FROM providers ORDER BY LOWER(name), id`)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p ProviderUsage
		if err := rows.Scan(&p.ID, &p.Name, &p.Enabled, &p.MaxConnections, &p.LastError); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		p.InUse = used[p.ID]
		d.Providers = append(d.Providers, p)
	}
	if err := rows.Err(); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	d.Counts.Providers = len(d.Providers)
	err = s.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM channels), (SELECT COUNT(*) FROM channels WHERE enabled = ?),
		(SELECT COUNT(*) FROM epg_sources), (SELECT COUNT(*) FROM users)`, true).
		Scan(&d.Counts.Channels, &d.Counts.EnabledChannels, &d.Counts.GuideSources, &d.Counts.Users)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	d.Events = s.events.Recent(queryIntDefault(r, "events", 50))
	writeJSON(w, http.StatusOK, d)
}

func queryIntDefault(r *http.Request, key string, def int) int {
	if n := queryInt(r, key); n > 0 {
		return min(n, 200)
	}
	return def
}

func (s *server) handleKickViewer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.streams == nil || !s.streams.Kick(id) {
		writeError(w, http.StatusNotFound, "not_found", "no such viewer")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
