package clusterstate

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Step 8g-2, D29 (l): the transforms are reached from no code of this
// package but their own file: no entry type, and so no Apply, calls them.
func TestTransformsUnreachableFromApply(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "recover.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Recovered" || sel.Sel.Name == "Restored") {
				t.Errorf("%s: %s calls a transform", fset.Position(sel.Pos()), f)
			}
			return true
		})
	}
}

func transformMachine(t *testing.T) *Machine {
	t.Helper()
	m := New()
	apply := func(i uint64, typ, op string, data any) {
		e, err := NewEntry(typ, op, ActorSystem, nodeA, data)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := e.Encode()
		if r := m.Apply(i, raw); r.Err != nil {
			t.Fatalf("%s: %v", typ, r.Err)
		}
	}
	apply(1, TypeClusterInit, "init", ClusterInit{ClusterID: clusterA, Member: Member{ID: nodeA, Name: "smith", Address: "10.0.0.1:8444", Pin: pinA, State: StateMember}})
	apply(2, TypePendingCreate, "p-b", PendingCreate{NodeID: nodeB, Name: "langrishe", Address: "10.0.0.2:8444", Pin: pinB, ExpiresAt: 1 << 40})
	apply(3, TypeMemberJoin, "j-b", MemberJoin{NodeID: nodeB, Pin: pinB, At: 1})
	return m
}

// Recover's transform sets the epoch and a dropped joining member to
// member, and nothing else; run twice it gives the same state. Restore's
// gives a new cluster ID, the epoch + 1, this node's new pin and address,
// and no pending entry.
func TestTransforms(t *testing.T) {
	m := transformMachine(t)
	before, _ := m.Snapshot()
	if j := m.Recovered(2, []string{nodeB}); len(j) != 1 || j[0] != nodeB {
		t.Fatalf("joining: %v", j)
	}
	once, _ := m.Snapshot()
	if j := m.Recovered(2, []string{nodeB}); len(j) != 0 {
		t.Fatalf("second run: %v", j)
	}
	twice, _ := m.Snapshot()
	if string(once) != string(twice) || string(once) == string(before) {
		t.Fatal("the recover transform is not repeatable")
	}
	v := m.View()
	if mem, _ := m.Member(nodeB); v.Epoch != 2 || mem.State != StateMember || v.AppliedIndex != 3 || len(v.Members) != 2 {
		t.Fatalf("after recover: %+v", v)
	}
	if mb := m.Membership(); mb.Epoch != 2 || mb.Index != 3 || len(mb.Members) != 2 {
		t.Fatalf("membership: %+v", mb)
	}
	r := transformMachine(t)
	e, _ := NewEntry(TypePendingCreate, "p-c", ActorSystem, nodeA, PendingCreate{NodeID: nodeC, Name: "star", Address: "10.0.0.3:8444", Pin: pinC, ExpiresAt: 1 << 40})
	raw, _ := e.Encode()
	r.Apply(4, raw)
	if err := r.Restored(nodeC, nodeB, pinC, ""); err == nil {
		t.Fatal("restored onto a joining member")
	}
	if err := r.Restored(nodeC, nodeA, pinC, "10.0.0.9:8444"); err != nil {
		t.Fatal(err)
	}
	rv := r.View()
	self, _ := r.Member(nodeA)
	b, _ := r.Member(nodeB)
	if rv.ClusterID != nodeC || rv.Epoch != 2 || len(rv.Pendings) != 0 || rv.AppliedIndex != 4 || self.Pin != pinC ||
		self.Address != "10.0.0.9:8444" || b.State != StateMember {
		t.Fatalf("after restore: %+v %+v", rv, self)
	}
}

// Refusal answers what Apply would, and changes nothing.
func TestRefusalChangesNothing(t *testing.T) {
	m := transformMachine(t)
	before, _ := m.Snapshot()
	e, _ := NewEntry(TypeMemberRemoving, "r-a", ActorSystem, nodeA, MemberRemoving{NodeID: nodeA, ForgetGuests: []string{}})
	if err := m.Refusal(e); err == nil || !strings.Contains(err.Error(), "is joining") {
		t.Fatalf("removal while langrishe joins: %v", err)
	}
	m.Recovered(2, []string{nodeB})
	e2, _ := NewEntry(TypeMemberRemoving, "r-b", ActorSystem, nodeA, MemberRemoving{NodeID: nodeB, ForgetGuests: []string{}})
	if err := m.Refusal(e2); err != nil {
		t.Fatalf("removal of the dropped member: %v", err)
	}
	after, _ := m.Snapshot()
	if string(before) == string(after) {
		t.Fatal("the transform did not change the state")
	}
	if mem, _ := m.Member(nodeB); mem.State != StateMember {
		t.Fatal("Refusal changed the state")
	}
}
