package server

import (
	"database/sql"
	"net/http"
	"time"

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
	// Streams the provider lists now (not soft-removed).
	Streams          int        `json:"streams"`
	LastRefreshAt    *time.Time `json:"last_refresh_at"`
	LastSuccessAt    *time.Time `json:"last_success_at"`
	AccountExpiresAt *time.Time `json:"account_expires_at"`
}

// GuideUsage is a guide source's freshness.
type GuideUsage struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	Enabled        bool       `json:"enabled"`
	ChannelCount   int        `json:"channel_count"`
	ProgrammeCount int        `json:"programme_count"`
	GuideEnd       *time.Time `json:"guide_end"`
	LastSuccessAt  *time.Time `json:"last_success_at"`
	LastError      string     `json:"last_error"`
}

// DashboardCounts summarises the catalog.
type DashboardCounts struct {
	Channels        int `json:"channels"`
	EnabledChannels int `json:"enabled_channels"`
	Providers       int `json:"providers"`
	GuideSources    int `json:"guide_sources"`
	Users           int `json:"users"`
	Viewers         int `json:"viewers"`
	// OpenIssues: automatic-channel issues on the Fix page (not dismissed).
	OpenIssues int `json:"open_issues"`
	// EventChannels: automatic event channels in their window now (listed in outputs).
	EventChannels int `json:"event_channels"`
}

// Dashboard is the admin overview.
type Dashboard struct {
	Streams   []stream.ActiveStream `json:"streams"`
	Providers []ProviderUsage       `json:"providers"`
	Guides    []GuideUsage          `json:"guides"`
	Counts    DashboardCounts       `json:"counts"`
	Events    []events.Event        `json:"events"`
}

func (s *server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	d := Dashboard{Streams: []stream.ActiveStream{}, Providers: []ProviderUsage{}, Guides: []GuideUsage{}}
	used := map[int64]int{}
	if s.streams != nil {
		d.Streams, used = s.streams.Snapshot()
	}
	for _, a := range d.Streams {
		d.Counts.Viewers += len(a.Viewers)
	}
	ctx := r.Context()
	if err := s.dashboardProviders(r, &d, used); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if err := s.dashboardGuides(r, &d); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	d.Counts.Providers = len(d.Providers)
	d.Counts.GuideSources = len(d.Guides)
	now := time.Now().UTC()
	err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM channels), (SELECT COUNT(*) FROM channels WHERE enabled = ?),
		(SELECT COUNT(*) FROM users),
		(SELECT COUNT(*) FROM auto_issues WHERE dismissed = ?),
		(SELECT COUNT(*) FROM channel_auto WHERE kind = 'event' AND active_from <= ? AND active_until > ?)`,
		true, false, now, now).
		Scan(&d.Counts.Channels, &d.Counts.EnabledChannels, &d.Counts.Users, &d.Counts.OpenIssues, &d.Counts.EventChannels)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	d.Events = s.events.Recent(queryIntDefault(r, "events", 50))
	writeJSON(w, http.StatusOK, d)
}

func (s *server) dashboardProviders(r *http.Request, d *Dashboard, used map[int64]int) error {
	rows, err := s.db.QueryContext(r.Context(), `SELECT p.id, p.name, p.enabled, p.max_connections, p.last_error,
		p.last_refresh_at, p.last_success_at, p.account_expires_at,
		(SELECT COUNT(*) FROM streams st WHERE st.provider_id = p.id AND st.removed_at IS NULL)
		FROM providers p ORDER BY LOWER(p.name), p.id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p ProviderUsage
		var refresh, success, expires sql.NullTime
		if err := rows.Scan(&p.ID, &p.Name, &p.Enabled, &p.MaxConnections, &p.LastError,
			&refresh, &success, &expires, &p.Streams); err != nil {
			return err
		}
		p.InUse = used[p.ID]
		p.LastRefreshAt, p.LastSuccessAt, p.AccountExpiresAt = utcPtr(refresh), utcPtr(success), utcPtr(expires)
		d.Providers = append(d.Providers, p)
	}
	return rows.Err()
}

func (s *server) dashboardGuides(r *http.Request, d *Dashboard) error {
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, name, enabled, channel_count, programme_count,
		guide_end, last_success_at, last_error FROM epg_sources ORDER BY priority, LOWER(name), id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var g GuideUsage
		var end, success sql.NullTime
		if err := rows.Scan(&g.ID, &g.Name, &g.Enabled, &g.ChannelCount, &g.ProgrammeCount,
			&end, &success, &g.LastError); err != nil {
			return err
		}
		g.GuideEnd, g.LastSuccessAt = utcPtr(end), utcPtr(success)
		d.Guides = append(d.Guides, g)
	}
	return rows.Err()
}

func utcPtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.UTC()
	return &u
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
