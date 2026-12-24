package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
)

// V1, D7 (step 9b-1a): a move's three entry types through ha-write, with
// the origin from the writer, each actor rule, and ha-read giving moving,
// activation and last_move to both nodes.
func TestHAMoveWrite(t *testing.T) {
	h := newHarness(t)
	defer h.stopAll()
	nodes := h.cluster("smith", "langrishe", "star")
	ctx := context.Background()
	l := h.leader()
	x := follower(h)
	var third *tnode
	for _, n := range nodes {
		if n != l && n != x {
			third = n
		}
	}
	add := guestReq(clusterstate.TypeGuestAdd, "mv-add", `{"id":"`+guestID1+`","kind":"container","name":"web1","task_id":""}`)
	if _, err := x.svc.GuestsWrite(ctx, add); err != nil {
		t.Fatalf("add: %v", err)
	}
	move := "e1f2a3b4-0000-4000-8000-0000000000a1"
	started := `{"guest_id":"` + guestID1 + `","move_id":"` + move + `","phase":"started","to":"` + l.id + `","was_running":true}`
	opError(t, ignoreRes(x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestMoving, "m-0", "user:andy", started))), haapi.CodeLevel)
	h.eventually("level 2", 30*time.Second, func() bool {
		_, err := l.svc.RaiseFeatureLevel(ctx, 2, "root", "")
		return err == nil
	})
	for _, n := range nodes {
		h.eventually(n.name+" at level 2", 20*time.Second, func() bool { return levelOf(n) == 2 })
	}
	must := func(n *tnode, typ, op, actor, data string) {
		t.Helper()
		if _, err := n.svc.HAWrite(ctx, haReq(typ, op, actor, data)); err != nil {
			t.Fatalf("%s %s: %v", typ, op, err)
		}
	}
	must(x, clusterstate.TypeGuestReplication, "r-1", "user:andy", `{"guest_id":"`+guestID1+`","target":"`+l.id+`","interval_s":900}`)
	must(l, clusterstate.TypeGuestReplicaReady, "rr-1", haapi.ActorReplication, `{"guest_id":"`+guestID1+`","ready":true,"base":"skep-repl-2","missing_bridges":[]}`)
	// Started only by a user; by Skep's own actor refused before anything.
	if _, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestMoving, "m-1", haapi.ActorMove, started)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("started by skep:move: %v", err)
	}
	must(x, clusterstate.TypeGuestMoving, "m-2", "user:andy", started)
	h.eventually("the move on both nodes", 10*time.Second, func() bool {
		for _, n := range []*tnode{x, l} {
			a, err := n.svc.HARead(ctx, 0, 0)
			g, ok := a.Find(guestID1)
			if err != nil || !ok || g.Moving == nil || g.Moving.MoveID != move || g.Moving.From != x.id {
				return false
			}
		}
		return true
	})
	owner := `{"guest_id":"` + guestID1 + `","to":"` + l.id + `","reason":"move","move_id":"` + move + `","base":"skep-repl-2"}`
	if _, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestOwner, "o-1", "user:andy", owner)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("the owner change by a user: %v", err)
	}
	withFrom := `{"guest_id":"` + guestID1 + `","from":"` + x.id + `","to":"` + l.id + `","reason":"move","move_id":"` + move + `","base":"skep-repl-2"}`
	if _, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestOwner, "o-2", haapi.ActorMove, withFrom)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("a body with from: %v", err)
	}
	// A third member's passed owner change is refused: the origin is its key.
	body, _ := json.Marshal(haReq(clusterstate.TypeGuestOwner, "o-3", haapi.ActorMove, owner))
	if _, err := l.svc.handleHAWrite(raftnet.Peer{NodeID: third.id}, body); peerCode(err) != clusterstate.CodeNotOwner {
		t.Fatalf("a third member's owner change: %v", err)
	}
	must(x, clusterstate.TypeGuestOwner, "o-4", haapi.ActorMove, owner)
	// Repeated with the same operation ID: a duplicate.
	if res, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestOwner, "o-4", haapi.ActorMove, owner)); err != nil || res.Outcome != haapi.WriteDuplicate {
		t.Fatalf("the repeat: %+v %v", res, err)
	}
	// The abort is now refused.
	aborted := `{"guest_id":"` + guestID1 + `","move_id":"` + move + `","phase":"ended","result":"aborted"}`
	if _, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestMoving, "e-1", haapi.ActorMove, aborted)); opCode(err) != clusterstate.CodeNotOwner {
		t.Fatalf("an abort after the owner change: %v", err)
	}
	h.eventually("the activation on the new owner", 10*time.Second, func() bool {
		a, err := l.svc.HARead(ctx, 0, 0)
		g, ok := a.Find(guestID1)
		return err == nil && ok && g.Owner == l.id && g.Activation != nil && g.Activation.Base == "skep-repl-2" &&
			g.Replication != nil && g.Replication.Target == x.id && g.Replication.IntervalS == 900
	})
	must(l, clusterstate.TypeGuestActivated, "a-1", haapi.ActorMove, `{"guest_id":"`+guestID1+`","move_id":"`+move+`"}`)
	completed := `{"guest_id":"` + guestID1 + `","move_id":"` + move + `","phase":"ended","result":"completed"}`
	if _, err := l.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestMoving, "c-0", "user:andy", completed)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("completed by a user: %v", err)
	}
	must(l, clusterstate.TypeGuestMoving, "c-1", haapi.ActorMove, completed)
	h.eventually("last_move on the old owner", 10*time.Second, func() bool {
		a, err := x.svc.HARead(ctx, 0, 0)
		g, ok := a.Find(guestID1)
		return err == nil && ok && g.Moving == nil && g.Activation == nil && g.LastMove != nil && g.LastMove.Result == clusterstate.MoveCompleted
	})
}
