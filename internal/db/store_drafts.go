package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
)

func (d *DB) ListEntryDrafts(ctx context.Context, userID, status string) ([]EntryDraft, error) {
	var (
		rows *sql.Rows
		err  error
	)
	st := strings.TrimSpace(status)
	if st != "" {
		rows, err = d.Query(ctx, `SELECT id, user_id, source, status, title, action, payload_json, note, created_at, updated_at
			FROM entry_drafts WHERE user_id = ? AND status = ? ORDER BY created_at DESC`, userID, st)
	} else {
		rows, err = d.Query(ctx, `SELECT id, user_id, source, status, title, action, payload_json, note, created_at, updated_at
			FROM entry_drafts WHERE user_id = ? ORDER BY created_at DESC`, userID)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]EntryDraft, 0)
	for rows.Next() {
		var dr EntryDraft
		if err := rows.Scan(&dr.ID, &dr.UserID, &dr.Source, &dr.Status, &dr.Title, &dr.Action, &dr.PayloadJSON, &dr.Note, &dr.CreatedAt, &dr.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, dr)
	}
	return out, rows.Err()
}

func (d *DB) GetEntryDraft(ctx context.Context, userID, id string) (*EntryDraft, error) {
	var dr EntryDraft
	err := d.QueryRow(ctx, `SELECT id, user_id, source, status, title, action, payload_json, note, created_at, updated_at
		FROM entry_drafts WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&dr.ID, &dr.UserID, &dr.Source, &dr.Status, &dr.Title, &dr.Action, &dr.PayloadJSON, &dr.Note, &dr.CreatedAt, &dr.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &dr, nil
}

func (d *DB) CreateEntryDraft(ctx context.Context, dr *EntryDraft) error {
	if dr.ID == "" {
		dr.ID = uuid.NewString()
	}
	if strings.TrimSpace(dr.Source) == "" {
		dr.Source = "manual"
	}
	if strings.TrimSpace(dr.Status) == "" {
		dr.Status = "pending"
	}
	if strings.TrimSpace(dr.Action) == "" {
		dr.Action = "create_subscription"
	}
	if strings.TrimSpace(dr.PayloadJSON) == "" {
		dr.PayloadJSON = "{}"
	}
	now := NowRFC3339()
	if dr.CreatedAt == "" {
		dr.CreatedAt = now
	}
	dr.UpdatedAt = now
	_, err := d.Exec(ctx, `INSERT INTO entry_drafts (id, user_id, source, status, title, action, payload_json, note, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		dr.ID, dr.UserID, dr.Source, dr.Status, dr.Title, dr.Action, dr.PayloadJSON, dr.Note, dr.CreatedAt, dr.UpdatedAt)
	return err
}

func (d *DB) UpdateEntryDraft(ctx context.Context, dr *EntryDraft) error {
	dr.UpdatedAt = NowRFC3339()
	if strings.TrimSpace(dr.Status) == "" {
		dr.Status = "pending"
	}
	if strings.TrimSpace(dr.Action) == "" {
		dr.Action = "create_subscription"
	}
	if strings.TrimSpace(dr.PayloadJSON) == "" {
		dr.PayloadJSON = "{}"
	}
	_, err := d.Exec(ctx, `UPDATE entry_drafts SET source = ?, status = ?, title = ?, action = ?, payload_json = ?, note = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		dr.Source, dr.Status, dr.Title, dr.Action, dr.PayloadJSON, dr.Note, dr.UpdatedAt, dr.ID, dr.UserID)
	return err
}

func (d *DB) DeleteEntryDraft(ctx context.Context, userID, id string) (bool, error) {
	res, err := d.Exec(ctx, `DELETE FROM entry_drafts WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (d *DB) CountPendingEntryDrafts(ctx context.Context, userID string) (int, error) {
	var cnt int
	err := d.QueryRow(ctx, `SELECT COUNT(*) FROM entry_drafts WHERE user_id = ? AND status = 'pending'`, userID).Scan(&cnt)
	return cnt, err
}
