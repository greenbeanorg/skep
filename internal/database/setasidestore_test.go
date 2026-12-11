package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	saVM   = "a1a1a1a1-2222-4222-8333-444455556666"
	saSnap = "b1b1b1b1-2222-4222-8333-444455556666"
	saID   = "c1c1c1c1-2222-4222-8333-444455556666"
)

func saRecord(id, dataset, def string) models.SetAsideRecord {
	return models.SetAsideRecord{ID: id, GuestID: saVM, Kind: "vm", GuestName: "web", Pool: "tank", Dataset: dataset,
		Definition: []byte(def), NewRows: []byte(`{"vm":{}}`), Reason: models.SetAsideRestore, BackupID: saID, TaskID: id,
		State: models.SetAsidePending, SetAsideAt: time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC)}
}

// D12: the table keeps a row as written; Keep runs the replacement and
// the state change in one transaction (a failing replacement leaves the
// row pending); a dataset is unique; Get of an unknown ID is not found.
func TestSetAsideStore(t *testing.T) {
	ctx := context.Background()
	s := NewSetAsideStore(migratedDB(t))
	rec := saRecord(saID, "tank/skep/setaside/"+saVM+"-20261210T160000Z", `{"kind":"vm"}`)
	if err := s.InsertPending(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertPending(ctx, saRecord("d1d1d1d1-2222-4222-8333-444455556666", rec.Dataset, `{}`)); err == nil {
		t.Error("a second row for the same dataset")
	}
	got, err := s.Get(ctx, saID)
	if err != nil || got.Dataset != rec.Dataset || got.State != models.SetAsidePending || string(got.NewRows) != `{"vm":{}}` ||
		!got.SetAsideAt.Equal(rec.SetAsideAt) {
		t.Fatalf("%+v %v", got, err)
	}
	boom := errors.New("boom")
	if err := s.Keep(ctx, saID, func(context.Context, *sql.Tx) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("keep: %v", err)
	}
	if got, _ := s.Get(ctx, saID); got.State != models.SetAsidePending {
		t.Fatal("a failed replacement kept the row")
	}
	if err := s.Keep(ctx, saID, func(context.Context, *sql.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, saID); got.State != models.SetAsideKept || string(got.NewRows) != `{}` {
		t.Fatalf("kept %+v", got)
	}
	if err := s.Keep(ctx, saID, func(context.Context, *sql.Tx) error { return nil }); err == nil {
		t.Error("a kept row was kept again")
	}
	if l, _ := s.List(ctx); len(l) != 1 {
		t.Fatalf("list %+v", l)
	}
	if err := s.Delete(ctx, saID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, saID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("get after delete: %v", err)
	}
}

// V7 (D11): a set-aside copy of a clone keeps its origin: the snapshot's
// clones name the copy (set_aside true) until its row is deleted; and a
// guest's ReplaceTx deletes its snapshot rows (D9).
func TestClonesOfSetAsideAndReplace(t *testing.T) {
	ctx := context.Background()
	db := migratedDB(t)
	mustExec(t, db, `INSERT INTO nodes (id, name, is_local) VALUES ('n1', 'node1', 1)`)
	at := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	vms, snaps, sa := NewVMStore(db), NewSnapshotStore(db), NewSetAsideStore(db)
	vm := models.VM{ID: saVM, NodeID: "n1", Name: "web", Engine: "bhyve", CPUCount: 1, MemoryBytes: 256 << 20, Firmware: "uefi",
		CreatedAt: at, UpdatedAt: at}
	inTx := func(fn func(*sql.Tx) error) {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := fn(tx); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	inTx(func(tx *sql.Tx) error { return vms.InsertTx(ctx, tx, vm, "skep") })
	inTx(func(tx *sql.Tx) error {
		return snaps.InsertTx(ctx, tx, models.Snapshot{ID: saSnap, ResourceKind: "vm", ResourceID: saVM, Name: "s1", Consistency: "crash_consistent",
			CreatedAt: at}, 10)
	})
	if err := sa.InsertPending(ctx, saRecord(saID, "tank/skep/setaside/x", `{"kind":"vm","cloned_from_snapshot_id":"`+saSnap+`"}`)); err != nil {
		t.Fatal(err)
	}
	clones, err := snaps.ClonesOf(ctx, []string{saSnap})
	if err != nil || len(clones[saSnap]) != 1 || !clones[saSnap][0].SetAside || clones[saSnap][0].ID != saID || clones[saSnap][0].Name != "web" {
		t.Fatalf("clones %+v %v", clones, err)
	}
	if msg := models.SnapshotClonesMessage(clones[saSnap]); msg == "" || !strings.Contains(msg, "skepctl ha set-aside discard "+saID) {
		t.Errorf("message %q", msg)
	}
	if err := sa.Delete(ctx, saID); err != nil {
		t.Fatal(err)
	}
	if clones, _ := snaps.ClonesOf(ctx, []string{saSnap}); len(clones) != 0 {
		t.Fatalf("clones after the discard %+v", clones)
	}
	// D9: the guest's rows replaced, its snapshot rows go.
	vm.Name = "web"
	inTx(func(tx *sql.Tx) error { return vms.ReplaceTx(ctx, tx, vm, "skep") })
	if l, _ := snaps.List(ctx, "vm", saVM); len(l) != 0 {
		t.Errorf("snapshot rows %+v", l)
	}
	if got, err := vms.Get(ctx, saVM); err != nil || !got.Provisioned {
		t.Errorf("%+v %v", got, err)
	}
}
