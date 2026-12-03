package database

import (
	"context"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/migrations"
)

// D14: migration 0006; no row means off; one row at most; the value, the
// time and who changed it are read back.
func TestMaintenanceStore(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := Migrate(ctx, db, migrations.Agent()); err != nil {
		t.Fatal(err)
	}
	s := NewMaintenanceStore(db)
	if m, err := s.Maintenance(ctx); err != nil || m != (tasks.Maintenance{}) {
		t.Fatalf("no row: %+v %v", m, err)
	}
	at := time.Date(2026, 12, 1, 12, 0, 0, 5e6, time.UTC)
	for _, on := range []bool{true, true, false, true} {
		if err := s.SetMaintenance(ctx, on, at, "skep-api"); err != nil {
			t.Fatal(err)
		}
		want := tasks.Maintenance{}
		if on {
			want = tasks.Maintenance{Enabled: true, Since: at, ChangedBy: "skep-api"}
		}
		if m, err := s.Maintenance(ctx); err != nil || m != want {
			t.Fatalf("%+v %v, want %+v", m, err, want)
		}
		at = at.Add(time.Second)
	}
	var rows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM node_maintenance`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("%d rows, %v", rows, err)
	}
	for _, q := range []string{
		`INSERT INTO node_maintenance (id, enabled, changed_at, changed_by) VALUES (2, 1, 'x', 'y')`,
		`UPDATE node_maintenance SET enabled = 2`,
		`UPDATE node_maintenance SET changed_by = NULL`,
	} {
		if _, err := db.Exec(q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
	// A cancelled write changes nothing.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.SetMaintenance(cctx, false, at, "x"); err == nil {
		t.Fatal("a cancelled write succeeded")
	}
	if m, err := s.Maintenance(ctx); err != nil || !m.Enabled {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := db.Exec(`UPDATE node_maintenance SET changed_at = 'not a time'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Maintenance(ctx); err == nil {
		t.Fatal("an unreadable time was accepted")
	}
}
