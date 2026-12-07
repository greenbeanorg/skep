package clusterstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

// typeLevel3 exists only in tests (step 8g-1, D20, as level 2 until step
// 9a-1 made level 2 real): the entry type of a test-only feature level 3.
const typeLevel3 = "test.level3"

// withLevel3 gives machines created until the test ends a level table
// with a level 3 that adds typeLevel3. Machines created before keep theirs.
func withLevel3(t *testing.T) {
	t.Helper()
	old := Levels
	three := maps.Clone(old[len(old)-1])
	three[typeLevel3] = 1
	Levels = append(slices.Clone(old), three)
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

// D1, D2 (step 8g-1, amended by step 9a-1, D1): this build's table has
// levels 1 and 2; Supported is level 2's table; on a new cluster every type
// and version of level 1 is allowed, cluster.feature_level version 1
// included, so no existing log is applied differently.
func TestLevelsOfThisBuild(t *testing.T) {
	if MaxFeatureLevel() != 2 || len(Levels) != 2 || Supported[TypeClusterFeatureLevel] != 1 || !maps.Equal(Supported, Levels[1]) {
		t.Fatalf("levels %d, feature_level %d", len(Levels), Supported[TypeClusterFeatureLevel])
	}
	m := New()
	m.Apply(1, initEntry(t, "init"))
	if m.View().FeatureLevel != 1 || m.MaxFeatureLevel() != 2 {
		t.Fatalf("level %d, max %d", m.View().FeatureLevel, m.MaxFeatureLevel())
	}
	for typ, max := range Levels[0] {
		for v := 1; v <= max; v++ {
			if !m.MayWrite(typ, v) || m.WriteRefusal(typ, v) != nil {
				t.Errorf("%s version %d is not allowed at level 1", typ, v)
			}
		}
		if m.MayWrite(typ, max+1) || m.MayWrite(typ, 0) {
			t.Errorf("%s: a version outside the table is allowed", typ)
		}
	}
	if m.MayWrite(typeLevel3, 1) {
		t.Fatal("an unknown type is allowed")
	}
}

// D3, D4, D20 (step 8g-1, on a test-only level 3 since step 9a-1): before
// a raise to 3 the level-3 type is refused by MayWrite and at apply; the
// raise's rules in order; after it the type is written.
func TestRaiseToATestLevel(t *testing.T) {
	withLevel3(t)
	m := New()
	rec := &levelAudit{}
	m.SetAuditWriter(rec)
	m.Apply(1, initEntry(t, "init"))
	err := m.WriteRefusal(typeLevel3, 1)
	if m.MayWrite(typeLevel3, 1) || !errors.Is(err, ErrRefused) || RefusalCode(err) != CodeInvalid ||
		!strings.Contains(err.Error(), "this cluster's feature level 1 does not allow test.level3 version 1; raise it first") {
		t.Fatalf("before the raise: %v", err)
	}
	r := m.Apply(2, rawEntry(t, typeLevel3, "t-1", `{}`))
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
	if r := m.Apply(11, levelEntry(t, "fl-3", 3)); r.Err != nil || r.Unchanged || m.View().FeatureLevel != 3 {
		t.Fatalf("raise: %+v", r)
	}
	if a := rec.last(); a.Type != TypeClusterFeatureLevel || a.FeatureLevel != 3 || a.At != 77 || a.Outcome != "applied" {
		t.Fatalf("audit %+v", a)
	}
	if !m.MayWrite(typeLevel3, 1) {
		t.Fatal("not allowed after the raise")
	}
	if r := m.Apply(12, rawEntry(t, typeLevel3, "t-2", `{}`)); r.Err != nil {
		t.Fatalf("after the raise: %v", r.Err)
	}
	// Lower: refused. The same level again: unchanged. A duplicate.
	if r := m.Apply(13, levelEntry(t, "fl-1b", 2)); !errors.Is(r.Err, ErrRefused) || !strings.Contains(r.Err.Error(), "feature levels only go up") {
		t.Fatalf("lower: %v", r.Err)
	}
	if r := m.Apply(14, levelEntry(t, "fl-3b", 3)); r.Err != nil || !r.Unchanged {
		t.Fatalf("again: %+v", r)
	}
	if r := m.Apply(15, levelEntry(t, "fl-3", 3)); !r.Duplicate {
		t.Fatalf("duplicate: %+v", r)
	}
	// D13: the snapshot is format 10 (step 9a-1) and carries the level; a
	// machine of the same table restores it; one whose build stops at
	// level 2 refuses.
	snap, err := m.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(snap, &s); err != nil || s.Format != 10 || s.FeatureLevel != 3 {
		t.Fatalf("snapshot %s", snap)
	}
	n := New()
	if err := n.Restore(bytes.NewReader(snap)); err != nil || n.View().FeatureLevel != 3 || !n.MayWrite(typeLevel3, 1) {
		t.Fatalf("restore: %v", err)
	}
	old := New()
	old.levels = Levels[:2]
	if err := old.Restore(bytes.NewReader(snap)); err == nil || !strings.Contains(err.Error(), "feature level 3; this build supports feature levels up to 2") {
		t.Fatalf("restored by a build of level 1: %v", err)
	}
}

// D3 (step 8g-1; step 9a-1, D14): a build whose highest level is 1 (the
// table of the builds before step 9a-1) stops at a raise to 2 (stop, never
// skip), applies nothing after it, and takes no snapshot; this build stops
// at a raise to 3.
func TestABuildOfLevelOneStallsAtLevelTwo(t *testing.T) {
	this := New()
	this.Apply(1, initEntry(t, "init"))
	if r := this.Apply(2, levelEntry(t, "fl-3", 3)); !errors.Is(r.Err, ErrStalled) ||
		!strings.Contains(this.View().Stalled.Reason, "the cluster's feature level becomes 3; this build supports feature levels up to 2") {
		t.Fatalf("this build at 3: %v", r.Err)
	}
	m := New()
	m.levels = Levels[:1]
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
	Supported[typeLevel3] = 1
	t.Cleanup(func() { delete(Supported, typeLevel3) })
	if !maps.Equal(Levels[0], before) {
		t.Fatalf("adding %s to Supported changed level 1's table", typeLevel3)
	}
	if _, ok := Levels[0][typeLevel3]; ok || Levels[1][typeLevel3] != 0 {
		t.Fatalf("level 1 or 2 holds %s", typeLevel3)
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
