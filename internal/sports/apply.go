package sports

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// existingEvent is the stored state of an event, for change detection.
type existingEvent struct {
	id                                  int64
	name, shortName, status, detail     string
	start                               time.Time
	end                                 sql.NullTime
	tbd                                 bool
	home, away                          sql.NullInt64
	meeting, meetingExt, session        string
	venue, city, country, season, round string
	homeScore, awayScore                string
	removed                             bool
}

// apply writes a fetched schedule: teams are upserted, events inside the
// window are added, updated or revived, and events of the league inside the
// window that the schedule no longer lists are soft-removed. An empty
// schedule that would remove events is refused unless force is set, so a
// source hiccup never wipes the last good schedule.
func (st *Store) apply(ctx context.Context, l League, sch Schedule, force bool, rec *Refresh) error {
	now := st.now().UTC()
	var events []EventData
	seen := map[string]bool{}
	for _, e := range sch.Events {
		if e.ExtID == "" || seen[e.ExtID] || e.Start.Before(sch.From) || !e.Start.Before(sch.To) {
			continue
		}
		seen[e.ExtID] = true
		events = append(events, e)
	}
	if len(events) > maxEvents {
		return fmt.Errorf("the schedule has %d events in the window; the limit is %d", len(events), maxEvents)
	}

	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	existing := map[string]existingEvent{}
	rows, err := tx.QueryContext(ctx, `SELECT ext_id, id, name, short_name, status, status_detail, start_at, end_at,
		time_tbd, home_team_id, away_team_id, meeting, meeting_ext_id, session, venue, city, country, season, round,
		home_score, away_score, removed_at FROM sports_events WHERE league_id = ?`, l.ID)
	if err != nil {
		return err
	}
	activeInWindow := 0
	for rows.Next() {
		var (
			ext     string
			e       existingEvent
			removed sql.NullTime
		)
		if err := rows.Scan(&ext, &e.id, &e.name, &e.shortName, &e.status, &e.detail, &e.start, &e.end, &e.tbd, &e.home,
			&e.away, &e.meeting, &e.meetingExt, &e.session, &e.venue, &e.city, &e.country, &e.season, &e.round,
			&e.homeScore, &e.awayScore, &removed); err != nil {
			_ = rows.Close()
			return err
		}
		e.removed = removed.Valid
		existing[ext] = e
		if !e.removed && !e.start.Before(sch.From) && e.start.Before(sch.To) {
			activeInWindow++
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(events) == 0 && activeInWindow > 0 && !force {
		rec.Status = StatusKept
		rec.Events = activeInWindow
		rec.Message = fmt.Sprintf("the source listed no events in the window; kept the %d already known "+
			"(refresh with force to accept)", activeInWindow)
		return nil
	}

	// Teams.
	teamIDs := map[string]int64{}
	upsertTeam := func(t TeamData) error {
		if t.ExtID == "" || t.Name == "" {
			return nil
		}
		if _, ok := teamIDs[t.ExtID]; ok {
			return nil
		}
		// Empty details from a thin source (an event's embedded team) never
		// blank richer ones from the team list.
		_, err := tx.ExecContext(ctx, `INSERT INTO sports_teams (league_id, ext_id, name, short_name, abbreviation,
			location, logo_url, color, first_seen_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (league_id, ext_id) DO UPDATE SET name = excluded.name,
			short_name = COALESCE(NULLIF(excluded.short_name, ''), sports_teams.short_name),
			abbreviation = COALESCE(NULLIF(excluded.abbreviation, ''), sports_teams.abbreviation),
			location = COALESCE(NULLIF(excluded.location, ''), sports_teams.location),
			logo_url = COALESCE(NULLIF(excluded.logo_url, ''), sports_teams.logo_url),
			color = COALESCE(NULLIF(excluded.color, ''), sports_teams.color),
			updated_at = excluded.updated_at`,
			l.ID, t.ExtID, t.Name, t.ShortName, t.Abbreviation, t.Location, t.LogoURL, t.Color, now, now)
		if err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM sports_teams WHERE league_id = ? AND ext_id = ?`, l.ID,
			t.ExtID).Scan(&id); err != nil {
			return err
		}
		teamIDs[t.ExtID] = id
		return nil
	}
	for _, t := range sch.Teams {
		if err := upsertTeam(t); err != nil {
			return err
		}
	}
	teamRef := func(t *TeamData) (sql.NullInt64, error) {
		if t == nil || t.ExtID == "" || t.Name == "" {
			return sql.NullInt64{}, nil
		}
		if err := upsertTeam(*t); err != nil {
			return sql.NullInt64{}, err
		}
		return sql.NullInt64{Int64: teamIDs[t.ExtID], Valid: true}, nil
	}

	// Events.
	for _, e := range events {
		home, err := teamRef(e.Home)
		if err != nil {
			return err
		}
		away, err := teamRef(e.Away)
		if err != nil {
			return err
		}
		if e.Status == "" {
			e.Status = StatusScheduled
		}
		var end sql.NullTime
		if e.End != nil {
			end = sql.NullTime{Time: e.End.UTC(), Valid: true}
		}
		next := existingEvent{name: e.Name, shortName: e.ShortName, status: e.Status, detail: e.StatusDetail,
			start: e.Start.UTC(), end: end, tbd: e.TimeTBD, home: home, away: away, meeting: e.Meeting,
			meetingExt: e.MeetingExtID, session: string(e.Session), venue: e.Venue, city: e.City, country: e.Country,
			season: e.Season, round: e.Round, homeScore: e.HomeScore, awayScore: e.AwayScore}
		old, ok := existing[e.ExtID]
		var id int64
		switch {
		case !ok:
			res, err := tx.ExecContext(ctx, `INSERT INTO sports_events (league_id, ext_id, name, short_name, start_at,
				end_at, time_tbd, status, status_detail, home_team_id, away_team_id, meeting, meeting_ext_id, session,
				venue, city, country, season, round, home_score, away_score, first_seen_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				l.ID, e.ExtID, next.name, next.shortName, next.start, next.end, next.tbd, next.status, next.detail,
				next.home, next.away, next.meeting, next.meetingExt, next.session, next.venue, next.city, next.country,
				next.season, next.round, next.homeScore, next.awayScore, now, now)
			if err != nil {
				return err
			}
			if id, err = res.LastInsertId(); err != nil {
				return err
			}
			rec.Added++
		case old.removed || !sameEvent(old, next):
			id = old.id
			if _, err := tx.ExecContext(ctx, `UPDATE sports_events SET name = ?, short_name = ?, start_at = ?,
				end_at = ?, time_tbd = ?, status = ?, status_detail = ?, home_team_id = ?, away_team_id = ?, meeting = ?,
				meeting_ext_id = ?, session = ?, venue = ?, city = ?, country = ?, season = ?, round = ?,
				home_score = ?, away_score = ?, updated_at = ?, removed_at = NULL WHERE id = ?`,
				next.name, next.shortName, next.start, next.end, next.tbd, next.status, next.detail, next.home, next.away,
				next.meeting, next.meetingExt, next.session, next.venue, next.city, next.country, next.season,
				next.round, next.homeScore, next.awayScore, now, id); err != nil {
				return err
			}
			if old.removed {
				rec.Added++
			} else {
				rec.Changed++
			}
		default:
			id = old.id
		}
		if l.Source == SourceProvider {
			if _, err := tx.ExecContext(ctx, `DELETE FROM sports_event_streams WHERE event_id = ?`, id); err != nil {
				return err
			}
			for _, s := range e.Streams {
				if _, err := tx.ExecContext(ctx, `INSERT INTO sports_event_streams (event_id, stream_id, feed)
					VALUES (?, ?, ?) ON CONFLICT (event_id, stream_id) DO NOTHING`, id, s.StreamID, s.Feed); err != nil {
					return err
				}
			}
		}
	}

	// Events in the window that the source no longer lists.
	for ext, old := range existing {
		if old.removed || seen[ext] || old.start.Before(sch.From) || !old.start.Before(sch.To) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sports_events SET removed_at = ?, updated_at = ? WHERE id = ?`,
			now, now, old.id); err != nil {
			return err
		}
		if l.Source == SourceProvider {
			if _, err := tx.ExecContext(ctx, `DELETE FROM sports_event_streams WHERE event_id = ?`, old.id); err != nil {
				return err
			}
		}
		rec.Removed++
	}

	// Retention, then the league's counts and details.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sports_events WHERE league_id = ? AND start_at < ?`,
		l.ID, now.Add(-retention)); err != nil {
		return err
	}
	var teams, active int
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM sports_teams WHERE league_id = ?),
		(SELECT COUNT(*) FROM sports_events WHERE league_id = ? AND removed_at IS NULL)`, l.ID, l.ID).
		Scan(&teams, &active); err != nil {
		return err
	}
	name := l.Name
	if l.Source == SourceTheSportsDB && strings.HasPrefix(name, "TheSportsDB league ") && sch.LeagueName != "" {
		name = sch.LeagueName
	}
	sport := l.Sport
	if sport == "" {
		sport = sch.Sport
	}
	logo := l.LogoURL
	if sch.LogoURL != "" {
		logo = sch.LogoURL
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sports_leagues SET name = ?, sport = ?, logo_url = ?, team_count = ?,
		event_count = ? WHERE id = ?`, name, sport, logo, teams, active, l.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	rec.Status, rec.Teams, rec.Events = StatusOK, teams, len(events)
	if sch.Skipped > 0 {
		rec.Message = fmt.Sprintf("%d entries skipped (placeholders or no start time)", sch.Skipped)
	}
	return nil
}

func sameEvent(a, b existingEvent) bool {
	return a.name == b.name && a.shortName == b.shortName && a.status == b.status && a.detail == b.detail &&
		a.start.Equal(b.start) && a.end.Valid == b.end.Valid && (!a.end.Valid || a.end.Time.Equal(b.end.Time)) &&
		a.tbd == b.tbd && a.home == b.home && a.away == b.away && a.meeting == b.meeting &&
		a.meetingExt == b.meetingExt && a.session == b.session && a.venue == b.venue && a.city == b.city &&
		a.country == b.country && a.season == b.season && a.round == b.round &&
		a.homeScore == b.homeScore && a.awayScore == b.awayScore
}
