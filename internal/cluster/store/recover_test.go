package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/hashicorp/raft"
	raftboltdb "github.com/hashicorp/raft-boltdb/v2"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
)

// Step 8g-2, D20 and fact 4: a store of one file snapshot at index I, term
// 1, this node alone, an empty log and no stored term: NewRaft starts from
// the snapshot and the single voter elects itself; the first entry is at
// I+1 and nothing at or below I is written.
func TestRestoreNewStoreElectsItself(t *testing.T) {
	src, n := newCluster(t, "127.0.0.1:8444")
	for i := 0; i < 3; i++ {
		e, _ := clusterstate.NewEntry(clusterstate.TypeMemberAddress, "addr-"+string(rune('a'+i)), clusterstate.ActorSystem, nodeA,
			clusterstate.MemberAddress{NodeID: nodeA, Address: "127.0.0.1:8444"})
		if _, err := n.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
	state, err := n.Machine().Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	applied, _ := n.Machine().AppliedIndex()
	n.Close()
	_ = src
	dir := filepath.Join(t.TempDir(), "state.restore")
	if err := WriteRestored(dir, nodeA, "127.0.0.1:8444", applied, state); err != nil {
		t.Fatal(err)
	}
	if err := WriteRestored(dir, nodeA, "127.0.0.1:8444", applied, state); err == nil {
		t.Fatal("WriteRestored over an existing directory")
	}
	m, servers, pos, err := ReadRecover(dir, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	if v := m.View(); v.AppliedIndex != applied || v.ClusterID != testCluster || pos != (Position{Term: 1, Index: applied}) ||
		len(servers) != 1 || servers[0].Address != "127.0.0.1:8444" || !servers[0].Voter {
		t.Fatalf("read: %+v %+v %+v", m.View(), servers, pos)
	}
	r := openLeader(t, dir)
	defer r.Close()
	// The leader state is visible before the term's first (no-op) entry
	// is stored (raft v1.8.0: setState(Leader), then runLeader dispatches
	// it): wait for the entry, then check where it went.
	for deadline := time.Now().Add(10 * time.Second); r.Stats().LastIndex <= applied && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if st := r.Stats(); st.Term != 1 || st.LastIndex != applied+1 {
		t.Fatalf("after the election: %+v (applied %d)", st, applied)
	}
	e, _ := clusterstate.NewEntry(clusterstate.TypeMemberAddress, "addr-a", clusterstate.ActorSystem, nodeA,
		clusterstate.MemberAddress{NodeID: nodeA, Address: "127.0.0.1:8444"})
	if res, err := r.Apply(e); err != nil || !res.Duplicate || res.Index <= applied+1 {
		t.Fatalf("an operation ID from before: %+v %v", res, err)
	}
}

// Step 8g-2, D2 and D4: the position is the last stored entry's term and
// index, committed or not, and the recover read replays it; one more
// stored entry moves the position.
func TestRecoverReadPosition(t *testing.T) {
	dir, n := newCluster(t, "")
	n.Close()
	m1, _, p1, err := ReadRecover(dir, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	before := treeContent(t, dir)
	// One more entry, stored and never committed by any Raft node.
	bolt, err := raftboltdb.NewBoltStore(filepath.Join(dir, DBFile))
	if err != nil {
		t.Fatal(err)
	}
	e, _ := clusterstate.NewEntry(clusterstate.TypeMemberAddress, "stored-only", clusterstate.ActorSystem, nodeA,
		clusterstate.MemberAddress{NodeID: nodeA, Address: ""})
	raw, _ := e.Encode()
	if err := bolt.StoreLog(&raft.Log{Index: p1.Index + 1, Term: p1.Term, Type: raft.LogCommand, Data: raw}); err != nil {
		t.Fatal(err)
	}
	bolt.Close()
	m2, _, p2, err := ReadRecover(dir, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	if p2 != (Position{Term: p1.Term, Index: p1.Index + 1}) {
		t.Fatalf("positions %+v then %+v", p1, p2)
	}
	if _, ok := m1.OpIndex("stored-only"); ok {
		t.Fatal("the first read saw the entry")
	}
	if _, ok := m2.OpIndex("stored-only"); !ok {
		t.Fatal("the read does not replay a stored entry")
	}
	if after := treeContent(t, dir); len(after) != len(before) {
		t.Fatalf("the read changed the files: %v %v", before, after)
	}
}
