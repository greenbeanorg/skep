package service

import (
	"context"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
)

// D1, D5, D6: guest.ha through ha-write from a follower that owns the
// guest; Skep's own actor may only turn it off; the answer carries the
// setting and the epoch; with fewer than three voters the leader refuses on,
// before it writes, but not a repeat whose entry is applied, and never off.
func TestHAGuestHAWrite(t *testing.T) {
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
	h.eventually("level 2", 30*time.Second, func() bool {
		_, err := l.svc.RaiseFeatureLevel(ctx, 2, "root", "")
		return err == nil
	})
	for _, n := range nodes {
		h.eventually(n.name+" at level 2", 20*time.Second, func() bool { return levelOf(n) == 2 })
	}
	write := func(n *tnode, typ, op, actor, data string) (haapi.WriteResult, error) {
		return n.svc.HAWrite(ctx, haReq(typ, op, actor, data))
	}
	must := func(n *tnode, typ, op, actor, data string) {
		t.Helper()
		if r, err := write(n, typ, op, actor, data); err != nil || r.Outcome != haapi.WriteApplied {
			t.Fatalf("%s: %+v %v", op, r, err)
		}
	}
	on, off := `{"guest_id":"`+guestID1+`","on":true}`, `{"guest_id":"`+guestID1+`","on":false}`
	add := guestReq(clusterstate.TypeGuestAdd, "ha-add", `{"id":"`+guestID1+`","kind":"container","name":"web1","task_id":""}`)
	if _, err := x.svc.GuestsWrite(ctx, add); err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := write(x, clusterstate.TypeGuestHA, "h-0", "user:andy", on); opCode(err) != clusterstate.CodeNoReplication {
		t.Fatalf("without replication: %v", err)
	}
	must(x, clusterstate.TypeGuestReplication, "r-1", "user:andy", `{"guest_id":"`+guestID1+`","target":"`+l.id+`","interval_s":300}`)
	must(l, clusterstate.TypeGuestReplicaReady, "rr-1", haapi.ActorReplication, `{"guest_id":"`+guestID1+`","ready":true,"base":"skep-repl-1"}`)
	if _, err := write(x, clusterstate.TypeGuestHA, "h-1", haapi.ActorHA, on); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("skep:ha turned HA on: %v", err)
	}
	must(x, clusterstate.TypeGuestHA, "h-2", "user:andy", on)
	h.eventually("HA on the owner", 10*time.Second, func() bool {
		a, err := x.svc.HARead(ctx, 0, 0)
		return err == nil && a.Epoch == 1 && len(a.Guests) == 1 && a.Guests[0].HighlyAvailable()
	})
	// Two voters: a repeat of on is applied already, off goes through, a new
	// on is refused by the count and leaves no entry.
	h.remove(l, third.name)
	h.gone(third, 60*time.Second)
	h.eventually("two voters", 30*time.Second, func() bool { return len(leaseRaft{l.svc}.Voters()) == 2 })
	if r, err := write(x, clusterstate.TypeGuestHA, "h-3", "user:andy", on); err != nil || r.Outcome != haapi.WriteUnchanged {
		t.Fatalf("on again with two voters: %+v %v", r, err)
	}
	must(x, clusterstate.TypeGuestHA, "h-4", haapi.ActorHA, off)
	if _, err := write(x, clusterstate.TypeGuestHA, "h-5", "user:andy", on); opCode(err) != haapi.CodeVoters {
		t.Fatalf("on with two voters: %v", err)
	}
	if g, _ := l.svc.machine.GuestSettings(guestID1); g.HighlyAvailable() {
		t.Fatal("the refused entry was written")
	}
}
