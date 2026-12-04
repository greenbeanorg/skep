package clusterstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
)

// typeLevel2 exists only in tests (step 8g-1, D20): the entry type of a
// test-only feature level 2.
const typeLevel2 = "test.level2"

// withLevel2 gives machines created until the test ends a level table
// with a level 2 that adds typeLevel2. Machines created before keep theirs.
func withLevel2(t *testing.T) {
	t.Helper()
	old := Levels
	two := maps.Clone(Supported)
	two[typeLevel2] = 1
	Levels = []map[string]int{Supported, two}
	t.Cleanup(func() { Levels = old })
}

// rawEntry is an entry this build's constructors do not build (a type
// outside Supported, or data they would not write).
func rawEntry(t *testing.T, typ, op, data string) []byte {
	t.Helper()
	b, err := Entry{Type: typ, Version: 1, OpID: op, Actor: "root", Origin: nodeA, Data: json.RawMessage(data)}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func levelEntry(t *testing.T, op string, level int) []byte {
	return encode(t, TypeClusterFeatureLevel, op, ClusterFeatureLevel{Level: level, At: 77})
}

// D1, D2: this build's table has level 1 only, and level 1 is everything
// Supported lists, cluster.feature_level version 1 included: every type
// and version is allowed on a new cluster, so no existing log is applied
// differently.
func TestLevelOneIsEverythingThisBuildHas(t *testing.T) {
	if MaxFeatureLevel() != 1 || len(Levels) != 1 || Supported[TypeClusterFeatureLevel] != 1 {
		t.Fatalf("levels %d, feature_level %d", len(Levels), Supported[TypeClusterFeatureLevel])
	}
	m := New()
	m.Apply(1, initEntry(t, "init"))
	if m.View().FeatureLevel != 1 || m.MaxFeatureLevel() != 1 {
		t.Fatalf("level %d, max %d", m.View().FeatureLevel, m.MaxFeatureLevel())
	}
	for typ, max := range Supported {
		for v := 1; v <= max; v++ {
			if !m.MayWrite(typ, v) || m.WriteRefusal(typ, v) != nil {
				t.Errorf("%s version %d is not allowed at level 1", typ, v)
			}
		}
		if m.MayWrite(typ, max+1) || m.MayWrite(typ, 0) {
			t.Errorf("%s: a version outside the table is allowed", typ)
		}
	}
	if m.MayWrite(typeLevel2, 1) {
		t.Fatal("an unknown type is allowed")
	}
}

// D3, D4, D20: before a raise to 2 the level-2 type is refused by MayWrite
// and at apply; the raise's rules in order; after it the type is written.
func TestRaiseToLevelTwo(t *testing.T) {
	withLevel2(t)
	m := New()
	rec := &levelAudit{}
	m.SetAuditWriter(rec)
	m.Apply(1, initEntry(t, "init"))
	err := m.WriteRefusal(typeLevel2, 1)
	if m.MayWrite(typeLevel2, 1) || !errors.Is(err, ErrRefused) || RefusalCode(err) != CodeInvalid ||
		!strings.Contains(err.Error(), "this cluster's feature level 1 does not allow test.level2 version 1; raise it first") {
		t.Fatalf("before the raise: %v", err)
	}
	r := m.Apply(2, rawEntry(t, typeLevel2, "t-1", `{}`))
	if !errors.Is(r.Err, ErrRefused) || RefusalCode(r.Err) != CodeInvalid || rec.last().Outcome != "refused" || rec.last().Code != CodeInvalid {
		t.Fatalf("applied before the raise: %v %+v", r.Err, rec.last())
	}
	// Not an integer of at least 1: refused, nothing changes.
	for i, data := range []string{`{"level":0,"at":1}`, `{"level":1.5,"at":1}`, `{"level":"2","at":1}`, `{"at":1}`, `{"level":-2,"at":1}`} {
		r := m.Apply(uint64(3+i), rawEntry(t, TypeClusterFeatureLevel, "bad-"+string(rune('a'+i)), data))
		if !errors.Is(r.Err, ErrRefused) || RefusalCode(r.Err) != CodeInvalid || m.View().FeatureLevel != 1 {
			t.Fatalf("%s: %v", data, r.Err)
		}
	}
	// The current level: a success that changes nothing.
	if r := m.Apply(10, levelEntry(t, "fl-1", 1)); r.Err != nil || !r.Unchanged || m.View().FeatureLevel != 1 {
		t.Fatalf("level 1 on level 1: %+v", r)
	}
	if r := m.Apply(11, levelEntry(t, "fl-2", 2)); r.Err != nil || r.Unchanged || m.View().FeatureLevel != 2 {
		t.Fatalf("raise: %+v", r)
	}
	if a := rec.last(); a.Type != TypeClusterFeatureLevel || a.FeatureLevel != 2 || a.At != 77 || a.Outcome != "applied" {
		t.Fatalf("audit %+v", a)
	}
	if !m.MayWrite(typeLevel2, 1) {
		t.Fatal("not allowed after the raise")
	}
	if r := m.Apply(12, rawEntry(t, typeLevel2, "t-2", `{}`)); r.Err != nil {
		t.Fatalf("after the raise: %v", r.Err)
	}
	// Lower: refused. The same level again: unchanged. A duplicate.
	if r := m.Apply(13, levelEntry(t, "fl-1b", 1)); !errors.Is(r.Err, ErrRefused) || !strings.Contains(r.Err.Error(), "feature levels only go up") {
		t.Fatalf("lower: %v", r.Err)
	}
	if r := m.Apply(14, levelEntry(t, "fl-2b", 2)); r.Err != nil || !r.Unchanged {
		t.Fatalf("again: %+v", r)
	}
	if r := m.Apply(15, levelEntry(t, "fl-2", 2)); !r.Duplicate {
		t.Fatalf("duplicate: %+v", r)
	}
	// D13: the snapshot is format 9 and carries the level; a machine of
	// the same table restores it; one whose build stops at level 1 refuses.
	snap, err := m.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(snap, &s); err != nil || s.Format != 9 || s.FeatureLevel != 2 {
		t.Fatalf("snapshot %s", snap)
	}
	n := New()
	if err := n.Restore(bytes.NewReader(snap)); err != nil || n.View().FeatureLevel != 2 || !n.MayWrite(typeLevel2, 1) {
		t.Fatalf("restore: %v", err)
	}
	old := New()
	old.levels = []map[string]int{Supported}
	if err := old.Restore(bytes.NewReader(snap)); err == nil || !strings.Contains(err.Error(), "feature level 2; this build supports feature levels up to 1") {
		t.Fatalf("restored by a build of level 1: %v", err)
	}
}

// D3: a build whose highest level is 1 stops at a raise to 2 (stop, never
// skip), applies nothing after it, and takes no snapshot.
func TestABuildOfLevelOneStallsAtLevelTwo(t *testing.T) {
	m := New()
	m.Apply(1, initEntry(t, "init"))
	r := m.Apply(2, levelEntry(t, "fl-2", 2))
	v := m.View()
	if !errors.Is(r.Err, ErrStalled) || v.Stalled == nil || v.Stalled.Index != 2 ||
		!strings.Contains(v.Stalled.Reason, "the cluster's feature level becomes 2; this build supports feature levels up to 1") || v.FeatureLevel != 1 {
		t.Fatalf("%v %+v", r.Err, v.Stalled)
	}
	if r := m.Apply(3, levelEntry(t, "fl-1", 1)); !errors.Is(r.Err, ErrStalled) {
		t.Fatal("applied after the stall")
	}
	if _, err := m.Snapshot(); !errors.Is(err, ErrSnapshotWhileStalled) {
		t.Fatal(err)
	}
}

// D13: a level-1 cluster's snapshot keeps the formats of step 8f-2.
func TestLevelOneSnapshotKeepsItsFormat(t *testing.T) {
	m := New()
	m.Apply(1, initEntry(t, "init"))
	m.Apply(2, levelEntry(t, "fl-1", 1))
	b, _ := m.Snapshot()
	if bytes.Contains(b, []byte("feature_level")) || !bytes.HasPrefix(b, []byte(`{"format":2,`)) {
		t.Fatalf("%s", b)
	}
}

// levelAudit keeps the audit entries a machine writes.
type levelAudit struct{ entries []AuditEntry }

func (r *levelAudit) AuditEntry(a AuditEntry) error { r.entries = append(r.entries, a); return nil }
func (r *levelAudit) AuditSnapshot(uint64, uint64, []Member) error {
	return nil
}
func (r *levelAudit) last() AuditEntry {
	if len(r.entries) == 0 {
		return AuditEntry{}
	}
	return r.entries[len(r.entries)-1]
}

// F1 of the 8g-1 review: level 1's table is not the map Supported refers
// to. A later build that adds a type to Supported (its highest level) must
// not add it to level 1 as well.
func TestLevelOneIsNotSupported(t *testing.T) {
	before := maps.Clone(Levels[0])
	Supported[typeLevel2] = 1
	t.Cleanup(func() { delete(Supported, typeLevel2) })
	if !maps.Equal(Levels[0], before) {
		t.Fatalf("adding %s to Supported changed level 1's table", typeLevel2)
	}
	if _, ok := Levels[0][typeLevel2]; ok {
		t.Fatalf("level 1 holds %s", typeLevel2)
	}
}

// F1 of the 8g-1 review: level 1 means the same entry types and versions
// in every build, for ever. This list is written out here on purpose:
// never change it.
func TestLevelOneTableIsFrozen(t *testing.T) {
	want := map[string]int{
		"cluster.init":          1,
		"member.address":        1,
		"pending.create":        1,
		"pending.withdraw":      1,
		"pending.expire":        1,
		"member.join":           2,
		"member.promoted":       1,
		"member.removing":       2,
		"member.removed":        1,
		"member.key_add":        1,
		"member.key_done":       1,
		"member.api_key":        1,
		"user.create":           1,
		"user.update":           1,
		"user.password":         1,
		"user.rehash":           1,
		"user.delete":           1,
		"users.import":          1,
		"guest.reserve":         1,
		"guest.release":         1,
		"guest.add":             1,
		"guest.remove":          1,
		"member.maintenance":    1,
		"cluster.feature_level": 1,
	}
	if len(want) != 24 || !maps.Equal(Levels[0], want) {
		t.Fatalf("level 1's table is %v, want %v", Levels[0], want)
	}
}
