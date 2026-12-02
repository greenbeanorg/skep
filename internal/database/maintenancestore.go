package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/greenbeanorg/skep/internal/tasks"
)

// MaintenanceStore reads and writes the agent's node_maintenance row (ADR
// 0013 amendment 12).
type MaintenanceStore struct {
	db *sql.DB
}

// NewMaintenanceStore returns the maintenance store for the agent database.
func NewMaintenanceStore(db *sql.DB) *MaintenanceStore { return &MaintenanceStore{db: db} }

var _ tasks.MaintenanceStore = (*MaintenanceStore)(nil)

// Maintenance returns the saved maintenance mode; off without a row.
func (s *MaintenanceStore) Maintenance(ctx context.Context) (tasks.Maintenance, error) {
	var enabled int
	var at, by string
	err := s.db.QueryRowContext(ctx, `SELECT enabled, changed_at, changed_by FROM node_maintenance WHERE id = 1`).Scan(&enabled, &at, &by)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return tasks.Maintenance{}, nil
	case err != nil:
		return tasks.Maintenance{}, fmt.Errorf("database: read the maintenance mode: %w", err)
	case enabled == 0:
		return tasks.Maintenance{}, nil
	}
	since, err := parseTime(at)
	if err != nil {
		return tasks.Maintenance{}, fmt.Errorf("database: read the maintenance mode: %w", err)
	}
	return tasks.Maintenance{Enabled: true, Since: since, ChangedBy: by}, nil
}

// SetMaintenance saves the maintenance mode, in one transaction.
func (s *MaintenanceStore) SetMaintenance(ctx context.Context, enabled bool, at time.Time, by string) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("database: save the maintenance mode: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
			err = fmt.Errorf("database: save the maintenance mode: %w", err)
		}
	}()
	v := 0
	if enabled {
		v = 1
	}
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO node_maintenance (id, enabled, changed_at, changed_by) VALUES (1, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET enabled = excluded.enabled, changed_at = excluded.changed_at, changed_by = excluded.changed_by`,
		v, formatTime(at), by); err != nil {
		return err
	}
	return tx.Commit()
}
