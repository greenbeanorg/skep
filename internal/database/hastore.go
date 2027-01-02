package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// HAStore reads and writes the agent's guest_ha and guest_elsewhere tables
// (agent/0010, ADR 0014 amendment 13).
type HAStore struct {
	db    *sql.DB
	count *changeCount
}

// NewHAStore returns the store for the agent database. moves must be the
// store the moves are finished with: the two share the count that tells a
// reader of the cluster's state that a guest changed since it listed it.
func NewHAStore(db *sql.DB, moves *MoveStore) *HAStore { return &HAStore{db: db, count: &moves.count} }

// ListedGuest is a guest as Guests listed it.
type ListedGuest struct {
	ID   string
	Kind string
	// Moving is true while the guest has a move row.
	Moving bool
	// Flag and Elsewhere are its rows, nil without one.
	Flag      *models.HAFlag
	Elsewhere *models.GuestElsewhere
	// count is the guest's changes when it was listed.
	count uint64
}

// Guests lists this node's guests with their move row, flag and finding.
func (s *HAStore) Guests(ctx context.Context) ([]ListedGuest, error) {
	// The counts come first: a change between the two makes the listing
	// look older than it is, never newer.
	counts := s.count.all()
	rows, err := s.db.QueryContext(ctx, `
		SELECT g.id, g.kind, m.guest_id IS NOT NULL,
		       h.cluster_id, h.state, h.op_id, h.since, e.owner, e.cluster_id, e.since
		FROM (SELECT id, 'vm' AS kind FROM virtual_machines UNION ALL SELECT id, 'container' FROM containers) g
		LEFT JOIN guest_moves m ON m.guest_id = g.id
		LEFT JOIN guest_ha h ON h.guest_id = g.id
		LEFT JOIN guest_elsewhere e ON e.guest_id = g.id
		ORDER BY g.id`)
	if err != nil {
		return nil, fmt.Errorf("database: list guests for the cluster's state: %w", err)
	}
	defer rows.Close()
	out := []ListedGuest{}
	for rows.Next() {
		var (
			g                             ListedGuest
			moving                        int
			hCluster, hState, hOp, hSince sql.NullString
			eOwner, eCluster, eSince      sql.NullString
		)
		if err := rows.Scan(&g.ID, &g.Kind, &moving, &hCluster, &hState, &hOp, &hSince, &eOwner, &eCluster, &eSince); err != nil {
			return nil, err
		}
		g.Moving, g.count = moving == 1, counts[g.ID]
		if hState.Valid {
			t, err := parseTime(hSince.String)
			if err != nil {
				return nil, err
			}
			g.Flag = &models.HAFlag{GuestID: g.ID, Kind: g.Kind, ClusterID: hCluster.String, State: hState.String, OpID: hOp.String, Since: t}
		}
		if eOwner.Valid {
			t, err := parseTime(eSince.String)
			if err != nil {
				return nil, err
			}
			g.Elsewhere = &models.GuestElsewhere{GuestID: g.ID, Kind: g.Kind, Owner: eOwner.String, ClusterID: eCluster.String, Since: t}
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

const flagColumns = `guest_id, kind, cluster_id, state, op_id, since`

// Flag returns a guest's guest_ha row; found is false without one.
func (s *HAStore) Flag(ctx context.Context, guestID string) (models.HAFlag, bool, error) {
	var (
		f     models.HAFlag
		since string
	)
	err := s.db.QueryRowContext(ctx, `SELECT `+flagColumns+` FROM guest_ha WHERE guest_id = ?`, guestID).
		Scan(&f.GuestID, &f.Kind, &f.ClusterID, &f.State, &f.OpID, &since)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return models.HAFlag{}, false, nil
	case err != nil:
		return models.HAFlag{}, false, fmt.Errorf("database: read HA flag: %w", err)
	}
	f.Since, err = parseTime(since)
	return f, err == nil, err
}

// Elsewhere returns a guest's guest_elsewhere row; found is false without
// one.
func (s *HAStore) Elsewhere(ctx context.Context, guestID string) (models.GuestElsewhere, bool, error) {
	var (
		e     models.GuestElsewhere
		since string
	)
	err := s.db.QueryRowContext(ctx, `SELECT guest_id, kind, owner, cluster_id, since FROM guest_elsewhere WHERE guest_id = ?`, guestID).
		Scan(&e.GuestID, &e.Kind, &e.Owner, &e.ClusterID, &since)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return models.GuestElsewhere{}, false, nil
	case err != nil:
		return models.GuestElsewhere{}, false, fmt.Errorf("database: read a guest's finding: %w", err)
	}
	e.Since, err = parseTime(since)
	return e, err == nil, err
}

// SetPending writes a guest's flag in state pending. A row that is there
// keeps the state on, and otherwise takes the operation ID, the cluster and
// the time given. A guest that is not here is ErrNotFound.
func (s *HAStore) SetPending(ctx context.Context, f models.HAFlag) error {
	return s.change(ctx, f.GuestID, func(tx *sql.Tx) error {
		here, _, err := guestHere(ctx, tx, f.GuestID)
		if err != nil {
			return err
		}
		if !here {
			return fmt.Errorf("guest %s: %w", f.GuestID, models.ErrNotFound)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO guest_ha (`+flagColumns+`) VALUES (?, ?, ?, 'pending', ?, ?)
			ON CONFLICT (guest_id) DO UPDATE SET cluster_id = excluded.cluster_id, op_id = excluded.op_id, since = excluded.since
			WHERE guest_ha.state = 'pending'`, f.GuestID, f.Kind, f.ClusterID, f.OpID, formatTime(f.Since))
		return err
	})
}

// DeleteFlag removes a guest's flag; none is not an error.
func (s *HAStore) DeleteFlag(ctx context.Context, guestID string) error {
	return s.change(ctx, guestID, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM guest_ha WHERE guest_id = ?`, guestID)
		return err
	})
}

// change runs fn in a transaction that counts as a change of the guest.
func (s *HAStore) change(ctx context.Context, guestID string, fn func(tx *sql.Tx) error) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		s.count.add(guestID)
		return fn(tx)
	})
}

func (s *HAStore) inTx(ctx context.Context, fn func(tx *sql.Tx) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("database: begin: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("database: commit: %w", err)
	}
	return nil
}

// Seen is what a confirmed state of the cluster showed of a listed guest.
type Seen struct {
	ClusterID string
	// Owner is the guest's owner; Here says that it is this node.
	Owner string
	Here  bool
	HA    bool
	At    time.Time
}

// Record writes what a confirmed state showed of a guest that Guests had
// listed before the state was read: with this node as the owner the finding
// goes, and with HA on the flag is on; with another owner, and no move row,
// the finding stands. It writes nothing when the guest is gone, moves, or
// changed since it was listed: then the state says nothing of the guest
// that is here now. It reports whether it could write.
func (s *HAStore) Record(ctx context.Context, g ListedGuest, seen Seen) (wrote bool, err error) {
	if g.Moving {
		return false, nil
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		here, moving, err := guestHere(ctx, tx, g.ID)
		if err != nil || !here || moving || s.count.of(g.ID) != g.count {
			return err
		}
		wrote = true
		if !seen.Here {
			_, err := tx.ExecContext(ctx, `INSERT INTO guest_elsewhere (guest_id, kind, owner, cluster_id, since) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT (guest_id) DO UPDATE SET owner = excluded.owner, cluster_id = excluded.cluster_id`,
				g.ID, g.Kind, seen.Owner, seen.ClusterID, formatTime(seen.At))
			return err
		}
		if seen.HA {
			if err := flagOnTx(ctx, tx, g.ID, g.Kind, seen.ClusterID, seen.At); err != nil {
				return err
			}
		}
		return deleteElsewhereTx(ctx, tx, g.ID)
	})
	if err != nil {
		return false, fmt.Errorf("database: record the cluster's state of guest %s: %w", g.ID, err)
	}
	return wrote, nil
}

// ArriveTx is a move's activation: the finding goes, and with HA on the
// flag is on (D12), in the transaction that inserts the guest's rows.
func ArriveTx(ctx context.Context, tx *sql.Tx, guestID, kind, clusterID string, ha bool, at time.Time) error {
	if ha {
		if err := flagOnTx(ctx, tx, guestID, kind, clusterID, at); err != nil {
			return fmt.Errorf("database: set HA flag: %w", err)
		}
	}
	return deleteElsewhereTx(ctx, tx, guestID)
}

func flagOnTx(ctx context.Context, tx *sql.Tx, guestID, kind, clusterID string, at time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO guest_ha (`+flagColumns+`) VALUES (?, ?, ?, 'on', '', ?)
		ON CONFLICT (guest_id) DO UPDATE SET state = 'on', cluster_id = excluded.cluster_id, since = excluded.since
		WHERE guest_ha.state <> 'on' OR guest_ha.cluster_id <> excluded.cluster_id`, guestID, kind, clusterID, formatTime(at))
	return err
}

func deleteElsewhereTx(ctx context.Context, tx *sql.Tx, guestID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM guest_elsewhere WHERE guest_id = ?`, guestID); err != nil {
		return fmt.Errorf("database: delete a guest's finding: %w", err)
	}
	return nil
}

// deleteHATx removes both rows of a guest whose own rows go in tx.
func deleteHATx(ctx context.Context, tx *sql.Tx, guestID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM guest_ha WHERE guest_id = ?`, guestID); err != nil {
		return fmt.Errorf("database: delete HA flag: %w", err)
	}
	return deleteElsewhereTx(ctx, tx, guestID)
}

// guestHere says whether the guest's rows exist and whether a move has it.
func guestHere(ctx context.Context, tx *sql.Tx, guestID string) (here, moving bool, err error) {
	var g, m int
	err = tx.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM virtual_machines WHERE id = ?1) + (SELECT COUNT(*) FROM containers WHERE id = ?1),
		(SELECT COUNT(*) FROM guest_moves WHERE guest_id = ?1)`, guestID).Scan(&g, &m)
	return g > 0, m > 0, err
}
