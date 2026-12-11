package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/greenbeanorg/skep/pkg/models"
)

// SetAsideStore reads and writes the agent's set_aside table (agent/0008,
// ADR 0014 amendment 6). It never removes a kept row on its own: Delete is
// called by a discard and by the settling of an unfinished restore only.
type SetAsideStore struct {
	db *sql.DB
}

// NewSetAsideStore returns the set-aside store for the agent database.
func NewSetAsideStore(db *sql.DB) *SetAsideStore { return &SetAsideStore{db: db} }

const setAsideColumns = `id, guest_id, kind, guest_name, pool, dataset, definition, new_rows, reason,
	COALESCE(backup_id, ''), task_id, state, set_aside_at`

func scanSetAside(row rowScanner) (models.SetAsideRecord, error) {
	var r models.SetAsideRecord
	var def, rows, at string
	if err := row.Scan(&r.ID, &r.GuestID, &r.Kind, &r.GuestName, &r.Pool, &r.Dataset, &def, &rows, &r.Reason, &r.BackupID,
		&r.TaskID, &r.State, &at); err != nil {
		return r, err
	}
	r.Definition, r.NewRows = []byte(def), []byte(rows)
	t, err := parseTime(at)
	r.SetAsideAt = t
	return r, err
}

// InsertPending records a restore over's intent (D6 step 3), in state
// pending.
func (s *SetAsideStore) InsertPending(ctx context.Context, r models.SetAsideRecord) error {
	rows := string(r.NewRows)
	if rows == "" {
		rows = "{}"
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO set_aside (`+
		`id, guest_id, kind, guest_name, pool, dataset, definition, new_rows, reason, backup_id, task_id, state, set_aside_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?)`,
		r.ID, r.GuestID, r.Kind, r.GuestName, r.Pool, r.Dataset, string(r.Definition), rows, r.Reason, nullString(r.BackupID),
		r.TaskID, formatTime(r.SetAsideAt)); err != nil {
		return fmt.Errorf("database: insert set-aside row: %w", err)
	}
	return nil
}

// List returns every row, oldest first.
func (s *SetAsideStore) List(ctx context.Context) ([]models.SetAsideRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+setAsideColumns+` FROM set_aside ORDER BY set_aside_at, id`)
	if err != nil {
		return nil, fmt.Errorf("database: list set-aside rows: %w", err)
	}
	out := []models.SetAsideRecord{}
	for rows.Next() {
		r, err := scanSetAside(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	return out, closeRows(rows)
}

// Get returns one row, or models.ErrNotFound.
func (s *SetAsideStore) Get(ctx context.Context, id string) (models.SetAsideRecord, error) {
	r, err := scanSetAside(s.db.QueryRowContext(ctx, `SELECT `+setAsideColumns+` FROM set_aside WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("set-aside copy %q: %w", id, models.ErrNotFound)
	}
	return r, err
}

// Delete removes one row; one that is gone is not an error.
func (s *SetAsideStore) Delete(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM set_aside WHERE id = ?`, id); err != nil {
		return fmt.Errorf("database: delete set-aside row: %w", err)
	}
	return nil
}

// Keep runs replace (the guest's rows replaced, D6 step 6) and marks the
// row kept, its new rows emptied, in one transaction. A row that is not
// pending is refused, and nothing changes.
func (s *SetAsideStore) Keep(ctx context.Context, id string, replace func(ctx context.Context, tx *sql.Tx) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("database: begin: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = replace(ctx, tx); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE set_aside SET state = 'kept', new_rows = '{}' WHERE id = ? AND state = 'pending'`, id)
	if err != nil {
		return fmt.Errorf("database: keep set-aside row: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("set-aside copy %q is not pending: %w", id, models.ErrNotFound)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("database: commit: %w", err)
	}
	return nil
}
