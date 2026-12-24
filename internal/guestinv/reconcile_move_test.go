package guestinv_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/guestinv"
	"github.com/greenbeanorg/skep/internal/guestinv/guestinvtest"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeHA answers ha-read from a function, so a test can change what the
// agent holds between the ha-read and the agent's read.
type fakeHA struct {
	answer func() (haapi.Answer, error)
	reads  int
}

func (f *fakeHA) Read(context.Context, uint64, time.Duration) (haapi.Answer, error) {
	f.reads++
	return f.answer()
}

func pending(id string, current bool) func() (haapi.Answer, error) {
	return func() (haapi.Answer, error) {
		a := haapi.Answer{Current: current}
		if current {
			a.Guests = []haapi.Guest{{ID: id, Owner: guestinvtest.NodeA,
				Activation: &clusterstate.Activation{MoveID: "m", Base: "skep-repl-4", Index: 9}}}
		}
		return a, nil
	}
}

func moveRig(t *testing.T, ha guestinv.HAReader) *rig {
	t.Helper()
	r := newRig(t)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	r.rec = guestinv.NewReconciler(guestinv.ReconcilerOptions{Agent: r.agent, Inventory: r.inv, HA: ha, Logger: quiet,
		NodeID: func(context.Context) (string, error) { return guestinvtest.NodeA, nil },
		Quorum: func() bool { return true }, Now: func() time.Time { return r.now }})
	return r
}

// V3 (step 9b-1a, D8): a round on the new owner between the ownership
// entry and the end of the activation writes nothing; without ha-read (as
// on main) the same round writes guest.remove.
func TestRoundLeavesAPendingActivation(t *testing.T) {
	ctx := context.Background()
	setup := func(r *rig) {
		if _, err := r.inv.Add(ctx, ct1, clusterstate.KindContainer, "web1", "", "user:andy", ""); err != nil {
			t.Fatal(err)
		}
	}
	// Main's code: no ha-read, the agent has no rows yet: removed.
	old := moveRig(t, nil)
	setup(old)
	if res := old.rec.Round(ctx); res.Removed != 1 {
		t.Fatalf("without ha-read: %+v", res)
	}
	ha := &fakeHA{answer: pending(ct1, true)}
	r := moveRig(t, ha)
	setup(r)
	before := r.sock.Writes
	if res := r.rec.Round(ctx); res.Removed != 0 || res.Added != 0 || r.sock.Writes != before || ha.reads != 1 {
		t.Fatalf("with the activation pending: %+v, %d writes", res, r.sock.Writes-before)
	}
	// ha-read not current: nothing is removed, and the round says so.
	r2 := moveRig(t, &fakeHA{answer: pending(ct1, false)})
	setup(r2)
	if res := r2.rec.Round(ctx); res.Removed != 0 || res.Held != 1 {
		t.Fatalf("not current: %+v", res)
	}
	// ha-read fails: the same.
	r3 := moveRig(t, &fakeHA{answer: func() (haapi.Answer, error) { return haapi.Answer{}, haapi.ErrNoAnswer }})
	setup(r3)
	if res := r3.rec.Round(ctx); res.Removed != 0 || res.Held != 1 {
		t.Fatalf("no answer: %+v", res)
	}
}

// V3: an activation that ends between the ha-read and the agent's read.
// The ha-read still shows it pending, the agent already has the rows:
// nothing is written; the next round, with the activation over, neither.
func TestRoundActivationEndsBetweenReads(t *testing.T) {
	ctx := context.Background()
	var r *rig
	ha := &fakeHA{}
	ha.answer = func() (haapi.Answer, error) {
		a, err := pending(ct1, true)()
		r.agent.cts[ct1] = models.Container{ID: ct1, Name: "web1"} // the activation's last transaction
		return a, err
	}
	r = moveRig(t, ha)
	if _, err := r.inv.Add(ctx, ct1, clusterstate.KindContainer, "web1", "", "user:andy", ""); err != nil {
		t.Fatal(err)
	}
	before := r.sock.Writes
	if res := r.rec.Round(ctx); res.Added+res.Removed+res.Held != 0 || r.sock.Writes != before {
		t.Fatalf("first round: %+v", res)
	}
	ha.answer = func() (haapi.Answer, error) { return haapi.Answer{Current: true}, nil }
	if res := r.rec.Round(ctx); res.Added+res.Removed+res.Held != 0 || r.sock.Writes != before {
		t.Fatalf("second round: %+v", res)
	}
}

// D8 (d): a guest the agent holds with a move row is never added, even
// when the inventory lacks it.
func TestRoundDoesNotAddAMovingGuest(t *testing.T) {
	r := moveRig(t, &fakeHA{answer: func() (haapi.Answer, error) { return haapi.Answer{Current: true}, nil }})
	r.agent.cts[ct1] = models.Container{ID: ct1, Name: "web1", Moving: &models.GuestMoving{State: models.MoveConverting, MoveID: "m"}}
	if res := r.rec.Round(context.Background()); res.Added != 0 || len(r.guests().Guests) != 0 {
		t.Fatalf("a moving guest was added: %+v", res)
	}
	r.agent.cts[ct1] = models.Container{ID: ct1, Name: "web1"}
	if res := r.rec.Round(context.Background()); res.Added != 1 {
		t.Fatalf("without the move row: %+v", res)
	}
}
