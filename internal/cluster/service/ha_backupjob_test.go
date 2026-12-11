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

// V2 (step 9a-3c, D4, D5): ha-write of guest.backup_job below level 2 is
// refused with level; at level 2 a member's write reaches the leader
// through the peer operation with the calling key's node as origin, so a
// member writing a job for another member's guest is refused not_owner;
// Skep's own actors and an unknown field are refused; ha-read's index
// moves at the job's change and the guest carries it.
func TestHABackupJobWrite(t *testing.T) {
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
	add := guestReq(clusterstate.TypeGuestAdd, "bj-add", `{"id":"`+guestID1+`","kind":"container","name":"web1","task_id":""}`)
	if _, err := x.svc.GuestsWrite(ctx, add); err != nil {
		t.Fatalf("add: %v", err)
	}
	job := `{"guest_id":"` + guestID1 + `","enabled":true,"keep":7}`
	oe := opError(t, ignoreRes(x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestBackupJob, "j-0", "user:andy", job))), haapi.CodeLevel)
	if oe.HTTPStatus != 409 {
		t.Fatalf("below level 2: %+v", oe)
	}
	h.eventually("level 2", 30*time.Second, func() bool {
		_, err := l.svc.RaiseFeatureLevel(ctx, 2, "root", "")
		return err == nil
	})
	for _, n := range nodes {
		h.eventually(n.name+" at level 2", 20*time.Second, func() bool { return levelOf(n) == 2 })
	}
	before, err := x.svc.HARead(ctx, 0, 0)
	if err != nil || !before.Current || len(before.Guests) != 1 || before.Guests[0].BackupJob != nil {
		t.Fatalf("read before: %+v %v", before, err)
	}
	// Refused before anything is built: Skep's own actors, an unknown field.
	for _, actor := range []string{"skep:backup", haapi.ActorReplication, "system"} {
		if _, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestBackupJob, "j-a", actor, job)); opCode(err) != raftnet.CodeInvalidRequest {
			t.Fatalf("actor %s: %v", actor, err)
		}
	}
	extra := `{"guest_id":"` + guestID1 + `","enabled":true,"keep":7,"node":"` + x.id + `"}`
	if _, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestBackupJob, "j-b", "user:andy", extra)); opCode(err) != raftnet.CodeInvalidRequest {
		t.Fatalf("an unknown field: %v", err)
	}
	// The owner (a follower) writes it through the peer operation.
	res, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestBackupJob, "j-1", "user:andy", job))
	if err != nil || res.Outcome != haapi.WriteApplied || res.Index == 0 {
		t.Fatalf("the job through the follower: %+v %v", res, err)
	}
	h.eventually("the job on the owner", 10*time.Second, func() bool {
		a, err := x.svc.HARead(ctx, 0, 0)
		return err == nil && a.Index != before.Index && len(a.Guests) == 1 && a.Guests[0].BackupJob != nil && a.Guests[0].BackupJob.Keep == 7
	})
	same, err := x.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestBackupJob, "j-2", "user:andy", job))
	if err != nil || same.Outcome != haapi.WriteUnchanged {
		t.Fatalf("the same job: %+v %v", same, err)
	}
	// The leader and a third member are not the owner: the origin is their
	// own node, whatever the body says.
	if _, err := l.svc.HAWrite(ctx, haReq(clusterstate.TypeGuestBackupJob, "j-3", "user:andy", job)); opCode(err) != clusterstate.CodeNotOwner {
		t.Fatalf("the leader's write for the follower's guest: %v", err)
	}
	body, _ := json.Marshal(haReq(clusterstate.TypeGuestBackupJob, "j-4", "user:andy", `{"guest_id":"`+guestID1+`","enabled":false,"keep":0}`))
	if _, err := l.svc.handleHAWrite(raftnet.Peer{NodeID: third.id}, body); peerCode(err) != clusterstate.CodeNotOwner {
		t.Fatalf("a third member's passed write: %v", err)
	}
	// Off, through the peer operation as the owner's key.
	if _, err := l.svc.handleHAWrite(raftnet.Peer{NodeID: x.id}, body); err != nil {
		t.Fatalf("off as the owner: %v", err)
	}
	h.eventually("the job off on the owner", 10*time.Second, func() bool {
		a, err := x.svc.HARead(ctx, 0, 0)
		return err == nil && len(a.Guests) == 1 && a.Guests[0].BackupJob == nil
	})
}
