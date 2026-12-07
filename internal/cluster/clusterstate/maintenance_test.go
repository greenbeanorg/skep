package clusterstate

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func maintenanceEntry(t *testing.T, op, id string, on bool, at int64) []byte {
	return encode(t, TypeMemberMaintenance, op, MemberMaintenance{NodeID: id, On: on, At: at})
}

func formatOf(t *testing.T, m *Machine) (int, []byte) {
	t.Helper()
	b, err := m.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	i, err := ReadSnapshotInfo(b)
	if err != nil {
		t.Fatal(err)
	}
	return i.Format, b
}

// D1: the checks in order, with their codes and texts, the same on two
// machines; a refusal changes nothing.
func TestMaintenanceRefusals(t *testing.T) {
	unknown := "99999999-0000-4000-8000-000000000099"
	removing := func(t *testing.T) *Machine {
		m := threeMembers(t)
		for i, b := range [][]byte{promotedEntry(t, "prc", nodeC), removingEntry(t, "rmc", nodeC)} {
			if r := m.Apply(uint64(7+i), b); r.Err != nil {
				t.Fatal(r.Err)
			}
		}
		return m
	}
	for _, c := range []struct {
		name, id, code, text string
		m                    func(*testing.T) *Machine
	}{
		{"not a member", unknown, CodeNotFound, "node " + unknown + " is not a member", threeMembers},
		{"joining", nodeC, CodeInvalid, "member star is in state joining: maintenance is set only on a member", threeMembers},
		{"removing", nodeC, CodeInvalid, "member star is in state removing: maintenance is set only on a member", removing},
	} {
		// Off is refused the same way: the state is checked before the
		// value the member already has.
		for _, on := range []bool{true, false} {
			var texts [2]string
			for j := range texts {
				m := c.m(t)
				before, _ := m.Snapshot()
				r := m.Apply(9, maintenanceEntry(t, "x", c.id, on, 5))
				if RefusalCode(r.Err) != c.code || !strings.Contains(r.Err.Error(), c.text) {
					t.Fatalf("%s: %v (code %q)", c.name, r.Err, RefusalCode(r.Err))
				}
				texts[j] = r.Err.Error()
				after, _ := m.Snapshot()
				var b, a snapshot
				_ = json.Unmarshal(before, &b)
				_ = json.Unmarshal(after, &a)
				b.Applied, a.Applied = 0, 0
				bb, _ := json.Marshal(b)
				ab, _ := json.Marshal(a)
				if !bytes.Equal(bb, ab) {
					t.Fatalf("%s: the state changed", c.name)
				}
			}
			if texts[0] != texts[1] {
				t.Fatalf("%s: two texts", c.name)
			}
		}
	}
	// Data that is not exactly the entry's stops the machine.
	m := threeMembers(t)
	e, _ := NewEntry(TypeMemberMaintenance, "y", ActorSystem, nodeA, map[string]any{"node_id": nodeA, "on": true, "at": 1, "by": "x"})
	b, _ := e.Encode()
	if r := m.Apply(7, b); r.Err == nil || m.View().Stalled == nil {
		t.Fatalf("an unknown field: %v", r.Err)
	}
}

// D1: set, unchanged, cleared; a membership change with its event each
// time, and nothing for an unchanged one.
func TestMaintenanceSetUnchangedCleared(t *testing.T) {
	m := threeMembers(t)
	var written []Membership
	m.SetMembershipWriter(func(ms Membership) error { written = append(written, ms); return nil })
	hooks := 0
	m.SetOnApplied(func() { hooks++ })
	if r := m.Apply(7, maintenanceEntry(t, "m0", nodeA, false, 5)); r.Err != nil || !r.Unchanged || len(written) != 0 || hooks != 0 {
		t.Fatalf("off while off: %+v", r)
	}
	r := m.Apply(8, maintenanceEntry(t, "m1", nodeA, true, 77))
	if r.Err != nil || r.Unchanged || len(r.Events) != 1 || r.Events[0] != (Event{Kind: "member maintenance on", NodeID: nodeA, Name: "smith"}) {
		t.Fatalf("set: %+v", r)
	}
	if mem, _ := m.Member(nodeA); !mem.Maintenance || mem.MaintenanceAt != 77 {
		t.Fatalf("%+v", mem)
	}
	if m.View().MembershipIndex != 8 || hooks != 1 || len(written) != 1 {
		t.Fatalf("index %d hooks %d written %d", m.View().MembershipIndex, hooks, len(written))
	}
	if r := m.Apply(9, maintenanceEntry(t, "m2", nodeA, true, 99)); r.Err != nil || !r.Unchanged || hooks != 1 {
		t.Fatalf("on while on: %+v", r)
	}
	if mem, _ := m.Member(nodeA); mem.MaintenanceAt != 77 || m.View().MembershipIndex != 8 {
		t.Fatalf("an unchanged entry changed %+v", mem)
	}
	r = m.Apply(10, maintenanceEntry(t, "m3", nodeA, false, 120))
	if r.Err != nil || r.Unchanged || r.Events[0].Kind != "member maintenance off" {
		t.Fatalf("clear: %+v", r)
	}
	if mem, _ := m.Member(nodeA); mem.Maintenance || mem.MaintenanceAt != 0 {
		t.Fatalf("%+v", mem)
	}
	if r := m.Apply(11, maintenanceEntry(t, "m3", nodeA, true, 130)); !r.Duplicate {
		t.Fatalf("a repeated operation ID: %+v", r)
	}
}

// D1: a removal takes the fields with the member entry; nothing else
// touches them, and the node that joins again has none.
func TestMaintenanceGoesWithTheMember(t *testing.T) {
	m := threeMembers(t)
	for i, b := range [][]byte{
		promotedEntry(t, "prc", nodeC),
		maintenanceEntry(t, "mc", nodeC, true, 50),
		apiKeyEntry(t, "kc", nodeC, apiPin("e")),
		keyAddEntry(t, "ka", nodeC, apiPin("1")),
	} {
		if r := m.Apply(uint64(7+i), b); r.Err != nil {
			t.Fatalf("step %d: %v", i, r.Err)
		}
	}
	if mem, _ := m.Member(nodeC); !mem.Maintenance || mem.MaintenanceAt != 50 {
		t.Fatalf("another entry touched the flag: %+v", mem)
	}
	if r := m.Apply(11, removingEntry(t, "rmc", nodeC)); r.Err != nil {
		t.Fatal(r.Err)
	}
	if mem, _ := m.Member(nodeC); !mem.Maintenance {
		t.Fatal("removing cleared the flag")
	}
	if r := m.Apply(12, removedEntry(t, "rdc", nodeC)); r.Err != nil {
		t.Fatal(r.Err)
	}
	if f, b := formatOf(t, m); bytes.Contains(b, []byte("maintenance\"")) || f == 8 {
		t.Fatalf("format %d after the removal: %s", f, b)
	}
	for i, b := range [][]byte{pendingEntry(t, "pc2", nodeC, "star", "10.0.0.3:8444", pinC, 100), joinEntry(t, "jc2", nodeC, pinC, 10), promotedEntry(t, "prc2", nodeC)} {
		if r := m.Apply(uint64(13+i), b); r.Err != nil {
			t.Fatal(r.Err)
		}
	}
	if mem, _ := m.Member(nodeC); mem.Maintenance || mem.MaintenanceAt != 0 {
		t.Fatalf("rejoined in maintenance: %+v", mem)
	}
}

// D1: cluster.init refuses a member that carries either field; a join's
// data cannot carry them.
func TestNoOtherEntrySetsMaintenance(t *testing.T) {
	for _, mem := range []Member{
		{ID: nodeA, Name: "smith", Address: "10.0.0.1:8444", Pin: pinA, State: StateMember, Maintenance: true},
		{ID: nodeA, Name: "smith", Address: "10.0.0.1:8444", Pin: pinA, State: StateMember, MaintenanceAt: 5},
	} {
		m := New()
		if r := m.Apply(1, encode(t, TypeClusterInit, "i", ClusterInit{ClusterID: clusterA, Member: mem})); r.Err == nil ||
			!strings.Contains(r.Err.Error(), "a new member is not in maintenance") || m.View().ClusterID != "" {
			t.Fatalf("init with %+v: %v", mem, r.Err)
		}
		if err := checkMemberValues(mem, true); err == nil {
			t.Fatal("checkMemberValues")
		}
	}
	m := machineWithPending(t)
	e, _ := NewEntry(TypeMemberJoin, "j", ActorSystem, nodeA, map[string]any{"node_id": nodeB, "pin": pinB, "at": 10, "maintenance": true})
	b, _ := e.Encode()
	if r := m.Apply(3, b); r.Err == nil || len(m.View().Members) != 1 {
		t.Fatalf("a join with the field: %v", r.Err)
	}
}

// D3: format 8 only while a member is in maintenance; formats 1 to 8
// restore, 9 does not.
func TestSnapshotFormatEightOnlyInMaintenance(t *testing.T) {
	m := threeMembers(t)
	if f, _ := formatOf(t, m); f != 2 {
		t.Fatalf("format %d", f)
	}
	_, before := formatOf(t, m)
	m.Apply(7, maintenanceEntry(t, "m1", nodeA, true, 77))
	f, b := formatOf(t, m)
	if f != 8 {
		t.Fatalf("format %d in maintenance", f)
	}
	n := New()
	if err := n.Restore(bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	if mem, _ := n.Member(nodeA); !mem.Maintenance || mem.MaintenanceAt != 77 {
		t.Fatalf("restored %+v", mem)
	}
	if again, _ := n.Snapshot(); !bytes.Equal(again, b) {
		t.Fatalf("snapshot after restore differs:\n%s\n%s", again, b)
	}
	m.Apply(8, maintenanceEntry(t, "m2", nodeA, false, 78))
	if f, after := formatOf(t, m); f != 2 || bytes.Contains(after, []byte(`"maintenance`)) || len(after) <= len(before) {
		t.Fatalf("format %d after the clear: %s", f, after)
	}
	// With an API pin the format goes back to 7.
	m.Apply(9, apiKeyEntry(t, "k", nodeA, apiPin("e")))
	m.Apply(10, maintenanceEntry(t, "m3", nodeB, true, 79))
	if f, _ := formatOf(t, m); f != 8 {
		t.Fatalf("format %d", f)
	}
	m.Apply(11, maintenanceEntry(t, "m4", nodeB, false, 80))
	if f, _ := formatOf(t, m); f != 7 {
		t.Fatalf("format %d", f)
	}
	for format := 1; format <= 11; format++ {
		var s snapshot
		_ = json.Unmarshal(before, &s)
		s.Format = format
		raw, _ := json.Marshal(s)
		if err := New().Restore(bytes.NewReader(raw)); (err == nil) != (format <= 10) {
			t.Errorf("format %d: %v", format, err)
		}
	}
}

// D3: a guest and a user survive a format 8 snapshot (the parts of formats
// 5 and 6 are in it), without an API pin.
func TestFormatEightCarriesTheGuests(t *testing.T) {
	m := threeMembers(t)
	m.Apply(7, encode(t, TypeGuestAdd, "ga", GuestAdd{ID: "33333333-0000-4000-8000-000000000003", Kind: KindVM, Name: "db", Owner: nodeB, At: 1}))
	m.Apply(8, maintenanceEntry(t, "m1", nodeB, true, 77))
	_, b := formatOf(t, m)
	n := New()
	if err := n.Restore(bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	if _, ok := n.GuestByID("33333333-0000-4000-8000-000000000003"); !ok {
		t.Fatal("the guest is gone")
	}
}

// D4: the audit entry carries "on" or "off", the node and the entry's
// time, for this type only; a refused and a duplicate entry too.
func TestMaintenanceAudit(t *testing.T) {
	m := threeMembers(t)
	var got []AuditEntry
	m.SetAuditWriter(recorder(func(a AuditEntry) { got = append(got, a) }))
	m.Apply(7, maintenanceEntry(t, "m1", nodeA, true, 77))
	m.Apply(8, maintenanceEntry(t, "m2", nodeA, false, 78))
	m.Apply(9, maintenanceEntry(t, "m2", nodeA, false, 79))
	m.Apply(10, maintenanceEntry(t, "m3", nodeC, true, 80))
	m.Apply(11, apiKeyEntry(t, "k1", nodeA, apiPin("e")))
	want := []struct {
		value, outcome, node, name string
		at                         int64
	}{{"on", "applied", nodeA, "smith", 77}, {"off", "applied", nodeA, "smith", 78}, {"off", "duplicate", nodeA, "smith", 79},
		{"on", "refused", nodeC, "star", 80}, {"", "applied", nodeA, "smith", 77}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i, w := range want {
		g := got[i]
		if g.Maintenance != w.value || g.Outcome != w.outcome || g.NodeID != w.node || g.Name != w.name || g.At != w.at || len(g.Pins) != 0 ||
			(w.value != "" && g.Address != "") {
			t.Errorf("%d: %+v", i, g)
		}
	}
}
