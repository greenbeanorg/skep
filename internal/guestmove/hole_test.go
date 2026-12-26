package guestmove

import (
	"context"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/hostops"
)

// The holes that the agent's own look closes (ADR 0014 amendment 12, D16).
// Each of these succeeded before it: the agent believed skep-api.

// The agent is asked to activate a ready replica while no move is under
// way: the guest runs on its owner, and would be startable twice.
func TestNoActivationWithoutAMove(t *testing.T) {
	ctx := context.Background()
	a, b := newNode(t, "smith"), newNode(t, "langrishe")
	a.addJail()
	base := baseOf([]string{""}, "skep-repl-3", "3")
	b.replicaOf(a, hostops.OwnerContainer, jailID, base)
	seen(b, haapi.Guest{ID: jailID, Kind: "container", Owner: a.id, Replication: &clusterstate.Replication{Target: b.id}})
	r := req(hostops.OwnerContainer, jailID)
	r.Base = base.Snapshot
	_, err := b.svc.runActivate(ctx, task(r), nil)
	if len(b.guests.cts) != 0 {
		t.Error("the guest is on both nodes")
	}
	if _, ok, _ := b.moves.Get(ctx, jailID); ok {
		t.Error("a row was written")
	}
	if _, ok, _ := b.recs.Replica(ctx, jailID); !ok || b.disk.trees[jailID].place != "replica" {
		t.Error("the replica is gone")
	}
	wantRefusal(t, err, "activation_refused", "not_pending")
}

// The agent is asked to cancel a leave while the move is open: the owner
// may still change, and the guest would be startable here meanwhile.
func TestNoCancelOfAnOpenMove(t *testing.T) {
	a := newNode(t, "smith")
	leaving(t, a)
	seen(a, haapi.Guest{ID: jailID, Kind: "container", Owner: a.id, Moving: &clusterstate.Moving{MoveID: moveID, From: a.id, To: "other"}})
	_, err := a.svc.runCancel(context.Background(), task(req(hostops.OwnerContainer, jailID)), nil)
	rowLeft(t, a)
	wantRefusal(t, err, "move_refused", "move_open")
}

// R3's restart: the node's skep-cluster has just started, and its state is
// of before the move's started entry. It says current, and shows no move.
func TestNoCancelFromAnOldState(t *testing.T) {
	a := newNode(t, "smith")
	leaving(t, a)
	seen(a, haapi.Guest{ID: jailID, Kind: "container", Owner: a.id})
	unconfirmed(a)
	_, err := a.svc.runCancel(context.Background(), task(req(hostops.OwnerContainer, jailID)), nil)
	rowLeft(t, a)
	wantRefusal(t, err, "cluster_state_unknown", "not_confirmed")
}

func leaving(t *testing.T, n *node) {
	t.Helper()
	n.addJail()
	if _, err := n.svc.runLeave(context.Background(), task(req(hostops.OwnerContainer, jailID)), nil); err != nil {
		t.Fatal(err)
	}
}

func rowLeft(t *testing.T, n *node) {
	t.Helper()
	if _, ok, _ := n.moves.Get(context.Background(), jailID); !ok {
		t.Error("the leaving row is gone: the guest is startable here")
	}
}
