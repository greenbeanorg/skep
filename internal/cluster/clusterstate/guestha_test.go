package clusterstate

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func guestHA(t *testing.T, op, origin, guest string, on bool) []byte {
	return writtenBy(t, TypeGuestHA, op, origin, GuestHA{GuestID: guest, On: on})
}

// haOn is guest1 of node A, replicated to target, with HA on; index 23 is
// free, and C is a member.
func haOn(t *testing.T, target string) *Machine {
	t.Helper()
	m, _ := levelTwoCluster(t)
	wantApplied(t, m.Apply(19, promotedEntry(t, "prc", nodeC)), false)
	wantApplied(t, m.Apply(20, replication(t, "r1", nodeA, guest1, target, 300)), false)
	wantApplied(t, m.Apply(21, replicaReady(t, "rr1", target, guest1, true, "skep-repl-1")), false)
	wantApplied(t, m.Apply(22, guestHA(t, "h1", nodeA, guest1, true)), false)
	return m
}

// D2: every refusal of guest.ha on, in the order the conditions are met;
// off needs none of them; an equal value is unchanged.
func TestGuestHARules(t *testing.T) {
	m, _ := levelTwoCluster(t)
	const other = "99999999-9999-4999-8999-999999999999"
	on := func(op string) []byte { return guestHA(t, op, nodeA, guest1, true) }
	wantRefused(t, m.Apply(20, guestHA(t, "a0", nodeB, guest1, true)), CodeNotOwner)
	wantRefused(t, m.Apply(20, guestHA(t, "a1", nodeB, guest1, false)), CodeNotOwner)
	wantRefused(t, m.Apply(20, guestHA(t, "a2", nodeA, other, true)), CodeInvalid)
	wantApplied(t, m.Apply(20, guestHA(t, "a3", nodeA, guest1, false)), true)
	wantRefused(t, m.Apply(20, on("a4")), CodeNoReplication)
	wantApplied(t, m.Apply(21, replication(t, "r1", nodeA, guest1, nodeB, 300)), false)
	wantRefused(t, m.Apply(22, on("a5")), CodeReplicaNotReady)
	wantApplied(t, m.Apply(23, replicaReady(t, "rr0", nodeB, guest1, false, "")), false)
	wantRefused(t, m.Apply(24, on("a6")), CodeReplicaNotReady)
	wantApplied(t, m.Apply(25, replicaReady(t, "rr1", nodeB, guest1, true, "s1")), false)
	m.mu.Lock()
	g := m.st.settings[guest1]
	g.ReplicaReady = []ReplicaReady{{Target: nodeB, Ready: true, Base: "s1", MissingBridges: []string{"bridge7"}}}
	m.st.settings[guest1] = g
	m.mu.Unlock()
	wantRefused(t, m.Apply(26, on("a7")), CodeMissingBridges)
	wantApplied(t, m.Apply(27, replicaReady(t, "rr2", nodeB, guest1, true, "s2")), false)
	m.mu.Lock()
	b := m.st.members[nodeB]
	was := b.State
	b.State = StateRemoving
	m.st.members[nodeB] = b
	m.mu.Unlock()
	wantRefused(t, m.Apply(28, on("a8")), CodeTargetNotMember)
	m.mu.Lock()
	b.State = was
	m.st.members[nodeB] = b
	m.mu.Unlock()
	if settingsOf(m, guest1).HA != nil {
		t.Fatal("a refused entry turned HA on")
	}
	wantApplied(t, m.Apply(29, on("a9")), false)
	if g := settingsOf(m, guest1); !g.HighlyAvailable() || g.Replication == nil || len(g.ReplicaReady) != 1 {
		t.Fatalf("after on: %+v", g)
	}
	wantApplied(t, m.Apply(30, on("a10")), true)
	wantApplied(t, m.Apply(31, guestHA(t, "a11", nodeA, guest1, false)), false)
	if g := settingsOf(m, guest1); g.HA != nil || g.Replication == nil {
		t.Fatalf("after off: %+v", g)
	}
}

// D1: the entry is level 2's, version 1; below it, it is refused.
func TestGuestHABeforeTheRaise(t *testing.T) {
	m := threeMembers(t)
	m.Apply(11, add(t, "g1", guest1, KindContainer, "web1", nodeA))
	if m.MayWrite(TypeGuestHA, 1) || !strings.Contains(m.WriteRefusal(TypeGuestHA, 1).Error(), "raise it first") {
		t.Fatal("guest.ha allowed at level 1")
	}
	wantRefused(t, m.Apply(12, guestHA(t, "h1", nodeA, guest1, false)), CodeInvalid)
	if _, ok := Levels[0][TypeGuestHA]; ok || Levels[1][TypeGuestHA] != 1 || Supported[TypeGuestHA] != 1 {
		t.Fatal("guest.ha is not level 2's version 1")
	}
}

// D3: with HA on, replication off and another target are refused; another
// interval is not; both are allowed when the target is no member any more
// or no replication is set.
func TestReplicationWhileHAIsOn(t *testing.T) {
	m := haOn(t, nodeC)
	before := settingsOf(m, guest1)
	wantRefused(t, m.Apply(24, replication(t, "r2", nodeA, guest1, "", 0)), CodeHAOn)
	wantRefused(t, m.Apply(25, replication(t, "r3", nodeA, guest1, nodeB, 300)), CodeHAOn)
	if !reflect.DeepEqual(before, settingsOf(m, guest1)) {
		t.Fatalf("a refusal changed the settings: %+v", settingsOf(m, guest1))
	}
	wantApplied(t, m.Apply(26, replication(t, "r4", nodeA, guest1, nodeC, 600)), false)
	if g := settingsOf(m, guest1); g.Replication.IntervalS != 600 || !g.HighlyAvailable() || len(g.ReplicaReady) != 1 {
		t.Fatalf("another interval: %+v", g)
	}
	// The target is being removed: another one is allowed.
	wantApplied(t, m.Apply(27, removingEntry(t, "rm1", nodeC)), false)
	wantApplied(t, m.Apply(28, replication(t, "r5", nodeA, guest1, nodeB, 300)), false)
	if g := settingsOf(m, guest1); g.Replication.Target != nodeB || !g.HighlyAvailable() {
		t.Fatalf("another target after the old one left: %+v", g)
	}
}

// D4: HA stays on when the replica is lost and when the target is removed.
func TestHAStaysOn(t *testing.T) {
	m := haOn(t, nodeC)
	wantApplied(t, m.Apply(23, replicaReady(t, "rr2", nodeC, guest1, false, "")), false)
	if !settingsOf(m, guest1).HighlyAvailable() {
		t.Fatal("a replica that is not ready turned HA off")
	}
	wantApplied(t, m.Apply(24, removingEntry(t, "rm1", nodeC)), false)
	wantApplied(t, m.Apply(25, removedEntry(t, "rd1", nodeC)), false)
	g := settingsOf(m, guest1)
	if g.Replication != nil || !g.HighlyAvailable() {
		t.Fatalf("after the target's removal: %+v", g)
	}
	wantApplied(t, m.Apply(26, guestHA(t, "h2", nodeA, guest1, false)), false)
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatal("off left empty settings behind")
	}
}

// D2, D4: guest.ha is refused while the guest moves and until the move is
// completed; the setting travels with the guest.
func TestHATravelsWithAMove(t *testing.T) {
	m := haOn(t, nodeB)
	wantApplied(t, m.Apply(30, moving(t, "s1", nodeA, guest1, move1, nodeB, true)), false)
	wantRefused(t, m.Apply(31, guestHA(t, "h2", nodeA, guest1, false)), CodeMoving)
	wantApplied(t, m.Apply(32, ownerEntry(t, "o1", nodeA, guest1, nodeA, nodeB, move1, "skep-repl-1")), false)
	if !settingsOf(m, guest1).HighlyAvailable() {
		t.Fatal("guest.owner lost HA")
	}
	wantRefused(t, m.Apply(33, guestHA(t, "h3", nodeB, guest1, false)), CodeMoving)
	wantApplied(t, m.Apply(34, activated(t, "a1", nodeB, guest1, move1)), false)
	wantApplied(t, m.Apply(35, movingEnded(t, "c1", nodeB, guest1, move1, MoveCompleted, "")), false)
	wantRefused(t, m.Apply(36, guestHA(t, "h4", nodeA, guest1, false)), CodeNotOwner)
	wantApplied(t, m.Apply(37, guestHA(t, "h5", nodeB, guest1, false)), false)
}

// D1: the setting is in the snapshot, reads back byte for byte, and is not
// written for a guest without it.
func TestHAInTheSnapshot(t *testing.T) {
	m := haOn(t, nodeB)
	snap := mustSnapshot(t, m)
	if bytes.Count(snap, []byte(`"ha":{"on":true}`)) != 1 || !bytes.HasPrefix(snap, []byte(`{"format":10,`)) {
		t.Fatalf("snapshot: %s", snap)
	}
	n := New()
	if err := n.Restore(bytes.NewReader(snap)); err != nil {
		t.Fatal(err)
	}
	if back := mustSnapshot(t, n); !bytes.Equal(back, snap) {
		t.Fatalf("read back:\n%s\n%s", back, snap)
	}
	if v := n.HA(nodeA); v.Epoch != 1 || len(v.Guests) == 0 {
		t.Fatalf("view: %+v", v)
	}
	wantApplied(t, m.Apply(23, guestHA(t, "h2", nodeA, guest1, false)), false)
	if s := mustSnapshot(t, m); bytes.Contains(s, []byte(`"ha":`)) {
		t.Fatalf("off is written: %s", s)
	}
}
