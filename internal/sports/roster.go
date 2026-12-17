package sports

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Rosters (wrong-game detection): player names make caption checks much
// surer than team names alone, since commentators say "Okafor" far more
// often than "the Riverton Hawks". Only ESPN team leagues have them. They
// are fetched on demand, for teams of games being checked, at most weekly.
const (
	rosterMaxAge = 7 * 24 * time.Hour
	// rosterRetry: after a failed fetch, try again a day later.
	rosterRetry = 24 * time.Hour
	// rostersPerCall bounds the requests one RefreshRosters makes.
	rostersPerCall = 8
)

// espnAthlete is a roster entry; espnRoster's athletes are either entries
// or position groups holding entries in items (NFL, NHL, MLB).
type espnAthlete struct {
	FullName    string            `json:"fullName"`
	DisplayName string            `json:"displayName"`
	Items       []json.RawMessage `json:"items"`
}

type espnRoster struct {
	Athletes []json.RawMessage `json:"athletes"`
}

// Roster lists the players of an ESPN team (by its ESPN id).
func (e *ESPN) Roster(ctx context.Context, l League, teamExtID string) ([]string, error) {
	u := strings.TrimRight(e.BaseURL, "/") + "/" + l.SourceKey + "/teams/" + teamExtID + "/roster"
	var r espnRoster
	if err := getJSON(ctx, e.HTTP, u, &r); err != nil {
		return nil, fmt.Errorf("ESPN %s roster: %w", l.SourceKey, err)
	}
	return rosterNames(r.Athletes), nil
}

func rosterNames(list []json.RawMessage) []string {
	var out []string
	for _, raw := range list {
		var a espnAthlete
		if json.Unmarshal(raw, &a) != nil {
			continue
		}
		if len(a.Items) > 0 {
			out = append(out, rosterNames(a.Items)...)
			continue
		}
		name := strings.TrimSpace(a.FullName)
		if name == "" {
			name = strings.TrimSpace(a.DisplayName)
		}
		if name != "" && len(name) <= 80 {
			out = append(out, name)
		}
	}
	return out
}

// Players returns the stored players of teams, by team id.
func (st *Store) Players(ctx context.Context, teamIDs []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(teamIDs) == 0 {
		return out, nil
	}
	q, args := inIDs(teamIDs)
	//nolint:gosec // G202: only "?" placeholders are joined into the query
	rows, err := st.db.QueryContext(ctx, `SELECT team_id, name FROM sports_players WHERE team_id IN (`+q+`) ORDER BY team_id, name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id   int64
			name string
		)
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = append(out[id], name)
	}
	return out, rows.Err()
}

func inIDs(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","), args
}

// RefreshRosters fetches the rosters of teams (by id) that come from ESPN
// team leagues and are older than a week, a few per call. Failures are
// logged and retried a day later; they never fail the caller.
func (s *Service) RefreshRosters(ctx context.Context, teamIDs []int64) {
	if len(teamIDs) == 0 {
		return
	}
	espn, ok := s.Providers[SourceESPN].(*ESPN)
	if !ok {
		return
	}
	now := s.now().UTC()
	q, args := inIDs(teamIDs)
	args = append(args, now.Add(-rosterMaxAge))
	//nolint:gosec // G202: only "?" placeholders and a constant are joined into the query
	rows, err := s.Store.db.QueryContext(ctx, `SELECT t.id, t.ext_id, l.source_key FROM sports_teams t
		JOIN sports_leagues l ON l.id = t.league_id
		WHERE t.id IN (`+q+`) AND l.source = 'espn' AND l.kind = 'team' AND (t.roster_at IS NULL OR t.roster_at < ?)
		ORDER BY t.id LIMIT `+fmt.Sprint(rostersPerCall), args...)
	if err != nil {
		s.log.Warn("rosters: list teams", "err", err)
		return
	}
	type due struct {
		id       int64
		ext, key string
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.ext, &d.key); err == nil {
			list = append(list, d)
		}
	}
	_ = rows.Close()
	for _, d := range list {
		if ctx.Err() != nil {
			return
		}
		// Network first, outside any transaction.
		names, err := espn.Roster(ctx, League{SourceKey: d.key}, d.ext)
		if err != nil || len(names) == 0 {
			s.log.Info("rosters: fetch failed; retrying later", "team_id", d.id, "err", err)
			_, _ = s.Store.db.ExecContext(ctx, `UPDATE sports_teams SET roster_at = ? WHERE id = ?`, now.Add(-rosterMaxAge+rosterRetry), d.id)
			continue
		}
		if err := s.Store.savePlayers(ctx, d.id, names, now); err != nil {
			s.log.Warn("rosters: save", "team_id", d.id, "err", err)
		}
	}
}

func (st *Store) savePlayers(ctx context.Context, teamID int64, names []string, now time.Time) error {
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sports_players WHERE team_id = ?`, teamID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO sports_players (team_id, name) VALUES (?, ?)`, teamID, n); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sports_teams SET roster_at = ? WHERE id = ?`, now, teamID); err != nil {
		return err
	}
	return tx.Commit()
}

// Players is Store.Players (for the wrong-game checker).
func (s *Service) Players(ctx context.Context, teamIDs []int64) (map[int64][]string, error) {
	return s.Store.Players(ctx, teamIDs)
}
