package channels

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Group is a channel group.
type Group struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	SortOrder    int    `json:"sort_order"`
	ChannelCount int    `json:"channel_count"`
}

// GroupInput creates or updates a group.
type GroupInput struct {
	Name      *string `json:"name"`
	SortOrder *int    `json:"sort_order"`
}

// ListGroups returns all groups in display order.
func (st *Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT g.id, g.name, g.sort_order,
		(SELECT COUNT(*) FROM channels c WHERE c.group_id = g.id)
		FROM channel_groups g ORDER BY g.sort_order, LOWER(g.name), g.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.SortOrder, &g.ChannelCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (st *Store) getGroup(ctx context.Context, id int64) (Group, error) {
	var g Group
	err := st.db.QueryRowContext(ctx, `SELECT g.id, g.name, g.sort_order, (SELECT COUNT(*) FROM channels c WHERE c.group_id = g.id)
		FROM channel_groups g WHERE g.id = ?`, id).Scan(&g.ID, &g.Name, &g.SortOrder, &g.ChannelCount)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	return g, err
}

// CreateGroup adds a group.
func (st *Store) CreateGroup(ctx context.Context, in GroupInput) (Group, error) {
	g := Group{}
	if err := applyGroupInput(&g, in); err != nil {
		return g, err
	}
	id, err := insertGroup(ctx, st.db, st.now(), g.Name, g.SortOrder)
	if err != nil {
		return g, err
	}
	return st.getGroup(ctx, id)
}

func insertGroup(ctx context.Context, q queryer, now time.Time, name string, sortOrder int) (int64, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM channel_groups WHERE LOWER(name) = LOWER(?)`, name).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, &ConflictError{Msg: "a group named " + quote(name) + " already exists"}
	}
	res, err := q.ExecContext(ctx, `INSERT INTO channel_groups (name, sort_order, created_at) VALUES (?, ?, ?)`, name, sortOrder, now.UTC())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateGroup renames or reorders a group.
func (st *Store) UpdateGroup(ctx context.Context, id int64, in GroupInput) (Group, error) {
	g, err := st.getGroup(ctx, id)
	if err != nil {
		return g, err
	}
	if err := applyGroupInput(&g, in); err != nil {
		return g, err
	}
	var n int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM channel_groups WHERE LOWER(name) = LOWER(?) AND id <> ?`, g.Name, id).Scan(&n); err != nil {
		return g, err
	}
	if n > 0 {
		return g, &ConflictError{Msg: "a group named " + quote(g.Name) + " already exists"}
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE channel_groups SET name = ?, sort_order = ? WHERE id = ?`, g.Name, g.SortOrder, id); err != nil {
		return g, err
	}
	return st.getGroup(ctx, id)
}

// DeleteGroup removes a group; its channels become ungrouped.
func (st *Store) DeleteGroup(ctx context.Context, id int64) error {
	res, err := st.db.ExecContext(ctx, `DELETE FROM channel_groups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func applyGroupInput(g *Group, in GroupInput) error {
	if in.Name != nil {
		g.Name = strings.TrimSpace(*in.Name)
	}
	if g.Name == "" || len(g.Name) > 100 {
		return invalid("group name is required (at most 100 characters)")
	}
	if in.SortOrder != nil {
		g.SortOrder = *in.SortOrder
	}
	return nil
}

func quote(s string) string { return `"` + s + `"` }
