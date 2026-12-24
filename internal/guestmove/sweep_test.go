package guestmove

import (
	"context"
	"errors"
	"testing"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// V5 (D19, D20): a crash after each step of guest.to_replica, then the
// agent's restart and its sweep: the guest is a replica at the base, its
// rows and the move row are gone, nothing was destroyed.
func TestToReplicaCrashTable(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{hostops.OwnerContainer, hostops.OwnerVM} {
		steps := []string{"drop", "protect", "rename", "owner", "rollback", "rundir", "delete"}
		if kind == hostops.OwnerContainer {
			steps = append([]string{"interfaces"}, steps...)
		}
		for _, step := range steps {
			t.Run(kind+"/after "+step, func(t *testing.T) {
				a := newNode(t, "smith")
				id, base := jailID, baseOf([]string{""}, "skep-repl-3", "3")
				if kind == hostops.OwnerVM {
					id, base = vmID, baseOf([]string{"", "disk0"}, "skep-repl-5", "5")
					a.addVM([]byte("vars"))
				} else {
					a.addJail()
				}
				if step == "delete" {
					a.guests.fail = "delete"
				} else {
					a.disk.crash = step
				}
				if err := leaveAndConvert(t, a, kind, id, base); !errors.Is(err, errCrash) {
					t.Fatalf("the crash: %v", err)
				}
				if row, ok, _ := a.moves.Get(ctx, id); !ok || row.State != models.MoveConverting {
					t.Fatalf("after the crash: %+v %v", row, ok)
				}
				a.restart()
				if err := a.svc.Sweep(ctx); err != nil {
					t.Fatal(err)
				}
				if rows, _ := a.svc.Rows(ctx); len(rows) != 0 {
					t.Fatalf("rows after the sweep: %+v", rows)
				}
				rec, ok, _ := a.recs.Replica(ctx, id)
				if !ok || rec.State != models.ReplicaReady || !rec.Base.Same(base) {
					t.Fatalf("record %+v %v", rec, ok)
				}
				if exists, _ := a.svc.o.Replicas.GuestExists(ctx, id); exists {
					t.Fatal("the guest's rows are left")
				}
				tr := a.disk.trees[id]
				if tr.place != "replica" || tr.owner || !tr.replicaOf || len(tr.snaps) != 1 || len(a.disk.destroyed) != 0 {
					t.Fatalf("tree %+v destroyed %v", tr, a.disk.destroyed)
				}
			})
		}
	}
}

// V5 (D16, D20): a crash after each step of guest.activate, then the
// restart and the sweep: the guest is the node's, the record and the row
// are gone.
func TestActivateCrashTable(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{hostops.OwnerContainer, hostops.OwnerVM} {
		steps := []string{"row", "a-parent", "a-drop", "a-props", "a-rename", "a-inherit", "a-mount", "insert"}
		if kind == hostops.OwnerContainer {
			steps = append(steps, "a-quota")
		} else {
			steps = append(steps, "a-vars")
		}
		for _, step := range steps {
			t.Run(kind+"/after "+step, func(t *testing.T) {
				a, b := newNode(t, "smith"), newNode(t, "langrishe")
				id, base := jailID, baseOf([]string{""}, "skep-repl-3", "3")
				if kind == hostops.OwnerVM {
					id, base = vmID, baseOf([]string{"", "disk0"}, "skep-repl-5", "5")
					a.addVM([]byte("vars"))
				} else {
					a.addJail()
				}
				b.replicaOf(a, kind, id, base)
				r := req(kind, id)
				r.Base = base.Snapshot
				switch step {
				case "row":
					if err := b.svc.prepareActivation(ctx, r); err != nil {
						t.Fatal(err)
					}
				case "insert":
					b.guests.fail = "insert"
				default:
					b.disk.crash = step
				}
				if step != "row" {
					if _, err := b.svc.runActivate(ctx, task(r), nil); !errors.Is(err, errCrash) {
						t.Fatalf("the crash: %v", err)
					}
				}
				if row, ok, _ := b.moves.Get(ctx, id); !ok || row.State != models.MoveActivating {
					t.Fatalf("after the crash: %+v %v", row, ok)
				}
				b.restart()
				if err := b.svc.Sweep(ctx); err != nil {
					t.Fatal(err)
				}
				if rows, _ := b.svc.Rows(ctx); len(rows) != 0 {
					t.Fatalf("rows after the sweep: %+v", rows)
				}
				if _, ok, _ := b.recs.Replica(ctx, id); ok {
					t.Fatal("the record is left")
				}
				if exists, _ := b.svc.o.Replicas.GuestExists(ctx, id); !exists {
					t.Fatal("no guest rows")
				}
				tr := b.disk.trees[id]
				if tr.place != "guest" || !tr.owner || tr.replicaOf {
					t.Fatalf("tree %+v", tr)
				}
				if kind == hostops.OwnerVM && string(b.disk.vars[id]) != "vars" {
					t.Fatalf("vars %q", b.disk.vars[id])
				}
				if kind == hostops.OwnerContainer && tr.quota != 3<<30 {
					t.Fatalf("quota %d", tr.quota)
				}
			})
		}
	}
}

// D20: a leaving row is left to skep-api; a row whose task runs is left.
func TestSweepLeavesLeavingAndRunning(t *testing.T) {
	ctx := context.Background()
	a := newNode(t, "smith")
	a.addJail()
	if _, err := a.svc.runLeave(ctx, task(req(hostops.OwnerContainer, jailID)), nil); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if row, ok, _ := a.moves.Get(ctx, jailID); !ok || row.State != models.MoveLeaving || a.disk.trees[jailID].place != "guest" {
		t.Fatalf("the sweep touched a leaving row: %+v", row)
	}
	release, _ := a.svc.hold(jailID)
	defer release()
	if rows, _ := a.svc.Rows(ctx); len(rows) != 1 || !rows[0].Running {
		t.Fatalf("rows %+v", rows)
	}
}
