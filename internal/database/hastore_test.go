package database

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	haGuest = "a1b2c3d4-0000-4000-8000-000000000001"
	haMove  = "e1f2a3b4-0000-4000-8000-0000000000a1"
	haOp    = "0f0f0f0f-0000-4000-8000-000000000001"
)

type haRig struct {
	t     *testing.T
	db    *sql.DB
	node  string
	moves *MoveStore
	vms   *VMStore
	s     *HAStore
}

func newHARig(t *testing.T) *haRig {
	db := migratedDB(t)
	node, err := EnsureLocalNode(context.Background(), db, "n")
	if err != nil {
		t.Fatal(err)
	}
	r := &haRig{t: t, db: db, node: node, moves: NewMoveStore(db), vms: NewVMStore(db)}
	r.s = NewHAStore(db, r.moves)
	r.insert()
	return r
}

func (r *haRig) tx(fn func(tx *sql.Tx) error) {
	r.t.Helper()
	if err := r.s.inTx(context.Background(), fn); err != nil {
		r.t.Fatal(err)
	}
}

func (r *haRig) vm() models.VM {
	return models.VM{ID: haGuest, NodeID: r.node, Name: "web1", Engine: models.EngineBhyve, CPUCount: 1, MemoryBytes: 256 << 20,
		Firmware: models.FirmwareUEFI, CreatedAt: time.Unix(1900000000, 0)}
}

func (r *haRig) insert() {
	r.t.Helper()
	r.tx(func(tx *sql.Tx) error { return r.vms.InsertTx(context.Background(), tx, r.vm(), "skep") })
}

func (r *haRig) listed() ListedGuest {
	r.t.Helper()
	l, err := r.s.Guests(context.Background())
	if err != nil || len(l) != 1 {
		r.t.Fatalf("guests: %+v %v", l, err)
	}
	return l[0]
}

func (r *haRig) record(g ListedGuest, seen Seen) bool {
	r.t.Helper()
	seen.ClusterID, seen.At = "c1", time.Unix(1900000100, 0)
	wrote, err := r.s.Record(context.Background(), g, seen)
	if err != nil {
		r.t.Fatal(err)
	}
	return wrote
}

// leave and arrive are a whole move away and back.
func (r *haRig) leave() {
	r.t.Helper()
	ctx := context.Background()
	if err := r.moves.Insert(ctx, MoveRow{GuestID: haGuest, Kind: "vm", State: "converting", MoveID: haMove, Since: time.Now()}); err != nil {
		r.t.Fatal(err)
	}
	if err := r.moves.Finish(ctx, haGuest, haMove, "converting", func(ctx context.Context, tx *sql.Tx) error { return r.vms.DeleteTx(ctx, tx, haGuest) }); err != nil {
		r.t.Fatal(err)
	}
}

func (r *haRig) arrive(ha bool) {
	r.t.Helper()
	ctx := context.Background()
	if err := r.moves.Insert(ctx, MoveRow{GuestID: haGuest, Kind: "vm", State: "activating", MoveID: haMove, Since: time.Now()}); err != nil {
		r.t.Fatal(err)
	}
	if err := r.moves.Finish(ctx, haGuest, haMove, "activating", func(ctx context.Context, tx *sql.Tx) error {
		if err := r.vms.InsertTx(ctx, tx, r.vm(), "skep"); err != nil {
			return err
		}
		return ArriveTx(ctx, tx, haGuest, "vm", "c1", ha, time.Now())
	}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *haRig) counts() (flags, elsewhere int) {
	r.t.Helper()
	if err := r.db.QueryRow(`SELECT (SELECT COUNT(*) FROM guest_ha), (SELECT COUNT(*) FROM guest_elsewhere)`).Scan(&flags, &elsewhere); err != nil {
		r.t.Fatal(err)
	}
	return flags, elsewhere
}

// D7, D8: the flag's life, and that each row goes with the guest's rows and
// not with a restore over.
func TestHAFlagRows(t *testing.T) {
	ctx := context.Background()
	r := newHARig(t)
	if err := r.s.SetPending(ctx, models.HAFlag{GuestID: haMove, Kind: "vm", ClusterID: "c1", OpID: haOp, Since: time.Now()}); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("a flag for a guest that is not here: %v", err)
	}
	pend := models.HAFlag{GuestID: haGuest, Kind: "vm", ClusterID: "c1", OpID: haOp, Since: time.Now()}
	for _, op := range []string{haOp, haMove} {
		pend.OpID = op
		if err := r.s.SetPending(ctx, pend); err != nil {
			t.Fatal(err)
		}
		if f, ok, err := r.s.Flag(ctx, haGuest); err != nil || !ok || f.State != models.HAFlagPending || f.OpID != op {
			t.Fatalf("pending: %+v %v %v", f, ok, err)
		}
	}
	if !r.record(r.listed(), Seen{Owner: r.node, Here: true, HA: true}) {
		t.Fatal("not recorded")
	}
	if err := r.s.SetPending(ctx, pend); err != nil {
		t.Fatal(err)
	}
	if f, _, _ := r.s.Flag(ctx, haGuest); f.State != models.HAFlagOn {
		t.Fatalf("pending over on: %+v", f)
	}
	r.record(r.listed(), Seen{Owner: "n2"})
	r.tx(func(tx *sql.Tx) error { return r.vms.ReplaceTx(ctx, tx, r.vm(), "skep") })
	if f, e := r.counts(); f != 1 || e != 1 {
		t.Fatalf("a restore over touched the rows: %d %d", f, e)
	}
	if err := r.vms.Delete(ctx, haGuest); err != nil {
		t.Fatal(err)
	}
	if f, e := r.counts(); f != 0 || e != 0 {
		t.Fatalf("a delete left rows: %d %d", f, e)
	}
	// An activation writes the flag, a conversion takes both rows along.
	r.arrive(true)
	r.record(r.listed(), Seen{Owner: "n2"})
	if f, e := r.counts(); f != 1 || e != 1 {
		t.Fatalf("after the arrival: %d %d", f, e)
	}
	r.leave()
	if f, e := r.counts(); f != 0 || e != 0 {
		t.Fatalf("a conversion left rows: %d %d", f, e)
	}
}

// D10: a write is dropped when the guest moves, is gone, or left and came
// back since it was listed; and when its flag was removed meanwhile.
func TestRecordOnlyOfTheListedGuest(t *testing.T) {
	ctx := context.Background()
	other := Seen{Owner: "n2"}
	for name, change := range map[string]func(r *haRig){
		"a move row": func(r *haRig) {
			if err := r.moves.Insert(ctx, MoveRow{GuestID: haGuest, Kind: "vm", State: "leaving", MoveID: haMove, Since: time.Now()}); err != nil {
				t.Fatal(err)
			}
		},
		"gone":          func(r *haRig) { r.leave() },
		"away and back": func(r *haRig) { r.leave(); r.arrive(false) },
	} {
		r := newHARig(t)
		g := r.listed()
		change(r)
		if r.record(g, other) {
			t.Errorf("%s: a finding was written", name)
		}
		if _, e := r.counts(); e != 0 {
			t.Errorf("%s: %d findings", name, e)
		}
	}
	r := newHARig(t)
	r.record(r.listed(), Seen{Owner: r.node, Here: true, HA: true})
	g := r.listed()
	if err := r.s.DeleteFlag(ctx, haGuest); err != nil {
		t.Fatal(err)
	}
	if r.record(g, Seen{Owner: r.node, Here: true, HA: true}) {
		t.Fatal("an older look wrote the flag again")
	}
	// The finding goes when this node is the owner.
	r.record(r.listed(), other)
	if _, e := r.counts(); e != 1 {
		t.Fatal("no finding")
	}
	r.record(r.listed(), Seen{Owner: r.node, Here: true})
	if f, e := r.counts(); f != 0 || e != 0 {
		t.Fatalf("the finding stayed: %d %d", f, e)
	}
}
