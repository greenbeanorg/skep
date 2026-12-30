package clusterstate

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const (
	move1 = "e1f2a3b4-0000-4000-8000-0000000000a1"
	move2 = "e1f2a3b4-0000-4000-8000-0000000000a2"
)

func moving(t *testing.T, op, origin, guest, move, to string, running bool) []byte {
	return writtenBy(t, TypeGuestMoving, op, origin, GuestMoving{GuestID: guest, MoveID: move, Phase: MovePhaseStarted, To: to, WasRunning: running})
}

func movingEnded(t *testing.T, op, origin, guest, move, result, detail string) []byte {
	return writtenBy(t, TypeGuestMoving, op, origin, GuestMoving{GuestID: guest, MoveID: move, Phase: MovePhaseEnded, Result: result, Detail: detail})
}

func ownerEntry(t *testing.T, op, origin, guest, from, to, move, base string) []byte {
	return writtenBy(t, TypeGuestOwner, op, origin, GuestOwner{GuestID: guest, From: from, To: to, Reason: OwnerReasonMove, MoveID: move, Base: base})
}

func activated(t *testing.T, op, origin, guest, move string) []byte {
	return writtenBy(t, TypeGuestActivated, op, origin, GuestActivated{GuestID: guest, MoveID: move})
}

// readyToMove is levelTwoCluster with guest1 (owned by A) replicated to B
// every 300 s with a ready replica at skep-repl-3, and a backup job. The
// next index is 30.
func readyToMove(t *testing.T) (*Machine, *levelAudit) {
	t.Helper()
	m, rec := levelTwoCluster(t)
	wantApplied(t, m.Apply(20, replication(t, "r1", nodeA, guest1, nodeB, 300)), false)
	wantApplied(t, m.Apply(21, replicaReady(t, "rr1", nodeB, guest1, true, "skep-repl-3")), false)
	wantApplied(t, m.Apply(22, backupJob(t, "bj1", nodeA, guest1, true, 3)), false)
	return m, rec
}

// D1: guest.moving started, each refusal, and what it sets.
func TestMoveStartedRules(t *testing.T) {
	m, rec := readyToMove(t)
	unknown := "a1b2c3d4-0000-4000-8000-0000000000ff"
	for i, c := range []struct {
		raw  []byte
		code string
		text string
	}{
		{moving(t, "x1", nodeA, unknown, move1, nodeB, true), CodeInvalid, "does not exist"},
		{moving(t, "x2", nodeA, guest1, "not-a-uuid", nodeB, true), CodeInvalid, "move_id"},
		{moving(t, "x3", nodeB, guest1, move1, nodeB, true), CodeNotOwner, "belongs to node smith"},
		{moving(t, "x4", nodeA, guest1, move1, nodeC, true), CodeInvalid, "not the replication target"},
		{writtenBy(t, TypeGuestMoving, "x5", nodeA, GuestMoving{GuestID: guest1, MoveID: move1, Phase: "begun", To: nodeB}), CodeInvalid, "phase"},
		{writtenBy(t, TypeGuestMoving, "x6", nodeA, GuestMoving{GuestID: guest1, MoveID: move1, Phase: MovePhaseStarted, To: nodeB, Result: MoveAborted}), CodeInvalid, "no result"},
	} {
		r := m.Apply(uint64(30+i), c.raw)
		wantRefused(t, r, c.code)
		if !strings.Contains(r.Err.Error(), c.text) || rec.last().Outcome != "refused" {
			t.Fatalf("case %d: %v", i, r.Err)
		}
	}
	// Not ready, a missing bridge: refused.
	wantApplied(t, m.Apply(40, replicaReady(t, "rr2", nodeB, guest1, true, "skep-repl-3", "bridge1")), false)
	wantRefused(t, m.Apply(41, moving(t, "x7", nodeA, guest1, move1, nodeB, true)), CodeInvalid)
	wantApplied(t, m.Apply(42, replicaReady(t, "rr3", nodeB, guest1, false, "")), false)
	wantRefused(t, m.Apply(43, moving(t, "x8", nodeA, guest1, move1, nodeB, true)), CodeInvalid)
	wantApplied(t, m.Apply(44, replicaReady(t, "rr4", nodeB, guest1, true, "skep-repl-4")), false)

	before := m.HA(nodeA).Index
	wantApplied(t, m.Apply(45, moving(t, "s1", nodeA, guest1, move1, nodeB, true)), false)
	g := settingsOf(m, guest1)
	if want := (Moving{MoveID: move1, From: nodeA, To: nodeB, WasRunning: true, Index: 45}); g.Moving == nil || *g.Moving != want {
		t.Fatalf("moving %+v", g.Moving)
	}
	if g.Replication == nil || g.Replication.Target != nodeB || g.BackupJob == nil || len(g.ReplicaReady) != 1 {
		t.Fatalf("a move changed another part: %+v", g)
	}
	if m.HA(nodeA).Index == before {
		t.Fatal("the settings index did not advance")
	}
	a := rec.last()
	if a.MoveID != move1 || a.MoveFrom != nodeA || a.MoveTo != nodeB || a.GuestID != guest1 {
		t.Fatalf("audit %+v", a)
	}
	// A second move is refused while one is under way.
	wantRefused(t, m.Apply(46, moving(t, "s2", nodeA, guest1, move2, nodeB, false)), CodeMoving)
	// The same operation again is a duplicate.
	if r := m.Apply(47, moving(t, "s1", nodeA, guest1, move1, nodeB, true)); !r.Duplicate {
		t.Fatalf("a repeat: %+v", r)
	}
	// A target that is no longer a member in state member: refused.
	m2, _ := readyToMove(t)
	wantApplied(t, m2.Apply(28, removingEntry(t, "rmc", nodeC)), false)
	wantApplied(t, m2.Apply(29, removedEntry(t, "rdc", nodeC)), false)
	wantApplied(t, m2.Apply(30, removingV2(t, "rmb", nodeB, 1, 0)), false)
	wantRefused(t, m2.Apply(31, moving(t, "s1", nodeA, guest1, move1, nodeB, true)), CodeInvalid)
}

// D1, D5: guest.moving ended, its refusals, and last_move.
func TestMoveEndedRules(t *testing.T) {
	m, rec := readyToMove(t)
	wantRefused(t, m.Apply(30, movingEnded(t, "e0", nodeA, guest1, move1, MoveAborted, "")), CodeInvalid) // none under way
	wantApplied(t, m.Apply(31, moving(t, "s1", nodeA, guest1, move1, nodeB, true)), false)
	for i, c := range []struct {
		raw  []byte
		code string
	}{
		{movingEnded(t, "e1", nodeA, guest1, move2, MoveAborted, ""), CodeInvalid},           // another move
		{movingEnded(t, "e2", nodeB, guest1, move1, MoveAborted, ""), CodeNotOwner},          // not the origin
		{movingEnded(t, "e3", nodeA, guest1, move1, MoveCompleted, ""), CodeInvalid},         // owner still A
		{movingEnded(t, "e4", nodeA, guest1, move1, "owner_lost", ""), CodeInvalid},          // 9c's
		{movingEnded(t, "e5", nodeA, guest1, move1, MoveAborted, "Bad-Detail"), CodeInvalid}, // detail
		{movingEnded(t, "e6", nodeA, guest1, move1, MoveAborted, strings.Repeat("a", 65)), CodeInvalid},
		{writtenBy(t, TypeGuestMoving, "e7", nodeA, GuestMoving{GuestID: guest1, MoveID: move1, Phase: MovePhaseEnded, Result: MoveAborted, To: nodeB}), CodeInvalid},
	} {
		wantRefused(t, m.Apply(uint64(32+i), c.raw), c.code)
	}
	wantApplied(t, m.Apply(40, movingEnded(t, "e8", nodeA, guest1, move1, MoveAborted, "copy_failed")), false)
	g := settingsOf(m, guest1)
	want := LastMove{MoveID: move1, From: nodeA, To: nodeB, WasRunning: true, Result: MoveAborted, Detail: "copy_failed", Index: 40}
	if g.Moving != nil || g.LastMove == nil || *g.LastMove != want {
		t.Fatalf("after the abort %+v", g)
	}
	if a := rec.last(); a.MoveResult != MoveAborted || a.MoveFrom != nodeA || a.MoveTo != nodeB {
		t.Fatalf("audit %+v", a)
	}
	// A new move is allowed afterwards; last_move stays until it ends.
	wantApplied(t, m.Apply(41, moving(t, "s2", nodeA, guest1, move2, nodeB, false)), false)
	if g := settingsOf(m, guest1); g.LastMove == nil || g.LastMove.MoveID != move1 {
		t.Fatalf("%+v", g)
	}
}

// D2, D3, D1: the owner change, the activation, the completion.
func TestMoveOwnerActivatedCompleted(t *testing.T) {
	m, rec := readyToMove(t)
	wantRefused(t, m.Apply(30, ownerEntry(t, "o0", nodeA, guest1, nodeA, nodeB, move1, "skep-repl-4")), CodeInvalid) // no move
	wantApplied(t, m.Apply(31, moving(t, "s1", nodeA, guest1, move1, nodeB, true)), false)
	for i, c := range []struct {
		raw  []byte
		code string
	}{
		{ownerEntry(t, "o1", nodeB, guest1, nodeA, nodeB, move1, "skep-repl-4"), CodeNotOwner},
		{ownerEntry(t, "o2", nodeA, guest1, nodeB, nodeA, move1, "skep-repl-4"), CodeNotOwner},
		{ownerEntry(t, "o3", nodeA, guest1, nodeA, nodeB, move2, "skep-repl-4"), CodeInvalid},
		{ownerEntry(t, "o4", nodeA, guest1, nodeA, nodeC, move1, "skep-repl-4"), CodeInvalid},
		{ownerEntry(t, "o5", nodeA, guest1, nodeA, nodeB, move1, "skep-repl-04"), CodeInvalid},
		{ownerEntry(t, "o6", nodeA, guest1, nodeA, nodeB, move1, "snap"), CodeInvalid},
		{writtenBy(t, TypeGuestOwner, "o7", nodeA, GuestOwner{GuestID: guest1, From: nodeA, To: nodeB, Reason: "failover", MoveID: move1, Base: "skep-repl-4"}), CodeInvalid},
		{activated(t, "a0", nodeA, guest1, move1), CodeInvalid},
	} {
		wantRefused(t, m.Apply(uint64(32+i), c.raw), c.code)
	}
	guestsBefore := m.View()
	wantApplied(t, m.Apply(41, ownerEntry(t, "o8", nodeA, guest1, nodeA, nodeB, move1, "skep-repl-4")), false)
	gu, _ := m.GuestByID(guest1)
	if gu.Owner != nodeB {
		t.Fatalf("owner %s", gu.Owner)
	}
	g := settingsOf(m, guest1)
	if g.Activation == nil || *g.Activation != (Activation{MoveID: move1, Base: "skep-repl-4", Index: 41}) ||
		g.Replication == nil || *g.Replication != (Replication{Target: nodeA, IntervalS: 300}) || len(g.ReplicaReady) != 0 ||
		g.BackupJob == nil || g.Moving == nil {
		t.Fatalf("after the owner change %+v", g)
	}
	if a := rec.last(); a.MoveID != move1 || a.MoveFrom != nodeA || a.MoveTo != nodeB {
		t.Fatalf("audit %+v", a)
	}
	_ = guestsBefore
	// Now an abort is refused (the owner is B), and a removal too.
	wantRefused(t, m.Apply(42, movingEnded(t, "e1", nodeA, guest1, move1, MoveAborted, "")), CodeNotOwner)
	wantRefused(t, m.Apply(43, encode(t, TypeGuestRemove, "rm1", GuestRemove{ID: guest1, Owner: nodeB})), CodeMoving)
	wantRefused(t, m.Apply(44, replication(t, "r9", nodeB, guest1, nodeA, 600)), CodeMoving)
	// Completed is refused while the activation is pending, and from A.
	wantRefused(t, m.Apply(45, movingEnded(t, "c1", nodeB, guest1, move1, MoveCompleted, "")), CodeInvalid)
	wantRefused(t, m.Apply(46, activated(t, "a1", nodeA, guest1, move1)), CodeNotOwner)
	wantRefused(t, m.Apply(47, activated(t, "a2", nodeB, guest1, move2)), CodeInvalid)
	wantApplied(t, m.Apply(48, activated(t, "a3", nodeB, guest1, move1)), false)
	if g := settingsOf(m, guest1); g.Activation != nil || g.Moving == nil {
		t.Fatalf("after the activation %+v", g)
	}
	wantRefused(t, m.Apply(49, movingEnded(t, "c2", nodeA, guest1, move1, MoveCompleted, "")), CodeInvalid)
	wantApplied(t, m.Apply(50, movingEnded(t, "c3", nodeB, guest1, move1, MoveCompleted, "start_failed")), false)
	g = settingsOf(m, guest1)
	if g.Moving != nil || g.LastMove == nil || g.LastMove.Result != MoveCompleted || g.LastMove.Detail != "start_failed" ||
		g.Replication.Target != nodeA || g.BackupJob == nil {
		t.Fatalf("after the completion %+v", g)
	}
	// The guest is removed normally now, and everything goes with it.
	wantApplied(t, m.Apply(51, encode(t, TypeGuestRemove, "rm2", GuestRemove{ID: guest1, Owner: nodeB})), false)
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatal("settings outlived the guest")
	}
}

// V1, B9: guest.owner and guest.moving ended aborted of one move, in both
// orders: exactly one applies.
func TestOwnerAndAbortExclusive(t *testing.T) {
	for _, ownerFirst := range []bool{true, false} {
		m, _ := readyToMove(t)
		wantApplied(t, m.Apply(30, moving(t, "s1", nodeA, guest1, move1, nodeB, false)), false)
		own := ownerEntry(t, "o1", nodeA, guest1, nodeA, nodeB, move1, "skep-repl-4")
		abort := movingEnded(t, "e1", nodeA, guest1, move1, MoveAborted, "")
		first, second := own, abort
		if !ownerFirst {
			first, second = abort, own
		}
		r1, r2 := m.Apply(31, first), m.Apply(32, second)
		if r1.Err != nil || r2.Err == nil {
			t.Fatalf("owner first %v: %v / %v", ownerFirst, r1.Err, r2.Err)
		}
		gu, _ := m.GuestByID(guest1)
		if ownerFirst != (gu.Owner == nodeB) {
			t.Fatalf("owner first %v: owner %s", ownerFirst, gu.Owner)
		}
	}
}

// D5: member.removed of the target leaves the move, which then cannot
// change the owner and is aborted.
func TestTargetRemovedDuringMove(t *testing.T) {
	m, _ := readyToMove(t)
	wantApplied(t, m.Apply(30, moving(t, "s1", nodeA, guest1, move1, nodeB, true)), false)
	wantApplied(t, m.Apply(31, removingEntry(t, "rmc", nodeC)), false)
	wantApplied(t, m.Apply(32, removedEntry(t, "rdc", nodeC)), false)
	wantApplied(t, m.Apply(33, removingV2(t, "rmb", nodeB, 1, 0)), false)
	wantApplied(t, m.Apply(34, removedEntry(t, "rdb", nodeB)), false)
	g := settingsOf(m, guest1)
	if g.Moving == nil || g.Replication != nil || len(g.ReplicaReady) != 0 || g.BackupJob == nil {
		t.Fatalf("after the target's removal %+v", g)
	}
	wantRefused(t, m.Apply(35, ownerEntry(t, "o1", nodeA, guest1, nodeA, nodeB, move1, "skep-repl-4")), CodeInvalid)
	wantApplied(t, m.Apply(36, movingEnded(t, "e1", nodeA, guest1, move1, MoveAborted, "target_removed")), false)
}

// D4: a guest with only last_move keeps its settings entry; a snapshot
// carries all three parts and reads back byte for byte.
func TestMoveSnapshotRoundTrip(t *testing.T) {
	m, _ := readyToMove(t)
	wantApplied(t, m.Apply(30, moving(t, "s1", nodeA, guest1, move1, nodeB, true)), false)
	wantApplied(t, m.Apply(31, ownerEntry(t, "o1", nodeA, guest1, nodeA, nodeB, move1, "skep-repl-4")), false)
	snap := mustSnapshot(t, m)
	for _, want := range []string{`"moving":{"move_id":"` + move1, `"activation":{"move_id":"` + move1 + `","base":"skep-repl-4","index":31}`} {
		if !bytes.Contains(snap, []byte(want)) {
			t.Fatalf("snapshot lacks %s: %s", want, snap)
		}
	}
	n := New()
	if err := n.Restore(bytes.NewReader(snap)); err != nil {
		t.Fatal(err)
	}
	if back := mustSnapshot(t, n); !bytes.Equal(back, snap) {
		t.Fatalf("read back\n%s\n%s", back, snap)
	}
	if !reflect.DeepEqual(settingsOf(n, guest1), settingsOf(m, guest1)) {
		t.Fatal("restored settings differ")
	}
	// Only last_move left: the entry stays.
	wantApplied(t, m.Apply(32, activated(t, "a1", nodeB, guest1, move1)), false)
	wantApplied(t, m.Apply(33, movingEnded(t, "c1", nodeB, guest1, move1, MoveCompleted, "")), false)
	wantApplied(t, m.Apply(34, replication(t, "r2", nodeB, guest1, "", 0)), false)
	wantApplied(t, m.Apply(35, backupJob(t, "bj2", nodeB, guest1, false, 0)), false)
	g, ok := m.GuestSettings(guest1)
	if !ok || g.LastMove == nil || g.Replication != nil || g.BackupJob != nil {
		t.Fatalf("only last_move: %v %+v", ok, g)
	}
	var s snapshot
	if err := json.Unmarshal(mustSnapshot(t, m), &s); err != nil || len(s.GuestSettings) != 1 {
		t.Fatalf("%v %+v", err, s.GuestSettings)
	}
}

// D4, V2: every rule keeps every field it does not own. The test fills
// every field of GuestSettings by reflection, runs each rule from that
// state, and fails when a field the rule does not name as its own changed.
func TestRulesKeepFieldsTheyDoNotOwn(t *testing.T) {
	full := func(t *testing.T) *Machine {
		m, _ := readyToMove(t)
		m.mu.Lock()
		g := m.st.settings[guest1]
		fillZeroPointers(reflect.ValueOf(&g).Elem())
		g.ReplicaReady = []ReplicaReady{{Target: nodeB, Ready: true, Base: "skep-repl-3"}}
		m.st.settings[guest1] = g
		m.mu.Unlock()
		return m
	}
	fields := reflect.TypeOf(GuestSettings{})
	for _, c := range []struct {
		name string
		prep func(m *Machine)
		raw  func(t *testing.T) []byte
		owns []string
	}{
		{"replica_ready", nil, func(t *testing.T) []byte { return replicaReady(t, "rr9", nodeB, guest1, false, "") }, []string{"ReplicaReady"}},
		{"backup_job", nil, func(t *testing.T) []byte { return backupJob(t, "bj9", nodeA, guest1, true, 7) }, []string{"BackupJob"}},
		{"ha", clearMove, func(t *testing.T) []byte { return guestHA(t, "h9", nodeA, guest1, false) }, []string{"HA"}},
		{"replication", clearMove, func(t *testing.T) []byte { return replication(t, "r9", nodeA, guest1, nodeB, 600) }, []string{"Replication", "ReplicaReady"}},
		{"moving started", clearMove, func(t *testing.T) []byte { return moving(t, "s9", nodeA, guest1, move2, nodeB, true) }, []string{"Moving"}},
		{"moving ended", nil, func(t *testing.T) []byte { return movingEnded(t, "e9", nodeA, guest1, move1, MoveAborted, "") }, []string{"Moving", "LastMove"}},
		{"owner", func(m *Machine) { setActivation(m, nil) }, func(t *testing.T) []byte {
			return ownerEntry(t, "o9", nodeA, guest1, nodeA, nodeB, move1, "skep-repl-4")
		}, []string{"Activation", "Replication", "ReplicaReady"}},
		{"activated", func(m *Machine) { setOwner(m, nodeB) }, func(t *testing.T) []byte { return activated(t, "a9", nodeB, guest1, move1) }, []string{"Activation"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := full(t)
			if c.prep != nil {
				c.prep(m)
			}
			before := settingsOf(m, guest1)
			wantApplied(t, m.Apply(90, c.raw(t)), false)
			after := settingsOf(m, guest1)
			for i := range fields.NumField() {
				f := fields.Field(i).Name
				if f == "GuestID" || contains(c.owns, f) {
					continue
				}
				if !reflect.DeepEqual(reflect.ValueOf(before).Field(i).Interface(), reflect.ValueOf(after).Field(i).Interface()) {
					t.Fatalf("%s lost %s: %+v -> %+v", c.name, f, before, after)
				}
			}
		})
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// fillZeroPointers gives every nil pointer field a non-zero value, so a
// rule that rebuilds the struct by naming fields loses one visibly.
func fillZeroPointers(v reflect.Value) {
	for i := range v.NumField() {
		f := v.Field(i)
		if f.Kind() == reflect.Pointer && f.IsNil() {
			p := reflect.New(f.Type().Elem())
			fillStruct(p.Elem())
			f.Set(p)
		}
	}
}

func fillStruct(v reflect.Value) {
	for i := range v.NumField() {
		f := v.Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString("x" + v.Type().Field(i).Name)
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Int, reflect.Int64:
			f.SetInt(int64(i + 7))
		case reflect.Uint64:
			f.SetUint(uint64(i + 7))
		}
	}
	// Values a rule checks must be valid for the guest of the test.
	if mv, ok := v.Addr().Interface().(*Moving); ok {
		*mv = Moving{MoveID: move1, From: nodeA, To: nodeB, WasRunning: true, Index: 9}
	}
	if a, ok := v.Addr().Interface().(*Activation); ok {
		*a = Activation{MoveID: move1, Base: "skep-repl-4", Index: 9}
	}
}

func clearMove(m *Machine) {
	m.mu.Lock()
	g := m.st.settings[guest1]
	g.Moving, g.Activation = nil, nil
	m.st.settings[guest1] = g
	m.mu.Unlock()
}

func setActivation(m *Machine, a *Activation) {
	m.mu.Lock()
	g := m.st.settings[guest1]
	g.Activation = a
	m.st.settings[guest1] = g
	m.mu.Unlock()
}

func setOwner(m *Machine, owner string) {
	m.mu.Lock()
	gu := m.st.guests[guest1]
	gu.Owner = owner
	m.st.guests[guest1] = gu
	m.mu.Unlock()
}
