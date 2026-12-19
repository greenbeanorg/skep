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

// ReplicaStore reads and writes the agent's replicas table (agent/0007,
// ADR 0014 amendment 2).
type ReplicaStore struct {
	db *sql.DB
}

// NewReplicaStore returns the replica store for the agent database.
func NewReplicaStore(db *sql.DB) *ReplicaStore { return &ReplicaStore{db: db} }

// ReplicaCopy is one complete copy's description: its base, the
// definition that came with it, the definition's MAC addresses, where it
// came from and how many bytes it took.
type ReplicaCopy struct {
	Base       models.ReplicaBase `json:"base"`
	Definition json.RawMessage    `json:"definition"`
	MACs       []string           `json:"mac_addresses"`
	OriginNode string             `json:"origin_node"`
	Bytes      int64              `json:"bytes"`
}

// ReplicaRecord is one row of replicas. Base and Definition describe the
// complete copy (nil and empty while the first copy is received); Pending
// is the copy a replacement installs (state replacing only).
type ReplicaRecord struct {
	GuestID    string
	Kind       string
	State      string
	Base       *models.ReplicaBase
	Definition json.RawMessage
	MACs       []string
	Pending    *ReplicaCopy
	OriginNode string
	ReceivedAt time.Time
	Bytes      int64
}

const replicaColumns = `guest_id, kind, state, base, definition, mac_addresses, pending, origin_node, received_at, bytes`

func scanReplica(row rowScanner) (ReplicaRecord, error) {
	var (
		r                       ReplicaRecord
		base, def, pend, recvAt sql.NullString
		macs                    string
	)
	if err := row.Scan(&r.GuestID, &r.Kind, &r.State, &base, &def, &macs, &pend, &r.OriginNode, &recvAt, &r.Bytes); err != nil {
		return ReplicaRecord{}, err
	}
	if base.Valid {
		r.Base = &models.ReplicaBase{}
		if err := json.Unmarshal([]byte(base.String), r.Base); err != nil {
			return ReplicaRecord{}, fmt.Errorf("replica %s: base: %w", r.GuestID, err)
		}
	}
	if def.Valid {
		r.Definition = json.RawMessage(def.String)
	}
	if err := json.Unmarshal([]byte(macs), &r.MACs); err != nil {
		return ReplicaRecord{}, fmt.Errorf("replica %s: mac_addresses: %w", r.GuestID, err)
	}
	if pend.Valid {
		r.Pending = &ReplicaCopy{}
		if err := json.Unmarshal([]byte(pend.String), r.Pending); err != nil {
			return ReplicaRecord{}, fmt.Errorf("replica %s: pending: %w", r.GuestID, err)
		}
	}
	if recvAt.Valid {
		t, err := parseTime(recvAt.String)
		if err != nil {
			return ReplicaRecord{}, fmt.Errorf("replica %s: received_at: %w", r.GuestID, err)
		}
		r.ReceivedAt = t
	}
	return r, nil
}

// Replica returns one record; found is false without one.
func (s *ReplicaStore) Replica(ctx context.Context, guestID string) (ReplicaRecord, bool, error) {
	r, err := scanReplica(s.db.QueryRowContext(ctx, `SELECT `+replicaColumns+` FROM replicas WHERE guest_id = ?`, guestID))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ReplicaRecord{}, false, nil
	case err != nil:
		return ReplicaRecord{}, false, fmt.Errorf("database: read replica: %w", err)
	}
	return r, true, nil
}

// Replicas returns every record, by guest ID.
func (s *ReplicaStore) Replicas(ctx context.Context) ([]ReplicaRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+replicaColumns+` FROM replicas ORDER BY guest_id`)
	if err != nil {
		return nil, fmt.Errorf("database: list replicas: %w", err)
	}
	defer rows.Close()
	var out []ReplicaRecord
	for rows.Next() {
		r, err := scanReplica(rows)
		if err != nil {
			return nil, fmt.Errorf("database: list replicas: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func nullJSON(v any, isNil bool) (any, error) {
	if isNil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	return string(b), err
}

// PutReplica writes a record whole, in one statement: a state and its base
// and definition change together (D14).
func (s *ReplicaStore) PutReplica(ctx context.Context, r ReplicaRecord) error {
	return putReplica(ctx, s.db, r)
}

// PutReplicaTx is PutReplica inside tx (a move's last transaction).
func PutReplicaTx(ctx context.Context, tx *sql.Tx, r ReplicaRecord) error {
	return putReplica(ctx, tx, r)
}

// DeleteReplicaTx is DeleteReplica inside tx.
func DeleteReplicaTx(ctx context.Context, tx *sql.Tx, guestID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM replicas WHERE guest_id = ?`, guestID); err != nil {
		return fmt.Errorf("database: delete replica %s: %w", guestID, err)
	}
	return nil
}

func putReplica(ctx context.Context, db execer, r ReplicaRecord) error {
	base, err := nullJSON(r.Base, r.Base == nil)
	if err != nil {
		return err
	}
	pend, err := nullJSON(r.Pending, r.Pending == nil)
	if err != nil {
		return err
	}
	var def any
	if len(r.Definition) > 0 {
		def = string(r.Definition)
	}
	if r.MACs == nil {
		r.MACs = []string{}
	}
	macs, err := json.Marshal(r.MACs)
	if err != nil {
		return err
	}
	var recvAt any
	if !r.ReceivedAt.IsZero() {
		recvAt = formatTime(r.ReceivedAt)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO replicas (`+replicaColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (guest_id) DO UPDATE SET kind = excluded.kind, state = excluded.state, base = excluded.base,
		definition = excluded.definition, mac_addresses = excluded.mac_addresses, pending = excluded.pending,
		origin_node = excluded.origin_node, received_at = excluded.received_at, bytes = excluded.bytes`,
		r.GuestID, r.Kind, r.State, base, def, string(macs), pend, r.OriginNode, recvAt, r.Bytes)
	if err != nil {
		return fmt.Errorf("database: write replica %s: %w", r.GuestID, err)
	}
	return nil
}

// DeleteReplica removes a record; none is not an error.
func (s *ReplicaStore) DeleteReplica(ctx context.Context, guestID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM replicas WHERE guest_id = ?`, guestID); err != nil {
		return fmt.Errorf("database: delete replica %s: %w", guestID, err)
	}
	return nil
}

// GuestExists reports whether a VM or a container with the ID has a row
// on this node (the receiver's is_owner refusal).
func (s *ReplicaStore) GuestExists(ctx context.Context, id string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM virtual_machines WHERE id = ?) + (SELECT count(*) FROM containers WHERE id = ?)`, id, id).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("database: look up guest %s: %w", id, err)
	}
	return n > 0, nil
}

// MACHeld reports whether a guest on this node has the MAC address (a
// full copy's mac_in_use refusal); the error is vm_mac_in_use naming the
// holder.
func (s *ReplicaStore) MACHeld(ctx context.Context, mac string) error {
	return macHeld(ctx, s.db, models.VMNIC{MACAddress: mac})
}
