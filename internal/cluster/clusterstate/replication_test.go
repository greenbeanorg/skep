package clusterstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// writtenBy is an entry of a level-2 type written by the node origin.
func writtenBy(t *testing.T, typ, op, origin string, data any) []byte {
	t.Helper()
	e, err := NewEntry(typ, op, "user:andy", origin, data)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func replication(t *testing.T, op, origin, guest, target string, interval int64) []byte {
	return writtenBy(t, TypeGuestReplication, op, origin, GuestReplication{GuestID: guest, Target: target, IntervalS: interval})
}

func replicaReady(t *testing.T, op, origin, guest string, ready bool, base string, bridges ...string) []byte {
	return writtenBy(t, TypeGuestReplicaReady, op, origin, GuestReplicaReady{GuestID: guest, Target: origin, Ready: ready, Base: base, MissingBridges: bridges})
}

// levelTwoCluster is smith (A) and langrishe (B) members, star (C)
// joining, guest1 owned by A and guest2 by B, raised to level 2; the next
// index is 20.
func levelTwoCluster(t *testing.T) (*Machine, *levelAudit) {
	t.Helper()
	m := threeMembers(t)
	rec := &levelAudit{}
	m.SetAuditWriter(rec)
	for i, raw := range [][]byte{
		add(t, "g1", guest1, KindContainer, "web1", nodeA),
		add(t, "g2", guest2, KindVM, "db1", nodeB),
		levelEntry(t, "fl-2", 2),
	} {
		if r := m.Apply(uint64(11+i), raw); r.Err != nil {
			t.Fatal(r.Err)
		}
	}
	return m, rec
}

func settingsOf(m *Machine, guest string) GuestSettings {
	g, _ := m.GuestSettings(guest)
	return g
}

// D1, D14: before the raise both new types are refused by MayWrite and at
// apply; level 2's table is level 1 plus exactly the two types.
func TestLevelTwoTypesBeforeTheRaise(t *testing.T) {
	m := threeMembers(t)
	m.Apply(11, add(t, "g1", guest1, KindContainer, "web1", nodeA))
	for _, typ := range []string{TypeGuestReplication, TypeGuestReplicaReady} {
		if m.MayWrite(typ, 1) || !strings.Contains(m.WriteRefusal(typ, 1).Error(), "feature level 1 does not allow "+typ+" version 1; raise it first") {
			t.Fatalf("%s allowed at level 1", typ)
		}
		if Levels[1][typ] != 1 || Supported[typ] != 1 {
			t.Fatalf("%s is not level 2's version 1", typ)
		}
		if _, ok := Levels[0][typ]; ok {
			t.Fatalf("level 1 holds %s", typ)
		}
	}
	wantRefused(t, m.Apply(12, replication(t, "r1", nodeA, guest1, nodeB, 300)), CodeInvalid)
	wantRefused(t, m.Apply(13, replicaReady(t, "rr1", nodeB, guest1, true, "s1")), CodeInvalid)
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatal("a setting was stored at level 1")
	}
	if len(Levels[1]) != len(Levels[0])+3 {
		t.Fatalf("level 2 has %d types, level 1 %d", len(Levels[1]), len(Levels[0]))
	}
	for typ, v := range Levels[0] {
		if Levels[1][typ] != v {
			t.Fatalf("level 2 changes %s", typ)
		}
	}
}

// D1, D14, B9: guest.replication's rules, each refusal, and what a change
// of target does to replica_ready.
func TestGuestReplicationRules(t *testing.T) {
	m, rec := levelTwoCluster(t)
	unknown := "a1b2c3d4-0000-4000-8000-0000000000ff"
	for i, c := range []struct {
		raw  []byte
		code string
		text string
	}{
		{replication(t, "x1", nodeA, unknown, nodeB, 300), CodeInvalid, "does not exist"},
		{replication(t, "x2", nodeB, guest1, nodeB, 300), CodeNotOwner, "belongs to node smith"},
		{replication(t, "x3", nodeA, guest1, nodeA, 300), CodeInvalid, "another member than the guest's owner"},
		{replication(t, "x4", nodeA, guest1, unknown, 300), CodeInvalid, "not a member in state member"},
		{replication(t, "x5", nodeA, guest1, nodeC, 300), CodeInvalid, "not a member in state member"},
		{replication(t, "x6", nodeA, guest1, nodeB, 59), CodeInvalid, "at least 60 seconds"},
		{replication(t, "x7", nodeA, guest1, "", 60), CodeInvalid, "replication off takes no interval"},
	} {
		r := m.Apply(uint64(20+i), c.raw)
		wantRefused(t, r, c.code)
		if !strings.Contains(r.Err.Error(), c.text) || rec.last().Outcome != "refused" {
			t.Fatalf("case %d: %v", i, r.Err)
		}
	}
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatal("a refused entry stored a setting")
	}
	wantApplied(t, m.Apply(30, replication(t, "r1", nodeA, guest1, nodeB, 300)), false)
	if a := rec.last(); a.GuestID != guest1 || a.GuestName != "web1" || a.GuestOwner != nodeA || a.Type != TypeGuestReplication {
		t.Fatalf("audit %+v", a)
	}
	wantApplied(t, m.Apply(31, replication(t, "r2", nodeA, guest1, nodeB, 300)), true)
	wantApplied(t, m.Apply(32, replicaReady(t, "rr1", nodeB, guest1, true, "skep-r1")), false)
	// Another interval keeps the replica ready.
	wantApplied(t, m.Apply(33, replication(t, "r3", nodeA, guest1, nodeB, 600)), false)
	if g := settingsOf(m, guest1); g.Replication.IntervalS != 600 || len(g.ReplicaReady) != 1 || !g.ReplicaReady[0].Ready {
		t.Fatalf("%+v", g)
	}
	// Promote star, then move the target there: B's replica_ready goes.
	wantApplied(t, m.Apply(34, promotedEntry(t, "prc", nodeC)), false)
	wantApplied(t, m.Apply(35, replication(t, "r4", nodeA, guest1, nodeC, 600)), false)
	if g := settingsOf(m, guest1); g.Replication.Target != nodeC || len(g.ReplicaReady) != 0 {
		t.Fatalf("after the target change: %+v", g)
	}
	wantApplied(t, m.Apply(36, replicaReady(t, "rr2", nodeC, guest1, true, "skep-r2")), false)
	// Off: the setting and the target's replica_ready go.
	wantApplied(t, m.Apply(37, replication(t, "r5", nodeA, guest1, "", 0)), false)
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatalf("after off: %+v", settingsOf(m, guest1))
	}
	wantApplied(t, m.Apply(38, replication(t, "r6", nodeA, guest1, "", 0)), true)
	// Data with an unknown field stops the machine, as every type's does.
	r := m.Apply(39, rawEntry(t, TypeGuestReplication, "bad", `{"guest_id":"`+guest1+`","target":"","interval_s":0,"ha":true}`))
	if !errors.Is(r.Err, ErrStalled) {
		t.Fatalf("unknown field: %v", r.Err)
	}
}

// D1, D14, B9: guest.replica_ready's rules and each refusal.
func TestGuestReplicaReadyRules(t *testing.T) {
	m, _ := levelTwoCluster(t)
	wantRefused(t, m.Apply(20, replicaReady(t, "x1", nodeB, guest1, true, "s1")), CodeInvalid) // no replication
	wantApplied(t, m.Apply(21, replication(t, "r1", nodeA, guest1, nodeB, 300)), false)
	many := make([]string, 65)
	for i := range many {
		many[i] = "bridge" + itoa(i)
	}
	for i, raw := range [][]byte{
		replicaReady(t, "x2", nodeA, guest1, true, "s1"), // the owner, not the target
		writtenBy(t, TypeGuestReplicaReady, "x3", nodeB, GuestReplicaReady{GuestID: guest1, Target: nodeC, Ready: true, Base: "s1"}),
		replicaReady(t, "x4", nodeB, guest1, true, ""),
		replicaReady(t, "x5", nodeB, guest1, true, "s1", "Bridge0"),
		replicaReady(t, "x6", nodeB, guest1, true, "s1", "bridge0", "bridge0"),
		replicaReady(t, "x7", nodeB, guest1, true, "s1", many...),
		replicaReady(t, "x8", nodeB, guest1, true, "bad\x01base"),
		replicaReady(t, "x9", nodeB, guest2, true, "s1"),
	} {
		r := m.Apply(uint64(22+i), raw)
		wantRefused(t, r, CodeInvalid)
	}
	wantApplied(t, m.Apply(40, replicaReady(t, "rr1", nodeB, guest1, true, "s1", "bridge1")), false)
	wantApplied(t, m.Apply(41, replicaReady(t, "rr2", nodeB, guest1, true, "s1", "bridge1")), true)
	wantApplied(t, m.Apply(42, replicaReady(t, "rr3", nodeB, guest1, true, "s1")), false)
	wantApplied(t, m.Apply(43, replicaReady(t, "rr4", nodeB, guest1, false, "")), false)
	if g := settingsOf(m, guest1); len(g.ReplicaReady) != 1 || g.ReplicaReady[0].Ready || g.ReplicaReady[0].Target != nodeB {
		t.Fatalf("%+v", g)
	}
}

// A guest that leaves the inventory takes its settings with it: by
// guest.remove, and with its owner's member.removed.
func TestSettingsGoWithTheGuest(t *testing.T) {
	m, _ := levelTwoCluster(t)
	wantApplied(t, m.Apply(20, replication(t, "r1", nodeA, guest1, nodeB, 300)), false)
	wantApplied(t, m.Apply(21, replication(t, "r2", nodeB, guest2, nodeA, 300)), false)
	wantApplied(t, m.Apply(22, encode(t, TypeGuestRemove, "rm1", GuestRemove{ID: guest1, Owner: nodeA})), false)
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatal("guest1's settings survived its removal")
	}
	wantApplied(t, m.Apply(23, promotedEntry(t, "prc", nodeC)), false)
	wantApplied(t, m.Apply(24, removingV2(t, "rmb", nodeB, 1, 0)), false)
	wantApplied(t, m.Apply(25, removedEntry(t, "rdb", nodeB)), false)
	if _, ok := m.GuestSettings(guest2); ok {
		t.Fatal("guest2's settings survived its owner's removal")
	}
}

// F1 (ADR 0014 amendment 1): member.removed of a replication target clears
// the settings that point at it, with its replica_ready; the guests and
// the settings that point elsewhere stay, and a snapshot carries the result.
func TestRemovedTargetClearsReplication(t *testing.T) {
	m, _ := levelTwoCluster(t)
	wantApplied(t, m.Apply(20, promotedEntry(t, "prc", nodeC)), false)
	wantApplied(t, m.Apply(21, replication(t, "r1", nodeA, guest1, nodeC, 300)), false)
	wantApplied(t, m.Apply(22, replicaReady(t, "rr1", nodeC, guest1, true, "skep-r1")), false)
	wantApplied(t, m.Apply(23, replication(t, "r2", nodeB, guest2, nodeA, 300)), false)
	wantApplied(t, m.Apply(24, removingEntry(t, "rmc", nodeC)), false)
	wantApplied(t, m.Apply(25, removedEntry(t, "rdc", nodeC)), false)
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatalf("guest1 still replicates to the removed star: %+v", settingsOf(m, guest1))
	}
	if g := settingsOf(m, guest2); g.Replication == nil || g.Replication.Target != nodeA {
		t.Fatalf("guest2's setting changed: %+v", g)
	}
	if _, ok := m.GuestByID(guest1); !ok {
		t.Fatal("guest1 went with its replication target")
	}
	// The cleared setting is not in a snapshot, and a new target can be set.
	m2 := New()
	if err := m2.Restore(bytes.NewReader(mustSnapshot(t, m))); err != nil {
		t.Fatal(err)
	}
	if _, ok := m2.GuestSettings(guest1); ok {
		t.Fatal("a snapshot restored guest1's setting")
	}
	if g, _ := m2.GuestSettings(guest2); g.Replication == nil || g.Replication.Target != nodeA {
		t.Fatalf("guest2's restored setting: %+v", g)
	}
	wantApplied(t, m.Apply(26, replication(t, "r3", nodeA, guest1, nodeB, 300)), false)
}

// D3, D7, D14: format 10 is written at level 2 with the settings and read
// back; a machine whose build stops at level 1 refuses it and shows it as a
// stopped apply, with both levels, and takes no snapshot.
func TestFormatTenAndItsRefusal(t *testing.T) {
	m, _ := levelTwoCluster(t)
	wantApplied(t, m.Apply(20, replication(t, "r1", nodeA, guest1, nodeB, 300)), false)
	wantApplied(t, m.Apply(21, replicaReady(t, "rr1", nodeB, guest1, true, "s1", "bridge1")), false)
	snap, err := m.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(snap, &s); err != nil || s.Format != 10 || s.FeatureLevel != 2 || len(s.GuestSettings) != 1 {
		t.Fatalf("snapshot %s", snap)
	}
	if !bytes.Contains(snap, []byte(`"guest_settings":[{"guest_id":"`+guest1+`","replication":{"target":"`+nodeB+`","interval_s":300},"replica_ready":[{"target":"`+nodeB+`","ready":true,"base":"s1","missing_bridges":["bridge1"]}]}]`)) {
		t.Fatalf("settings in the snapshot: %s", snap)
	}
	n := New()
	if err := n.Restore(bytes.NewReader(snap)); err != nil {
		t.Fatal(err)
	}
	back, err := n.Snapshot()
	if err != nil || !bytes.Equal(back, snap) {
		t.Fatalf("read back: %v\n%s\n%s", err, back, snap)
	}
	// The same without settings: format 10 all the same, no field.
	m2, _ := levelTwoCluster(t)
	snap2, _ := m2.Snapshot()
	if !bytes.HasPrefix(snap2, []byte(`{"format":10,`)) || bytes.Contains(snap2, []byte("guest_settings")) {
		t.Fatalf("%s", snap2)
	}
	old := New()
	old.levels = Levels[:1]
	err = old.Restore(bytes.NewReader(snap))
	v := old.View()
	if err == nil || v.Stalled == nil || v.Stalled.Index != 21 ||
		v.Stalled.Reason != "the snapshot is at feature level 2; this build supports feature levels up to 1: upgrade this node" {
		t.Fatalf("restore by a level-1 build: %v %+v", err, v.Stalled)
	}
	if _, err := old.Snapshot(); !errors.Is(err, ErrSnapshotWhileStalled) {
		t.Fatalf("snapshot after the refusal: %v", err)
	}
	// A snapshot of a later build (an unknown format and field) is named
	// by its level too.
	later := New()
	err = later.Restore(strings.NewReader(`{"format":11,"applied":7,"feature_level":3,"guest_ha":[]}`))
	if v := later.View(); err == nil || v.Stalled == nil || !strings.Contains(v.Stalled.Reason, "feature level 3; this build supports feature levels up to 2") {
		t.Fatalf("a later build's snapshot: %v %+v", err, v.Stalled)
	}
	// A restore it can honour clears the stop.
	if err := old.Restore(bytes.NewReader(mustSnapshot(t, threeMembers(t)))); err != nil || old.View().Stalled != nil {
		t.Fatalf("a level-1 snapshot after the refusal: %v %+v", err, old.View().Stalled)
	}
}

func mustSnapshot(t *testing.T, m *Machine) []byte {
	t.Helper()
	b, err := m.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// D1 (step 9a-2b): the settings index changes with every change of a
// guest's settings, not with an unchanged one, and after a restore it
// differs from every index read before, so a long poll sees the change.
func TestSettingsIndex(t *testing.T) {
	m, _ := levelTwoCluster(t)
	before := m.HA(nodeA).Index
	if r := m.Apply(20, replication(t, "s-1", nodeA, guest1, nodeB, 900)); r.Err != nil {
		t.Fatal(r.Err)
	}
	after := m.HA(nodeA)
	if after.Index == before || after.Index != 20 || len(after.Guests) != 1 || after.Guests[0].Settings.Replication == nil {
		t.Fatalf("after the setting: %+v (before %d)", after, before)
	}
	// B owns guest2 and is guest1's target; C is neither.
	if v := m.HA(nodeB); len(v.Guests) != 2 {
		t.Fatalf("the target's view: %+v", v)
	}
	if v := m.HA(nodeC); len(v.Guests) != 0 {
		t.Fatalf("a third node's view: %+v", v)
	}
	if r := m.Apply(21, replication(t, "s-2", nodeA, guest1, nodeB, 900)); r.Err != nil || !r.Unchanged {
		t.Fatalf("the same setting: %+v", r)
	}
	if m.HA(nodeA).Index != 20 {
		t.Fatal("an unchanged setting moved the index")
	}
	snap, err := m.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	r := New()
	called := false
	r.SetOnSettings(func() { called = true })
	if err := r.Restore(bytes.NewReader(snap)); err != nil {
		t.Fatal(err)
	}
	if got := r.HA(nodeA); !called || got.Index == 0 || got.Index == 20 || got.Index < 21 || len(got.Guests) != 1 {
		t.Fatalf("after a restore: called %v, %+v", called, got)
	}
}
