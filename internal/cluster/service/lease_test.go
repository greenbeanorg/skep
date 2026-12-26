package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/lease"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
)

// wire is a node's service as its transport sees it, with the harness's cut
// links and older builds.
type wire struct {
	*Service
	h *harness
}

func (w wire) severed(from string) bool {
	_, a := w.h.cut.Load(from)
	_, b := w.h.cut.Load(w.cfg.NodeID)
	return a || b
}

func (w wire) RaftServer(id string, heartbeat bool) bool {
	return !w.severed(id) && w.Service.RaftServer(id, heartbeat)
}

func (w wire) HandlePeer(ctx context.Context, op string, from raftnet.Peer, body json.RawMessage) (any, error) {
	if w.severed(from.NodeID) {
		return nil, &raftnet.PeerError{Code: raftnet.CodeUnavailable, Message: "cut off (test)"}
	}
	if _, old := w.h.old.Load(w.cfg.NodeID); old && (op == raftnet.OpLeaseRenew || op == raftnet.OpLeaseConfirm) {
		return nil, &raftnet.PeerError{Code: raftnet.CodeForbidden, Message: "an older build (test)"}
	}
	return w.Service.HandlePeer(ctx, op, from, body)
}

// leased is a cluster of three at level 2 in which every node holds a lease.
func leased(t *testing.T) (*harness, []*tnode) {
	t.Helper()
	h := newHarness(t)
	nodes := h.cluster("smith", "langrishe", "star")
	for _, n := range nodes {
		h.eventually(n.name+" says why it has no lease at level 1", 10*time.Second, func() bool {
			l := n.svc.Lease(context.Background())
			return !l.Held && l.Reason == "level" && l.Message != "" && l.RemainingMS == 0
		})
	}
	h.eventually("level 2", 30*time.Second, func() bool {
		_, err := h.leader().svc.RaiseFeatureLevel(context.Background(), 2, "root", "")
		return err == nil
	})
	h.allLeased(10 * time.Second)
	return h, nodes
}

func (h *harness) allLeased(limit time.Duration) {
	h.t.Helper()
	for _, n := range h.running() {
		h.eventually(n.name+" holds a lease", limit, func() bool { return held(n) })
	}
}

func held(n *tnode) bool { return n.svc.Lease(context.Background()).Held }

func confirmed(t *testing.T, n *tnode) (current, conf bool) {
	t.Helper()
	a, err := n.svc.HARead(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return a.Current, a.Confirmed
}

// Every member gets a lease; its answer; a dead voter delays no grant; an
// older leader refuses and older voters confirm nothing.
func TestLeaseInACluster(t *testing.T) {
	h, nodes := leased(t)
	defer h.stopAll()
	ctx := context.Background()
	for _, n := range nodes {
		l := n.svc.Lease(ctx)
		if l.RemainingMS <= 20_000 || l.RemainingMS > 35_000 || l.LengthMS != 35_000 || l.NodeID != n.id || l.FeatureLevel != 2 ||
			l.ClusterID != n.svc.machine.View().ClusterID || l.Reason != "" || l.Message != "" {
			t.Errorf("%s: %+v", n.name, l)
		}
		if st := n.svc.Status(ctx); !st.Lease.Held {
			t.Errorf("%s: the status says %+v", n.name, st.Lease)
		}
		h.eventually(n.name+"'s state is confirmed", 10*time.Second, func() bool { cur, conf := confirmed(t, n); return cur && conf })
	}
	l := h.leader()
	x := follower(h)
	y := follower(h, x)

	// Who gets none: a node that is no member, and one that is unknown.
	for _, id := range []string{"0c0c0c0c-0000-4000-8000-0000000000cc", ""} {
		_, err := l.svc.HandlePeer(ctx, raftnet.OpLeaseRenew, raftnet.Peer{NodeID: id}, json.RawMessage(`{}`))
		if peerCode(err) != raftnet.CodeRefused {
			t.Errorf("a renewal of %q: %v", id, err)
		}
	}
	if _, err := l.svc.HandlePeer(ctx, raftnet.OpLeaseRenew, peerOf(x), json.RawMessage(`{"node_id":"`+y.id+`"}`)); peerCode(err) != raftnet.CodeInvalidRequest {
		t.Errorf("a renewal that names a node: %v", err)
	}
	if _, err := x.svc.HandlePeer(ctx, raftnet.OpLeaseRenew, peerOf(y), json.RawMessage(`{}`)); peerCode(err) != raftnet.CodeNotLeader {
		t.Errorf("a renewal at a follower: %v", err)
	}
	// A voter's answer.
	got, err := x.svc.HandlePeer(ctx, raftnet.OpLeaseConfirm, peerOf(l), json.RawMessage(`{"term":1}`))
	if a, ok := got.(LeaseConfirmAnswer); err != nil || !ok || !a.Leader || a.Term != l.st.Term() {
		t.Errorf("a voter's answer to its leader: %+v %v", got, err)
	}
	got, err = x.svc.HandlePeer(ctx, raftnet.OpLeaseConfirm, peerOf(y), json.RawMessage(`{"term":1}`))
	if a, ok := got.(LeaseConfirmAnswer); err != nil || !ok || a.Leader {
		t.Errorf("a voter's answer to another node: %+v %v", got, err)
	}

	// One dead voter of three delays no grant.
	h.stop(y)
	for range 4 {
		began := time.Now()
		if _, err := l.svc.grantLease(ctx, l.svc.leaseClock(), x.id); err != nil {
			t.Fatalf("with a dead voter: %v", err)
		}
		if took := time.Since(began); took > time.Second {
			t.Errorf("a grant with a dead voter took %v", took)
		}
	}
	// The other voter is of an older build: no majority, on both.
	h.old.Store(x.id, true)
	if _, err := l.svc.grantLease(ctx, l.svc.leaseClock(), x.id); peerCode(err) != codeNoMajority {
		t.Errorf("with an older voter: %v", err)
	}
	h.old.Delete(x.id)
	// The leader is of an older build: refused.
	h.old.Store(l.id, true)
	var le *lease.Error
	if _, err := (leaseNode{x.svc}).Renew(ctx); !errors.As(err, &le) || le.Reason != lease.Refused {
		t.Errorf("with an older leader: %v", err)
	}
	x.mono.advance(lease.Length)
	h.eventually("the reason is refused", 5*time.Second, func() bool { return x.svc.Lease(ctx).Reason == "refused" })
	h.old.Delete(l.id)
	h.allLeased(5 * time.Second)
}

// A stopped leader's successor grants, in its own term.
func TestLeaseAfterTheLeaderStops(t *testing.T) {
	h, _ := leased(t)
	defer h.stopAll()
	old := h.leader()
	term := old.st.Term()
	h.stop(old)
	for _, n := range h.running() {
		h.eventually(n.name+" holds a lease of the new leader", 20*time.Second, func() bool {
			l, _, why := n.svc.heldLease()
			return why == "" && l.Term > term
		})
	}
	h.start(old)
	if held(old) {
		t.Error("a node that has just started holds a lease")
	}
	h.allLeased(20 * time.Second)
}

// A follower that is cut off keeps its lease to its end and gets no other;
// its state may say current, and is not confirmed. The others go on.
func TestLeaseOfACutOffFollower(t *testing.T) {
	h, _ := leased(t)
	defer h.stopAll()
	x := follower(h)
	h.cut.Store(x.id, true)
	time.Sleep(2 * time.Second) // renewals under way end
	if !held(x) {
		t.Error("the lease ended before its time")
	}
	x.mono.advance(lease.Length)
	if l := x.svc.Lease(context.Background()); l.Held {
		t.Errorf("a cut-off node holds a lease past its end: %+v", l)
	}
	// Something is committed that the node does not know.
	y := follower(h, x)
	if _, err := y.svc.GuestsWrite(context.Background(), guestReq(clusterstate.TypeGuestAdd, "cut-add", `{"id":"`+guestID1+`","kind":"container","name":"web1","task_id":""}`)); err != nil {
		t.Fatal(err)
	}
	cur, conf := confirmed(t, x)
	if !cur {
		t.Log("the cut-off node does not say current")
	}
	if conf {
		t.Error("the state of a cut-off node is confirmed")
	}
	y.mono.advance(lease.RenewEvery)
	h.eventually("the other follower renews", 10*time.Second, func() bool { return y.svc.Lease(context.Background()).RemainingMS > 32_000 })
	h.cut.Delete(x.id)
	h.eventually("a lease and a confirmed state again", 30*time.Second, func() bool { _, conf := confirmed(t, x); return held(x) && conf })
}

// A leader that is cut off grants nothing, not to itself either; the others
// elect a leader and keep their leases.
func TestLeaseOfACutOffLeader(t *testing.T) {
	h, nodes := leased(t)
	defer h.stopAll()
	old := h.leader()
	term := old.st.Term()
	h.cut.Store(old.id, true)
	if _, err := old.svc.grantLease(context.Background(), old.svc.leaseClock(), old.id); err == nil {
		t.Error("a cut-off leader granted itself a lease")
	}
	for _, n := range nodes {
		if n == old {
			continue
		}
		h.eventually(n.name+" holds a lease of the new leader", 20*time.Second, func() bool {
			if !held(n) {
				t.Errorf("%s lost its lease", n.name)
			}
			l, _, _ := n.svc.heldLease()
			return l.Term > term
		})
	}
	old.mono.advance(lease.Length)
	time.Sleep(1500 * time.Millisecond) // a renewal fails meanwhile
	if l := old.svc.Lease(context.Background()); l.Held {
		t.Errorf("the cut-off leader holds a lease past its end: %+v", l)
	}
	h.cut.Delete(old.id)
	h.allLeased(30 * time.Second)
}

// The lease of a removed node is gone at once.
func TestLeaseOfARemovedNode(t *testing.T) {
	h, _ := leased(t)
	defer h.stopAll()
	x := follower(h)
	x.svc.mu.Lock()
	x.svc.removed = &RemovedRecord{ClusterID: "c", How: "test"}
	x.svc.mu.Unlock()
	l := x.svc.Lease(context.Background())
	if l.Held || l.Reason != "removed" || l.ClusterID != "c" {
		t.Errorf("a removed node: %+v", l)
	}
	if _, err := x.svc.HandlePeer(context.Background(), raftnet.OpLeaseConfirm, peerOf(h.leader()), json.RawMessage(`{"term":1}`)); peerCode(err) != raftnet.CodeUnavailable {
		t.Errorf("a removed voter answered: %v", err)
	}
}

// Every reason of the package has its words in the answer.
func TestLeaseReasonsHaveWords(t *testing.T) {
	all := []lease.Reason{lease.Starting, lease.Level, lease.Joining, lease.Removed, lease.NoLeader, lease.NoMajority, lease.Refused}
	for _, r := range all {
		if haapi.LeaseReasons[string(r)] == "" {
			t.Errorf("%s has no words", r)
		}
	}
	if len(all) != len(haapi.LeaseReasons) {
		t.Errorf("%d reasons, %d with words", len(all), len(haapi.LeaseReasons))
	}
}
