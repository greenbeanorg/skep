package service

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/memberapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
	"github.com/greenbeanorg/skep/internal/ids"
)

// typeLevel2 exists only in tests (step 8g-1, D20): the entry type of a
// test-only feature level 2.
const typeLevel2 = "test.level2"

// withTestLevel2 gives every machine started until the test ends a level
// table with a level 2 that adds typeLevel2 (the harness makes a machine
// at each start). Call it before newHarness, so that the nodes stop first.
// It returns a function that starts a node with this build's own table
// (level 1 only): a node of an older build.
func withTestLevel2(t *testing.T, h func() *harness) func(n *tnode) {
	t.Helper()
	shipped := clusterstate.Levels
	two := maps.Clone(clusterstate.Supported)
	two[typeLevel2] = 1
	clusterstate.Levels = []map[string]int{clusterstate.Supported, two}
	t.Cleanup(func() { clusterstate.Levels = shipped })
	return func(n *tnode) {
		level2 := clusterstate.Levels
		clusterstate.Levels = shipped
		defer func() { clusterstate.Levels = level2 }()
		h().start(n)
	}
}

func level2Entry(t *testing.T, op, origin string) clusterstate.Entry {
	t.Helper()
	return clusterstate.Entry{Type: typeLevel2, Version: 1, OpID: op, Actor: "root", Origin: origin, Data: json.RawMessage(`{}`)}
}

func levelOf(n *tnode) int { return n.svc.machine.View().FeatureLevel }

func setFeatures(n *tnode, f func() (int, bool)) {
	n.svc.mu.Lock()
	n.svc.featuresAnswer = f
	n.svc.mu.Unlock()
}

// D3, D4, D7, D8, D12, D20 (step 8g-1) on three nodes whose build has the
// test's level 2: a raise to the current level writes nothing; the level-2
// type is refused by the store before the raise; a raise to 2 is refused
// while a member's build says 1, answers forbidden, or is stopped; then it
// is accepted, audited on every node, and the type is written; the raise's
// other refusals; a join at level 2 is refused, nothing written and no
// features call made.
func TestFeatureLevelRaise(t *testing.T) {
	var h *harness
	withTestLevel2(t, func() *harness { return h })
	h = newHarness(t)
	nodes := h.cluster("smith", "langrishe", "star")
	h.eventually("three voters", 60*time.Second, func() bool { return len(voters(nodes[0])) == 3 })
	leader := h.leader()
	var member, third *tnode
	for _, n := range nodes {
		switch {
		case n == leader:
		case member == nil:
			member = n
		default:
			third = n
		}
	}
	ctx := context.Background()
	commit := func() uint64 { return leader.st.Stats().CommitIndex }

	// A raise to the current level writes nothing.
	before := commit()
	var res memberapi.FeatureLevelResult
	var err error
	h.eventually("a raise to 1 answered", 30*time.Second, func() bool {
		res, err = member.svc.RaiseFeatureLevel(ctx, 1, "root", "")
		return err == nil
	})
	if res.Outcome != memberapi.FeatureLevelUnchanged || res.Before != 1 || res.After != 1 || res.Index != 0 || res.OpID != "" || commit() != before {
		t.Fatalf("raise to 1: %+v (commit %d, then %d)", res, before, commit())
	}
	// V1: every write passes the store's check; the level-2 type is
	// refused before the raise, nothing written.
	_, err = leader.st.Apply(level2Entry(t, "t2-1", leader.id))
	if !errors.Is(err, clusterstate.ErrRefused) || clusterstate.RefusalCode(err) != clusterstate.CodeInvalid ||
		!strings.Contains(err.Error(), "feature level 1 does not allow test.level2 version 1; raise it first") || commit() != before {
		t.Fatalf("the level-2 type before the raise: %v", err)
	}

	// Refused while a member's build supports up to 1, answers as a build
	// before this step, or does not answer; through a follower and on the
	// leader; nothing written.
	for _, c := range []struct {
		hook func() (int, bool)
		want string
	}{
		{func() (int, bool) { return 1, false }, "its build supports up to 1"},
		{func() (int, bool) { return 0, true }, "does not know feature levels: upgrade it"},
	} {
		setFeatures(third, c.hook)
		for _, on := range []*tnode{member, leader} {
			_, err := on.svc.RaiseFeatureLevel(ctx, 2, "user:andy", "req-1")
			oe := opError(t, err, "unavailable")
			if oe.HTTPStatus != 503 || !strings.Contains(oe.Message, third.name+" ("+third.id+"): "+c.want) || !strings.Contains(oe.Message, "nothing was written") {
				t.Fatalf("%s: %q", on.name, oe.Message)
			}
		}
	}
	setFeatures(third, nil)
	h.stop(third)
	_, err = member.svc.RaiseFeatureLevel(ctx, 2, "root", "")
	if oe := opError(t, err, "unavailable"); !strings.Contains(oe.Message, third.name+" ("+third.id+"): did not answer") {
		t.Fatalf("stopped: %q", oe.Message)
	}
	if commit() != before || levelOf(leader) != 1 {
		t.Fatal("a refused raise was written")
	}
	h.start(third)
	h.eventually(third.name+" back", 60*time.Second, func() bool { return third.st.Stats().LeaderID != "" })

	// Accepted through a follower once every member says 2.
	h.eventually("the raise accepted", 30*time.Second, func() bool {
		res, err = member.svc.RaiseFeatureLevel(ctx, 2, "user:andy", "req-2")
		return err == nil
	})
	if res.Outcome != memberapi.FeatureLevelApplied || res.Before != 1 || res.After != 2 || res.Index == 0 || res.ClusterID == "" ||
		!strings.HasPrefix(res.OpID, "featurelevel:2:") {
		t.Fatalf("%+v", res)
	}
	for _, n := range nodes {
		h.eventually(n.name+" at level 2", 20*time.Second, func() bool { return levelOf(n) == 2 })
		var found int
		for _, r := range liveRecords(t, n) {
			if r.Kind == audit.KindEntry && r.EntryType == clusterstate.TypeClusterFeatureLevel && r.FeatureLevel == 2 && r.Outcome == audit.OutcomeApplied &&
				r.Actor == "user:andy" && r.RequestID == "req-2" && r.Origin == member.id && r.OpID == res.OpID && r.EntryTime > 0 {
				found++
			}
		}
		if found != 1 {
			t.Fatalf("%s: %d feature level records", n.name, found)
		}
	}
	// The same level again writes nothing; lower and above the leader's
	// build are refused, nothing written.
	before = commit()
	if r, err := leader.svc.RaiseFeatureLevel(ctx, 2, "root", ""); err != nil || r.Outcome != memberapi.FeatureLevelUnchanged || r.Index != 0 {
		t.Fatalf("again: %+v %v", r, err)
	}
	for n, want := range map[int]string{1: "feature levels only go up: this cluster is at level 2, not lowered to 1",
		3: "the leader's build supports feature levels up to 2; the cluster cannot be raised to 3"} {
		_, err := member.svc.RaiseFeatureLevel(ctx, n, "root", "")
		if oe := opError(t, err, clusterstate.CodeInvalid); oe.HTTPStatus != 409 || !strings.Contains(oe.Message, want) {
			t.Fatalf("%d: %+v", n, oe)
		}
	}
	// Requests that are not valid, before anything is computed.
	for _, c := range []struct {
		level            int
		actor, requestID string
	}{{0, "root", ""}, {2, "root", "req-3"}, {2, "user:andy", ""}, {2, "andy", "req-3"}} {
		_, err := member.svc.RaiseFeatureLevel(ctx, c.level, c.actor, c.requestID)
		if oe := opError(t, err, "invalid_request"); oe.HTTPStatus != 400 {
			t.Fatalf("%+v: %+v", c, oe)
		}
	}
	for _, body := range []string{
		`{"level":2,"actor":"root","request_id":"","op_id":"featurelevel:3:0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"}`,
		`{"level":2,"actor":"root","request_id":"","op_id":"featurelevel:2:0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11","node_id":"x"}`,
	} {
		if _, err := leader.svc.handleFeatureLevel(ctx, raftnet.Peer{NodeID: member.id}, []byte(body)); err == nil || err.(*raftnet.PeerError).Code != raftnet.CodeInvalidRequest {
			t.Fatalf("%s: %v", body, err)
		}
	}
	if _, err := member.svc.handleFeatureLevel(ctx, raftnet.Peer{NodeID: third.id},
		[]byte(`{"level":2,"actor":"root","request_id":"","op_id":"featurelevel:2:0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"}`)); err == nil ||
		err.(*raftnet.PeerError).Code != raftnet.CodeNotLeader {
		t.Fatalf("a follower: %v", err)
	}
	if commit() != before {
		t.Fatal("a refused raise was written")
	}
	// After the raise the level-2 type is written.
	if _, err := leader.st.Apply(level2Entry(t, "t2-2", leader.id)); err != nil {
		t.Fatalf("the level-2 type after the raise: %v", err)
	}
	// D10: the levels, every member's asked live.
	fa, err := member.svc.Features(ctx)
	if err != nil || fa.FeatureLevel != 2 || fa.MaxFeatureLevel != 2 || len(fa.Members) != 3 || !strings.HasPrefix(fa.RaiseToMax, "unchanged") {
		t.Fatalf("features: %+v %v", fa, err)
	}
	for _, m := range fa.Members {
		if m.MaxFeatureLevel != 2 || m.Note != "" {
			t.Fatalf("features: %+v", m)
		}
	}
	if st := member.svc.Status(ctx); st.FeatureLevel != 2 || st.MaxFeatureLevel != 2 {
		t.Fatalf("status: %d %d", st.FeatureLevel, st.MaxFeatureLevel)
	}

	// D12 (as amended): a join into a cluster at level 2 is refused,
	// nothing is written and the joining host is asked nothing.
	joiner := h.node("blazanov")
	h.start(joiner)
	var calls atomic.Int32
	setFeatures(joiner, func() (int, bool) { calls.Add(1); return 2, false })
	h.admit(leader, joiner)
	before = commit()
	op, _ := ids.NewUUID()
	_, err = leader.svc.handleJoin(raftnet.Peer{NodeID: joiner.id, Pin: joiner.key.Pin()}, JoinRequest{OpID: op})
	var pe *raftnet.PeerError
	if !errors.As(err, &pe) || pe.Code != raftnet.CodeRefused || !strings.Contains(pe.Message, "this cluster is at feature level 2") ||
		!strings.Contains(pe.Message, "nothing was written") || commit() != before || calls.Load() != 0 || stateOf(leader, joiner.id) != "" {
		t.Fatalf("join at level 2: %v (commit %d, then %d; %d calls)", err, before, commit(), calls.Load())
	}
}

// D3, D20: a node whose build's highest level is 1 stops at a raise to 2
// and says so in health (its features answer is made to say 2, as a node
// that lies would); the others go on at level 2.
func TestOldBuildStallsAtARaise(t *testing.T) {
	var h *harness
	startOld := withTestLevel2(t, func() *harness { return h })
	h = newHarness(t)
	nodes := h.cluster("smith", "langrishe", "star")
	h.eventually("three voters", 60*time.Second, func() bool { return len(voters(nodes[0])) == 3 })
	leader := h.leader()
	var old *tnode
	for _, n := range nodes {
		if n != leader {
			old = n
		}
	}
	h.stop(old)
	startOld(old)
	if old.svc.machine.MaxFeatureLevel() != 1 || leader.svc.machine.MaxFeatureLevel() != 2 {
		t.Fatal("tables")
	}
	setFeatures(old, func() (int, bool) { return 2, false })
	h.eventually(old.name+" back", 60*time.Second, func() bool { return old.st.Stats().LeaderID != "" })
	ctx := context.Background()
	var res memberapi.FeatureLevelResult
	var err error
	h.eventually("the raise accepted", 30*time.Second, func() bool {
		res, err = leader.svc.RaiseFeatureLevel(ctx, 2, "root", "")
		return err == nil
	})
	if res.Outcome != memberapi.FeatureLevelApplied {
		t.Fatalf("%+v", res)
	}
	h.eventually(old.name+" stopped at the raise", 20*time.Second, func() bool {
		v := old.svc.machine.View()
		return v.Stalled != nil && v.Stalled.Index == res.Index
	})
	hl := old.svc.Health(ctx)
	c := hl.Checks["state_machine"]
	if hl.Status == "ok" || !strings.Contains(c.Error, "the cluster's feature level becomes 2; this build supports feature levels up to 1") {
		t.Fatalf("health %+v", hl)
	}
	for _, n := range nodes {
		if n != old {
			h.eventually(n.name+" at level 2", 20*time.Second, func() bool { return levelOf(n) == 2 })
		}
	}
}

// D12: at level 1 a join is as on main: the joining host is asked nothing.
func TestJoinAtLevelOneAsksNothing(t *testing.T) {
	h := newHarness(t)
	nodes := h.cluster("smith", "langrishe")
	h.eventually("two voters", 60*time.Second, func() bool { return len(voters(nodes[0])) == 2 })
	leader := h.leader()
	// The leader's join work stops after join step 1, so that the joining
	// host (which is not really joining) is left alone.
	leader.svc.mu.Lock()
	leader.svc.afterJoinStep = func(int, string) bool { return true }
	leader.svc.mu.Unlock()
	joiner := h.node("star")
	h.start(joiner)
	var calls atomic.Int32
	for _, n := range append(nodes, joiner) {
		setFeatures(n, func() (int, bool) { calls.Add(1); return 1, false })
	}
	h.admit(leader, joiner)
	op, _ := ids.NewUUID()
	ans, err := leader.svc.handleJoin(raftnet.Peer{NodeID: joiner.id, Pin: joiner.key.Pin()}, JoinRequest{OpID: op})
	if err != nil || stateOf(leader, joiner.id) != clusterstate.StateJoining || calls.Load() != 0 {
		t.Fatalf("join at level 1: %+v %v (%d calls)", ans, err, calls.Load())
	}
}
