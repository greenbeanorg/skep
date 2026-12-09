package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/joincode"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
	"github.com/greenbeanorg/skep/internal/cluster/store"
	"github.com/greenbeanorg/skep/internal/ids"
)

// withoutJoinLevels makes every node of the test answer join-levels as a
// build before step 9a-1 does: the transport refuses an operation its table
// does not have as forbidden. The table is read by every listener, so it is
// changed only while none serves: call it before newHarness, whose cleanup
// stops every node (and so waits for its listener) before this one's runs.
func withoutJoinLevels(t *testing.T) {
	t.Helper()
	shipped := raftnet.Operations
	raftnet.Operations = slices.DeleteFunc(slices.Clone(shipped), func(o raftnet.Operation) bool { return o.Name == raftnet.OpJoinLevels })
	t.Cleanup(func() { raftnet.Operations = shipped })
}

// joinLine reports whether n's log has D6's line for the joining node
// named, with the operation and, for join-levels, the level.
func joinLine(n *tnode, msg, op, name string, level int) bool {
	for _, l := range strings.Split(n.logs.String(), "\n") {
		if !strings.Contains(l, `msg="`+msg+`"`) || !strings.Contains(l, " operation="+op+" ") || !strings.Contains(l, " name="+name) {
			continue
		}
		hasLevel := strings.Contains(l, " max_feature_level=")
		if (level == 0 && !hasLevel) || (level > 0 && strings.Contains(l, " max_feature_level="+strconv.Itoa(level))) {
			return true
		}
	}
	return false
}

func peersOf(adm joincode.Admission, self string) []joincode.Node {
	var out []joincode.Node
	for _, m := range adm.Members {
		if m.NodeID != self {
			out = append(out, m)
		}
	}
	return out
}

// D5, D6, D14 (step 9a-1), ADR 0014 B10 row 1 at level 1: a host of this
// build joins with join-levels and its highest level 2, and the leader
// logs it.
func TestJoinLevelsAtLevelOne(t *testing.T) {
	h := newHarness(t)
	nodes := h.cluster("smith", "langrishe")
	leader := h.leader()
	if !joinLine(leader, "join accepted", raftnet.OpJoinLevels, "langrishe", 2) {
		t.Fatalf("no join-levels line on %s:\n%s", leader.name, leader.logs.String())
	}
	if stateOf(leader, nodes[1].id) != clusterstate.StateMember {
		t.Fatal("langrishe is not a member")
	}
}

// D5, D6, D14 (step 9a-1), ADR 0014 B10 row 3 at level 1: against a leader
// whose build does not know join-levels (forbidden, through the transport's
// table) a host of this build falls back to the join call, which is
// accepted, and says so in the attempts; the leader logs "join".
func TestJoinFallsBackToJoinAtLevelOne(t *testing.T) {
	withoutJoinLevels(t)
	h := newHarness(t)
	h.cluster("smith", "langrishe")
	leader := h.leader()
	star := h.node("star")
	h.start(star)
	out := h.join(star, h.admit(leader, star))
	attempts := strings.Join(out.Attempts, "\n")
	if out.Outcome != JoinAccepted || !strings.Contains(attempts, `the operation "join-levels" is not open to a pending key`) ||
		!strings.Contains(attempts, "; join-levels was refused as forbidden (a build before feature level 2 does not know it, or this key may not call it): the join call is tried") {
		t.Fatalf("fallback: %+v", out)
	}
	// Step 9a-2b, D20: the fallback is also its own line on an accepted
	// join.
	if len(out.Fallback) != 1 || !strings.HasSuffix(out.Fallback[0], "): "+fallbackText) {
		t.Fatalf("fallback lines: %q", out.Fallback)
	}
	if !strings.Contains(star.logs.String(), fallbackText) {
		t.Fatalf("the fallback is not logged:\n%s", star.logs.String())
	}
	h.joined(star, 60*time.Second)
	if l := h.leader(); !joinLine(l, "join accepted", raftnet.OpJoin, "star", 0) {
		t.Fatalf("no join line on %s:\n%s", l.name, l.logs.String())
	}
}

// D5, D6, D14 (step 9a-1), ADR 0014 B10 rows 2 and 5 at level 2: the old
// join call is refused; join-levels below the cluster's level is refused,
// over the transport, and the fallback is not taken on that refusal;
// nothing is written by either; join-levels at 2 joins.
func TestJoinLevelsAtLevelTwo(t *testing.T) {
	h := newHarness(t)
	h.cluster("smith", "langrishe")
	leader := h.leader()
	ctx := context.Background()
	h.eventually("raised to 2", 30*time.Second, func() bool {
		_, err := leader.svc.RaiseFeatureLevel(ctx, 2, "root", "")
		return err == nil
	})
	star := h.node("star")
	h.start(star)
	adm := h.admit(leader, star)
	commit := leader.st.Stats().CommitIndex
	from := raftnet.Peer{NodeID: star.id, Pin: star.key.Pin()}
	op, _ := ids.NewUUID()
	_, err := leader.svc.handleJoin(from, JoinRequest{OpID: op}, raftnet.OpJoin, 0)
	var pe *raftnet.PeerError
	if !errors.As(err, &pe) || pe.Code != raftnet.CodeRefused ||
		pe.Message != "this cluster is at feature level 2; a host must run 0.3 or later to join it: upgrade it; nothing was written" {
		t.Fatalf("old join at level 2: %v", err)
	}
	if !joinLine(leader, "join refused", raftnet.OpJoin, "star", 0) {
		t.Fatalf("no refusal line:\n%s", leader.logs.String())
	}
	caller := raftnet.Caller{NodeID: star.id, Certificate: star.key.Certificate}
	res := JoinCall(ctx, caller, peersOf(adm, star.id), adm.ClusterID, op, nil, 1, 1, 0, nil)
	want := "this host's build knows feature levels up to 1; the cluster is at 2: upgrade it; nothing was written"
	if res.Result != JoinRefused || !strings.HasSuffix(res.Message, want) || strings.Contains(strings.Join(res.Attempts, "\n"), "the join call is tried") {
		t.Fatalf("join-levels at 1: %+v", res)
	}
	if !joinLine(leader, "join refused", raftnet.OpJoinLevels, "star", 1) {
		t.Fatalf("no join-levels refusal line:\n%s", leader.logs.String())
	}
	if leader.st.Stats().CommitIndex != commit || stateOf(leader, star.id) != "" {
		t.Fatal("a refused join wrote something")
	}
	if out := h.join(star, adm); out.Outcome != JoinAccepted {
		t.Fatalf("join-levels at 2: %+v", out)
	}
	h.joined(star, 60*time.Second)
	if l := h.leader(); !joinLine(l, "join accepted", raftnet.OpJoinLevels, "star", 2) {
		t.Fatalf("no join-levels line on %s", l.name)
	}
}

// D5: the fallback to the join call is taken on forbidden only.
func TestFallBackToJoinOnForbiddenOnly(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&raftnet.PeerError{Code: raftnet.CodeForbidden, Message: `the operation "join-levels" is not open to a pending key`}, true},
		{&raftnet.PeerError{Code: raftnet.CodeRefused}, false},
		{&raftnet.PeerError{Code: raftnet.CodeUnavailable}, false},
		{&raftnet.PeerError{Code: raftnet.CodeInvalidRequest}, false},
		{&raftnet.PeerError{Code: raftnet.CodeNotLeader}, false},
		{&raftnet.PeerError{Code: raftnet.CodeOutcomeUnknown}, false},
		{&raftnet.OutcomeUnknownError{Err: errors.New("eof")}, false},
		{&raftnet.HandshakeError{Address: "x", Err: errors.New("refused")}, false},
		{nil, false},
	} {
		if got := fallBackToJoin(c.err); got != c.want {
			t.Errorf("%v: %v", c.err, got)
		}
	}
}

// statsStore answers Stats and LibraryEntriesOnly; upToDate uses nothing
// else.
type statsStore struct {
	Store
	stats store.Stats
}

func (s statsStore) Stats() store.Stats                    { return s.stats }
func (statsStore) LibraryEntriesOnly(from, to uint64) bool { return from == to }

// D8, D14 (step 9a-1), ADR 0014 B14: up_to_date is false while the commit
// index is 0, whatever the applied index (an empty machine or a snapshot's)
// and with a leader known; true once a commit index is known and applied.
func TestUpToDateNeedsACommitIndex(t *testing.T) {
	for _, c := range []struct {
		name    string
		stats   store.Stats
		applied uint64
		stalled bool
		want    bool
	}{
		{"restart, empty, leader known", store.Stats{State: "follower", LeaderID: "x"}, 0, false, false},
		{"restart with a snapshot, leader known", store.Stats{State: "follower", LeaderID: "x", AppliedIndex: 40}, 40, false, false},
		{"commit index known, applied", store.Stats{State: "follower", LeaderID: "x", CommitIndex: 41, AppliedIndex: 41}, 41, false, true},
		{"commit index known, behind", store.Stats{State: "follower", LeaderID: "x", CommitIndex: 41, AppliedIndex: 40}, 40, false, false},
		{"leader after its barrier", store.Stats{State: "leader", LeaderID: "me", CommitIndex: 3, AppliedIndex: 3}, 3, false, true},
		{"stalled", store.Stats{State: "follower", LeaderID: "x", CommitIndex: 41, AppliedIndex: 41}, 41, true, false},
	} {
		view := clusterstate.View{AppliedIndex: c.applied}
		if c.stalled {
			view.Stalled = &clusterstate.Stall{Index: 41}
		}
		if got := upToDate(statsStore{stats: c.stats}, view); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// D8, D14: in process. A cluster of one reads up to date as soon as it
// leads; a follower restarted with an empty state machine, and one
// restarted with a Raft snapshot, never read up to date while the commit
// index is 0 (sampled from the start), and do once it is known.
func TestUpToDateAfterARestart(t *testing.T) {
	h := newHarness(t)
	nodes := h.cluster("smith", "langrishe", "star")
	ctx := context.Background()
	if st := nodes[0].svc.Status(ctx); !st.StateMachine.UpToDate || st.Raft.CommitIndex == 0 {
		t.Fatalf("the cluster's first node: %+v", st.Raft)
	}
	alone := h.node("blazanov")
	h.start(alone)
	h.eventually("a cluster of one up to date", 20*time.Second, func() bool {
		st := alone.svc.Status(ctx)
		return st.Raft.State == "leader" && st.StateMachine.UpToDate
	})
	h.eventually("three voters", 60*time.Second, func() bool { return len(voters(nodes[0])) == 3 })
	for _, snapshot := range []bool{false, true} {
		leader := h.leader()
		var f *tnode
		for _, n := range nodes {
			if n != leader {
				f = n
			}
		}
		if snapshot {
			if err := f.st.Snapshot(); err != nil {
				t.Fatal(err)
			}
		}
		h.stop(f)
		h.start(f)
		sawZero := false
		h.eventually(f.name+" up to date again", 30*time.Second, func() bool {
			st := f.svc.Status(ctx)
			if st.Raft.CommitIndex == 0 {
				sawZero = true
				if st.StateMachine.UpToDate {
					t.Fatalf("%s (snapshot %v): up to date with commit index 0: %+v", f.name, snapshot, st.Raft)
				}
			}
			return st.StateMachine.UpToDate
		})
		t.Logf("snapshot %v: a sample with commit index 0 seen: %v", snapshot, sawZero)
	}
}
