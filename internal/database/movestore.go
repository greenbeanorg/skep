package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// MoveStore reads and writes the agent's guest_moves table (agent/0009,
// ADR 0014 amendment 9, D9): a planned move's intent rows.
type MoveStore struct {
	db *sql.DB
	// count is shared with the HAStore.
	count changeCount
}

// NewMoveStore returns the move store for the agent database.
func NewMoveStore(db *sql.DB) *MoveStore { return &MoveStore{db: db} }

// MoveRow is one row of guest_moves. Base, Definition and NewRows are nil
// until known.
type MoveRow struct {
	GuestID          string
	Kind             string
	State            string
	MoveID           string
	ClusterID        string
	WasRunning       bool
	DiscardSnapshots bool
	Base             *models.ReplicaBase
	Definition       json.RawMessage
	NewRows          json.RawMessage
	Since            time.Time
}

const moveColumns = `guest_id, kind, state, move_id, cluster_id, was_running, discard_snapshots, base, definition, new_rows, since`

func scanMove(row rowScanner) (MoveRow, error) {
	var (
		r             MoveRow
		base, def, nr sql.NullString
		since         string
		running, disc int
	)
	if err := row.Scan(&r.GuestID, &r.Kind, &r.State, &r.MoveID, &r.ClusterID, &running, &disc, &base, &def, &nr, &since); err != nil {
		return MoveRow{}, err
	}
	r.WasRunning, r.DiscardSnapshots = running == 1, disc == 1
	if base.Valid {
		r.Base = &models.ReplicaBase{}
		if err := json.Unmarshal([]byte(base.String), r.Base); err != nil {
			return MoveRow{}, fmt.Errorf("move %s: base: %w", r.GuestID, err)
		}
	}
	if def.Valid {
		r.Definition = json.RawMessage(def.String)
	}
	if nr.Valid {
		r.NewRows = json.RawMessage(nr.String)
	}
	t, err := parseTime(since)
	r.Since = t
	return r, err
}

// ErrMoveConflict is a write that found another move's row, or the row in
// another state than the one it expected.
var ErrMoveConflict = errors.New("database: the guest's move row is not the one expected")

// Get returns a guest's row; found is false without one.
func (s *MoveStore) Get(ctx context.Context, guestID string) (MoveRow, bool, error) {
	r, err := scanMove(s.db.QueryRowContext(ctx, `SELECT `+moveColumns+` FROM guest_moves WHERE guest_id = ?`, guestID))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return MoveRow{}, false, nil
	case err != nil:
		return MoveRow{}, false, fmt.Errorf("database: read move row: %w", err)
	}
	return r, true, nil
}

// List returns every row, by guest ID.
func (s *MoveStore) List(ctx context.Context) ([]MoveRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+moveColumns+` FROM guest_moves ORDER BY guest_id`)
	if err != nil {
		return nil, fmt.Errorf("database: list move rows: %w", err)
	}
	defer rows.Close()
	out := []MoveRow{}
	for rows.Next() {
		r, err := scanMove(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Insert writes a new row. A row of the same move in the same state is
// left as it is (a repeat); any other row is ErrMoveConflict.
func (s *MoveStore) Insert(ctx context.Context, r MoveRow) error {
	base, err := nullJSON(r.Base, r.Base == nil)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO guest_moves (`+moveColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (guest_id) DO NOTHING`,
		r.GuestID, r.Kind, r.State, r.MoveID, r.ClusterID, boolInt(r.WasRunning), boolInt(r.DiscardSnapshots), base,
		nullRaw(r.Definition), nullRaw(r.NewRows), formatTime(r.Since))
	if err != nil {
		return fmt.Errorf("database: insert move row: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	cur, ok, err := s.Get(ctx, r.GuestID)
	if err != nil {
		return err
	}
	if !ok || cur.MoveID != r.MoveID || cur.State != r.State {
		return ErrMoveConflict
	}
	return nil
}

func nullRaw(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// Advance moves a row of moveID from state from to state to, writing the
// base, definition and new rows given (nil keeps the present value). A row
// already in state to with that move is left (a repeat).
func (s *MoveStore) Advance(ctx context.Context, guestID, moveID, from, to string, base *models.ReplicaBase, def, rows json.RawMessage) error {
	b, err := nullJSON(base, base == nil)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE guest_moves SET state = ?, base = COALESCE(?, base), definition = COALESCE(?, definition),
		new_rows = COALESCE(?, new_rows) WHERE guest_id = ? AND move_id = ? AND state = ?`,
		to, b, nullRaw(def), nullRaw(rows), guestID, moveID, from)
	if err != nil {
		return fmt.Errorf("database: advance move row: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	cur, ok, err := s.Get(ctx, guestID)
	if err != nil {
		return err
	}
	if !ok || cur.MoveID != moveID || cur.State != to {
		return ErrMoveConflict
	}
	return nil
}

// Delete removes a row of moveID in state state; none is not an error.
func (s *MoveStore) Delete(ctx context.Context, guestID, moveID, state string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM guest_moves WHERE guest_id = ? AND move_id = ? AND state = ?`,
		guestID, moveID, state); err != nil {
		return fmt.Errorf("database: delete move row: %w", err)
	}
	return nil
}

// Finish runs fn and deletes the row of moveID in state state, in one
// transaction (D16 step 6, D19 step 7). A row that is gone or another is
// ErrMoveConflict, and nothing changes.
func (s *MoveStore) Finish(ctx context.Context, guestID, moveID, state string, fn func(ctx context.Context, tx *sql.Tx) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("database: begin: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	s.count.add(guestID)
	res, err := tx.ExecContext(ctx, `DELETE FROM guest_moves WHERE guest_id = ? AND move_id = ? AND state = ?`, guestID, moveID, state)
	if err != nil {
		return fmt.Errorf("database: delete move row: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrMoveConflict
	}
	if err = fn(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("database: commit: %w", err)
	}
	return nil
}
