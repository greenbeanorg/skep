package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/guestapi"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
)

func haReq(typ, op, actor, data string) haapi.WriteRequest {
	return haapi.WriteRequest{Type: typ, OpID: op, Actor: actor, RequestID: "req-ha", Data: json.RawMessage(data)}
}

// D1, D2, D3 and V2 (step 9a-2b): ha-write below level 2 is refused with
// level; at level 2 a member's write reaches the leader with the calling
// key's node as origin whatever the body says; a body that names an origin
// is refused; only the two types and their actors; ha-read answers the
// guests a node owns or is the target of, and its long poll misses no
// change.
func TestHAWriteAndRead(t *testing.T) {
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
	add := guestReq(clusterstate.TypeGuestAdd, "ha-add", `{"id":"`+guestID1+`","kind":"container","name":"web1","task_id":""}`)
	if _, err := x.svc.GuestsWrite(ctx, add); err != nil {
		t.Fatalf("add: %v", err)
	}
	setting := `{"guest_id":"` + guestID1 + `","target":"` + l.id + `","interval_s":900}`
	// Below level 2: 409 level, B7.1's text, nothing written.
	oe := opError(t, ignoreRes(x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplication, "r-0", "user:andy", setting))), haapi.CodeLevel)
	if oe.HTTPStatus != 409 || oe.Message != haapi.LevelText+"; nothing was written" {
		t.Fatalf("below level 2: %+v", oe)
	}
	body, _ := json.Marshal(haReq(clusterstate.TypeGuestReplication, "r-0", "user:andy", setting))
	if _, err := l.svc.handleHAWrite(raftnet.Peer{NodeID: x.id}, body); err == nil {
		t.Fatal("a passed write below level 2 was accepted")
	}
	h.eventually("level 2", 30*time.Second, func() bool {
		_, err := l.svc.RaiseFeatureLevel(ctx, 2, "root", "")
		return err == nil
	})
	for _, n := range nodes {
		h.eventually(n.name+" at level 2", 20*time.Second, func() bool { return levelOf(n) == 2 })
	}

	before, err := x.svc.HARead(ctx, 0, 0)
	if err != nil || !before.Current || len(before.Guests) != 1 || before.Guests[0].Replication != nil {
		t.Fatalf("read before: %+v %v", before, err)
	}
	// A long poll from the read's index wakes at the write.
	woke := make(chan haapi.Answer, 1)
	go func() {
		a, _ := l.svc.HARead(ctx, before.Index, 5*time.Second)
		woke <- a
	}()
	res, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplication, "r-1", "user:andy", setting))
	if err != nil || res.Outcome != haapi.WriteApplied || res.Index == 0 {
		t.Fatalf("setting through the follower: %+v %v", res, err)
	}
	select {
	case a := <-woke:
		if a.Index == before.Index {
			t.Fatalf("the long poll answered the old index: %+v", a)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the long poll did not wake")
	}
	// The entry's origin is the follower; its operation ID names it.
	h.eventually("the setting applied", 10*time.Second, func() bool {
		_, ok := x.svc.machine.OpIndex("ha:" + x.id + ":r-1")
		return ok
	})
	again, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplication, "r-1", "user:andy", setting))
	if err != nil || again.Outcome != haapi.WriteDuplicate || again.Index != res.Index {
		t.Fatalf("the same operation again: %+v %v", again, err)
	}
	same, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplication, "r-2", "user:andy", setting))
	if err != nil || same.Outcome != haapi.WriteUnchanged {
		t.Fatalf("the same setting again: %+v %v", same, err)
	}
	// No change is missed between two polls.
	a1, _ := x.svc.HARead(ctx, 0, 0)
	if _, err := l.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplicaReady, "rr-1", haapi.ActorReplication,
		`{"guest_id":"`+guestID1+`","ready":true,"base":"skep-repl-1","missing_bridges":[]}`)); err != nil {
		t.Fatalf("replica_ready by the target: %v", err)
	}
	h.eventually("the follower sees replica_ready", 10*time.Second, func() bool {
		a2, err := x.svc.HARead(ctx, a1.Index, 0)
		if err != nil || a2.Index == a1.Index {
			return false
		}
		g, ok := a2.Find(guestID1)
		r, ready := g.Ready(l.id)
		return ok && ready && r.Ready && r.Base == "skep-repl-1"
	})
	// The owner and the target see the guest; the third node does not.
	for _, n := range []*tnode{x, l} {
		h.eventually(n.name+" lists the guest", 10*time.Second, func() bool {
			a, err := n.svc.HARead(ctx, 0, 0)
			g, ok := a.Find(guestID1)
			return err == nil && ok && g.Owner == x.id && g.Replication != nil && g.Replication.Target == l.id && g.Replication.IntervalS == 900
		})
	}
	if a, err := third.svc.HARead(ctx, 0, 0); err != nil || !a.Current || len(a.Guests) != 0 {
		t.Fatalf("the third node: %+v %v", a, err)
	}

	// V2: a passed write's origin is the calling key's node: from the third
	// node's key the owner's setting is refused not_owner.
	other := `{"guest_id":"` + guestID1 + `","target":"` + third.id + `","interval_s":600}`
	body, _ = json.Marshal(haReq(clusterstate.TypeGuestReplication, "r-3", "user:andy", other))
	if _, err := l.svc.handleHAWrite(raftnet.Peer{NodeID: third.id}, body); peerCode(err) != clusterstate.CodeNotOwner {
		t.Fatalf("another node's key: %v", err)
	}
	// From the owner's key it is applied, with the owner as origin.
	if _, err := l.svc.handleHAWrite(raftnet.Peer{NodeID: x.id}, body); err != nil {
		t.Fatalf("the owner's key: %v", err)
	}
	if _, ok := l.svc.machine.OpIndex("ha:" + x.id + ":r-3"); !ok {
		t.Fatal("the passed write's operation ID does not name the calling node")
	}
	// A body that names an origin, at the top or in the data, is refused.
	withOrigin := `{"type":"guest.replication","op_id":"r-4","actor":"user:andy","origin":"` + third.id + `","data":` + setting + `}`
	if _, err := l.svc.handleHAWrite(raftnet.Peer{NodeID: x.id}, []byte(withOrigin)); peerCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("an origin in the body: %v", err)
	}
	inData := `{"guest_id":"` + guestID1 + `","target":"` + l.id + `","interval_s":900,"origin":"` + third.id + `"}`
	if _, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplication, "r-5", "user:andy", inData)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("an origin in the data: %v", err)
	}
	readyWithTarget := `{"guest_id":"` + guestID1 + `","ready":false,"base":"","missing_bridges":[],"target":"` + third.id + `"}`
	if _, err := third.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplicaReady, "rr-2", haapi.ActorReplication, readyWithTarget)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("a target in replica_ready's data: %v", err)
	}
	// D3: the actors.
	if _, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplication, "r-6", haapi.ActorReplication, setting)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("skep:replication for guest.replication: %v", err)
	}
	ready := `{"guest_id":"` + guestID1 + `","ready":false,"base":"","missing_bridges":[]}`
	if _, err := third.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplicaReady, "rr-3", "user:andy", ready)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("a user for guest.replica_ready: %v", err)
	}
	// Only the two types.
	if _, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestRemove, "r-7", "user:andy", `{"id":"`+guestID1+`"}`)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("another type: %v", err)
	}
	// replica_ready from a node that is not the target is refused by apply.
	if _, err := l.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestReplicaReady, "rr-4", haapi.ActorReplication, ready)); opCode(err) != clusterstate.CodeInvalid {
		t.Fatalf("replica_ready from the old target: %v", err)
	}
}

func ignoreRes(_ haapi.WriteResult, err error) error { return err }

func peerCode(err error) string {
	if pe, ok := err.(*raftnet.PeerError); ok {
		return pe.Code
	}
	return ""
}

var _ = guestapi.WriteApplied
