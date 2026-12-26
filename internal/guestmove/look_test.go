package guestmove

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// seen gives n a confirmed answer with these guests.
func seen(n *node, guests ...haapi.Guest) {
	n.look = func() (haapi.Answer, error) {
		return haapi.Answer{ClusterID: clusterID, NodeID: n.id, FeatureLevel: 2, Current: true, Confirmed: true, Guests: guests}, nil
	}
}

// unconfirmed makes n's answers merely current, and its tasks impatient.
func unconfirmed(n *node) {
	old := n.look
	n.look = func() (haapi.Answer, error) { a, err := old(); a.Confirmed = false; return a, err }
	n.svc.lookEvery, n.svc.lookFor = 2*time.Millisecond, 30*time.Millisecond
}

const otherMove = "e1f2a3b4-0000-4000-8000-0000000000a9"

// D11's table, row by row: what each rule accepts and what it refuses.
func TestLookTable(t *testing.T) {
	const me, other = "me", "other"
	act := func(owner, move, base string) *haapi.Guest {
		return &haapi.Guest{ID: jailID, Owner: owner, Activation: &clusterstate.Activation{MoveID: move, Base: base}}
	}
	moving := func(owner, move string) *haapi.Guest {
		return &haapi.Guest{ID: jailID, Owner: owner, Moving: &clusterstate.Moving{MoveID: move}}
	}
	plain := func(owner string) *haapi.Guest { return &haapi.Guest{ID: jailID, Owner: owner} }
	activate, sweep := mayActivate(jailID, moveID, "b1"), mayActivate(jailID, moveID, "")
	cancel, convert := mayCancel(jailID, moveID), mayConvert(jailID)
	for _, c := range []struct {
		name string
		rule func(haapi.Answer) error
		g    *haapi.Guest
		want string
	}{
		{"activate: pending here", activate, act(me, moveID, "b1"), ""},
		{"activate: another base", activate, act(me, moveID, "b2"), "not_pending"},
		{"activate: another move", activate, act(me, otherMove, "b1"), "not_pending"},
		{"activate: another owner", activate, act(other, moveID, "b1"), "not_pending"},
		{"activate: none pending", activate, plain(me), "not_pending"},
		{"activate: unknown guest", activate, nil, "not_pending"},
		{"sweep: pending here", sweep, act(me, moveID, "b2"), ""},
		{"sweep: another move", sweep, act(me, otherMove, "b1"), "not_pending"},
		{"sweep: another owner", sweep, act(other, moveID, "b1"), "not_pending"},
		{"cancel: over", cancel, plain(me), ""},
		{"cancel: another move open", cancel, moving(me, otherMove), ""},
		{"cancel: open", cancel, moving(me, moveID), "move_open"},
		{"cancel: another owner", cancel, plain(other), "move_open"},
		{"cancel: an activation pending", cancel, act(me, otherMove, "b1"), "move_open"},
		{"cancel: unknown guest", cancel, nil, "move_open"},
		{"convert: another owner", convert, plain(other), ""},
		{"convert: unknown guest", convert, nil, ""},
		{"convert: this node", convert, plain(me), "still_owner"},
	} {
		a := haapi.Answer{NodeID: me, Current: true, Confirmed: true, Guests: []haapi.Guest{{ID: vmID, Owner: me}}}
		if c.g != nil {
			a.Guests = append(a.Guests, *c.g)
		}
		got := ""
		var e *models.Error
		if errors.As(c.rule(a), &e) {
			got, _ = e.Details["reason"].(string)
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestUsable(t *testing.T) {
	good := haapi.Answer{ClusterID: clusterID, NodeID: "n", Current: true, Confirmed: true}
	if why := usable(good, "n", clusterID); why != "" {
		t.Errorf("refused: %s", why)
	}
	if why := usable(good, "n", ""); why != "" {
		t.Errorf("refused without a row's cluster: %s", why)
	}
	for name, change := range map[string]func(*haapi.Answer){
		"another node":    func(a *haapi.Answer) { a.NodeID = "x" },
		"not confirmed":   func(a *haapi.Answer) { a.Confirmed = false },
		"not current":     func(a *haapi.Answer) { a.Current = false },
		"stalled":         func(a *haapi.Answer) { a.Stalled = true },
		"joining":         func(a *haapi.Answer) { a.Joining = true },
		"removed":         func(a *haapi.Answer) { a.Removed = true },
		"another cluster": func(a *haapi.Answer) { a.ClusterID = "x" },
	} {
		a := good
		change(&a)
		if usable(a, "n", clusterID) == "" {
			t.Errorf("%s: believed", name)
		}
	}
}

// A task waits for a confirmed answer, and goes on when it comes.
func TestTaskWaitsForAConfirmedState(t *testing.T) {
	a := newNode(t, "smith")
	leaving(t, a)
	a.svc.lookEvery = time.Millisecond
	asked := 0
	a.look = func() (haapi.Answer, error) {
		if asked++; asked == 1 {
			return haapi.Answer{}, errors.New("no answer")
		}
		return haapi.Answer{ClusterID: clusterID, NodeID: a.id, Current: true, Confirmed: asked > 3, Guests: []haapi.Guest{{ID: jailID, Owner: a.id}}}, nil
	}
	if _, err := a.svc.runCancel(context.Background(), task(req(hostops.OwnerContainer, jailID)), nil); err != nil || asked != 4 {
		t.Fatalf("after %d reads: %v", asked, err)
	}
}

// guest.to_replica on a node that still owns the guest changes nothing,
// from a leaving and from a converting row.
func TestNoConversionByTheOwner(t *testing.T) {
	ctx := context.Background()
	a := newNode(t, "smith")
	a.addJail()
	base := baseOf([]string{""}, "skep-repl-3", "3")
	a.disk.crash = "drop"
	if err := leaveAndConvert(t, a, hostops.OwnerContainer, jailID, base); !errors.Is(err, errCrash) {
		t.Fatal(err)
	}
	seen(a, haapi.Guest{ID: jailID, Owner: a.id})
	r := req(hostops.OwnerContainer, jailID)
	r.Base = base.Snapshot
	_, err := a.svc.runToReplica(ctx, task(r), nil)
	wantRefusal(t, err, "move_refused", "still_owner")
	if err := a.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if a.disk.trees[jailID].place != "guest" || a.svc.problems[jailID] == "" || a.svc.waiting[jailID] {
		t.Errorf("after the sweep: %+v %q", a.disk.trees[jailID], a.svc.problems[jailID])
	}
}

// The sweep finishes nothing without a confirmed state, asks once for all
// rows, says so in the row's problem, looks at such a row again by itself,
// and leaves the others to the minute's sweep.
func TestSweepWaitsForTheCluster(t *testing.T) {
	ctx := context.Background()
	a, b := newNode(t, "smith"), newNode(t, "langrishe")
	a.addJail()
	base := baseOf([]string{""}, "skep-repl-3", "3")
	b.replicaOf(a, hostops.OwnerContainer, jailID, base)
	r := req(hostops.OwnerContainer, jailID)
	r.Base = base.Snapshot
	b.disk.crash = "a-props"
	if _, err := b.svc.runActivate(ctx, task(r), nil); !errors.Is(err, errCrash) {
		t.Fatal(err)
	}
	b.restart()
	asked := 0
	b.look = func() (haapi.Answer, error) { asked++; return haapi.Answer{}, errors.New("no answer") }
	for range 2 {
		if err := b.svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rows, _ := b.svc.Rows(ctx)
	if asked != 2 || len(rows) != 1 || rows[0].Problem != waitingForCluster || len(b.guests.cts) != 0 {
		t.Fatalf("after two sweeps: %d reads, %+v", asked, rows)
	}
	// A node that was removed says that it waits in vain.
	b.look = func() (haapi.Answer, error) { return haapi.Answer{NodeID: b.id, Removed: true}, nil }
	if err := b.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if rows, _ := b.svc.Rows(ctx); !strings.Contains(rows[0].Problem, waitingForCluster+", which will not come: this node was removed") {
		t.Errorf("a removed node's problem: %q", rows[0].Problem)
	}
	// Confirmed, and not pending: the row is left, once a minute.
	seen(b, haapi.Guest{ID: jailID, Owner: a.id})
	if err := b.svc.sweep(ctx, true); err != nil {
		t.Fatal(err)
	}
	if b.svc.due(jailID, true) || !b.svc.due(jailID, false) || len(b.guests.cts) != 0 {
		t.Error("a row the cluster's state speaks against still counts as waiting, or was finished")
	}
	b.look = nil
	if err := b.svc.sweep(ctx, true); err != nil || len(b.guests.cts) != 0 {
		t.Errorf("the waiting sweep finished another row: %v", err)
	}
	if err := b.svc.Sweep(ctx); err != nil || len(b.guests.cts) != 1 {
		t.Errorf("not finished: %v", err)
	}
}

// Without the cluster's read there is no service.
func TestClusterIsRequired(t *testing.T) {
	n := newNode(t, "smith")
	o := n.opts
	o.Cluster = nil
	if _, err := tryNew(o); err == nil {
		t.Error("a service that cannot look")
	}
}
