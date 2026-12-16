package sports

import (
	"context"
	"database/sql"
	"errors"
)

// LeagueRef is a followed league as listed with a user's follows.
type LeagueRef struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Abbreviation string `json:"abbreviation"`
	Sport        string `json:"sport"`
	Kind         Kind   `json:"kind"`
	LogoURL      string `json:"logo_url"`
}

// Follows is a user's sports settings: what they follow and whether
// results are hidden.
type Follows struct {
	SpoilerFree bool        `json:"spoiler_free"`
	Teams       []Team      `json:"teams"`
	Leagues     []LeagueRef `json:"leagues"`
	// Reminders are the user's game reminder settings.
	Reminders ReminderSettings `json:"reminders"`
}

// FollowsInput changes a user's sports settings. Nil fields are unchanged;
// the id lists replace what is followed.
type FollowsInput struct {
	SpoilerFree *bool    `json:"spoiler_free"`
	TeamIDs     *[]int64 `json:"team_ids"`
	LeagueIDs   *[]int64 `json:"league_ids"`
	// Reminders changes game reminder settings. Shared destination ids are
	// checked by the caller (the server, against the notification store).
	Reminders *ReminderInput `json:"reminders"`
}

// MaxFollows bounds each list.
const MaxFollows = 500

// SpoilerFree reports a user's spoiler-free setting (on unless turned off).
func (st *Store) SpoilerFree(ctx context.Context, userID int64) (bool, error) {
	var on bool
	err := st.db.QueryRowContext(ctx, `SELECT spoiler_free FROM user_sports_prefs WHERE user_id = ?`, userID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return on, err
}

// GetFollows returns a user's sports settings.
func (st *Store) GetFollows(ctx context.Context, userID int64) (Follows, error) {
	f := Follows{Teams: []Team{}, Leagues: []LeagueRef{}}
	var err error
	if f.SpoilerFree, err = st.SpoilerFree(ctx, userID); err != nil {
		return f, err
	}
	if f.Reminders, err = st.Reminders(ctx, userID); err != nil {
		return f, err
	}
	rows, err := st.db.QueryContext(ctx, `SELECT t.id, t.league_id, l.name, t.name, t.short_name, t.abbreviation,
		t.location, t.logo_url, t.color FROM user_followed_teams u JOIN sports_teams t ON t.id = u.team_id
		JOIN sports_leagues l ON l.id = t.league_id WHERE u.user_id = ? ORDER BY LOWER(t.name), t.id`, userID)
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var t Team
		if err := rows.Scan(&t.ID, &t.LeagueID, &t.LeagueName, &t.Name, &t.ShortName, &t.Abbreviation, &t.Location,
			&t.LogoURL, &t.Color); err != nil {
			_ = rows.Close()
			return f, err
		}
		f.Teams = append(f.Teams, t)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return f, err
	}
	rows, err = st.db.QueryContext(ctx, `SELECT l.id, l.name, l.abbreviation, l.sport, l.kind, l.logo_url
		FROM user_followed_leagues u JOIN sports_leagues l ON l.id = u.league_id WHERE u.user_id = ?
		ORDER BY LOWER(l.name), l.id`, userID)
	if err != nil {
		return f, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var l LeagueRef
		if err := rows.Scan(&l.ID, &l.Name, &l.Abbreviation, &l.Sport, &l.Kind, &l.LogoURL); err != nil {
			return f, err
		}
		f.Leagues = append(f.Leagues, l)
	}
	return f, rows.Err()
}

// UpdateFollows changes a user's sports settings and returns them.
func (st *Store) UpdateFollows(ctx context.Context, userID int64, in FollowsInput) (Follows, error) {
	if in.TeamIDs != nil && len(*in.TeamIDs) > MaxFollows || in.LeagueIDs != nil && len(*in.LeagueIDs) > MaxFollows {
		return Follows{}, invalid("follow at most %d teams and %d leagues", MaxFollows, MaxFollows)
	}
	now := st.now().UTC()
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return Follows{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if in.SpoilerFree != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_sports_prefs (user_id, spoiler_free, updated_at)
			VALUES (?, ?, ?) ON CONFLICT (user_id) DO UPDATE SET spoiler_free = excluded.spoiler_free,
			updated_at = excluded.updated_at`, userID, *in.SpoilerFree, now); err != nil {
			return Follows{}, err
		}
	}
	if in.Reminders != nil {
		r, err := st.reminders(ctx, tx, userID)
		if err != nil {
			return Follows{}, err
		}
		if err := r.apply(*in.Reminders); err != nil {
			return Follows{}, err
		}
		var spoilerFree bool
		err = tx.QueryRowContext(ctx, `SELECT spoiler_free FROM user_sports_prefs WHERE user_id = ?`, userID).Scan(&spoilerFree)
		if errors.Is(err, sql.ErrNoRows) {
			spoilerFree, err = true, nil
		}
		if err != nil {
			return Follows{}, err
		}
		if err := saveReminders(ctx, tx, userID, spoilerFree, r, now); err != nil {
			return Follows{}, err
		}
	}
	replace := func(ids []int64, table, col, parent string) error {
		//nolint:gosec // G202: table names are constants
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id = ?`, userID); err != nil {
			return err
		}
		seen := map[int64]bool{}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+parent+` WHERE id = ?`, id).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return invalid("%s %d does not exist", col, id)
			}
			//nolint:gosec // G202: table and column names are constants
			if _, err := tx.ExecContext(ctx, `INSERT INTO `+table+` (user_id, `+col+`, created_at) VALUES (?, ?, ?)`,
				userID, id, now); err != nil {
				return err
			}
		}
		return nil
	}
	if in.TeamIDs != nil {
		if err := replace(*in.TeamIDs, "user_followed_teams", "team_id", "sports_teams"); err != nil {
			return Follows{}, err
		}
	}
	if in.LeagueIDs != nil {
		if err := replace(*in.LeagueIDs, "user_followed_leagues", "league_id", "sports_leagues"); err != nil {
			return Follows{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Follows{}, err
	}
	return st.GetFollows(ctx, userID)
}

// FollowersOf returns the users who follow a team of the event or its
// league, for notifications about followed games.
func (st *Store) FollowersOf(ctx context.Context, e Event) ([]int64, error) {
	var home, away int64
	if e.Home != nil {
		home = e.Home.ID
	}
	if e.Away != nil {
		away = e.Away.ID
	}
	rows, err := st.db.QueryContext(ctx, `SELECT user_id FROM user_followed_leagues WHERE league_id = ?
		UNION SELECT user_id FROM user_followed_teams WHERE team_id IN (?, ?) ORDER BY 1`, e.LeagueID, home, away)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
