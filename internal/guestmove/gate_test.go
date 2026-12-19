package guestmove

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// taskTypes reads every task type constant of pkg/models (Task... = "a.b").
func taskTypes(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../../pkg/models/*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			vs, ok := n.(*ast.ValueSpec)
			if !ok || len(vs.Values) != len(vs.Names) {
				return true
			}
			for i, name := range vs.Names {
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING || !strings.HasPrefix(name.Name, "Task") || strings.HasSuffix(name.Name, "Resource") {
					continue
				}
				v, _ := strconv.Unquote(lit.Value)
				if strings.Contains(v, ".") {
					out = append(out, v)
				}
			}
			return true
		})
	}
	return out
}

// V4 (D10): every task type is in the gate's table.
func TestGateTableComplete(t *testing.T) {
	types := taskTypes(t)
	if len(types) < 30 {
		t.Fatalf("read only %d task types", len(types))
	}
	for _, typ := range types {
		if _, ok := GateClasses[typ]; !ok {
			t.Errorf("the task type %s is in no row of the gate's table", typ)
		}
	}
}

// V4 (D10): the gate, every task type against each row state.
func TestGateTable(t *testing.T) {
	ctx := context.Background()
	n := newNode(t, "smith")
	other := "e1f2a3b4-0000-4000-8000-0000000000a2"
	for _, state := range []string{"", models.MoveLeaving, models.MoveActivating, models.MoveConverting} {
		_ = n.moves.Delete(ctx, jailID, moveID, models.MoveLeaving)
		_ = n.moves.Delete(ctx, jailID, moveID, models.MoveActivating)
		_ = n.moves.Delete(ctx, jailID, moveID, models.MoveConverting)
		if state != "" {
			if err := n.moves.Insert(ctx, database.MoveRow{GuestID: jailID, Kind: "container", State: state, MoveID: moveID,
				ClusterID: clusterID, Since: time.Now()}); err != nil {
				t.Fatal(err)
			}
		}
		for typ, class := range GateClasses {
			for _, res := range []string{"container", "replication", "backup", "template"} {
				for _, mv := range []string{"", moveID, other} {
					payload, _ := json.Marshal(map[string]string{"move_id": mv})
					err := n.svc.Gate(ctx, tasks.Request{Type: typ, ResourceType: res, ResourceID: jailID, Payload: payload})
					allowed := state == "" || res == "template" ||
						(class == classMove && mv == moveID) ||
						(class == classStop && state == models.MoveLeaving) ||
						(class == classReplicate && state == models.MoveLeaving && mv == moveID)
					if allowed != (err == nil) {
						t.Errorf("state %q, %s on %s with move %q: %v (class %s)", state, typ, res, mv, err, class)
					}
					if err != nil {
						wantRefusal(t, err, models.CodeResourceBusy, models.ReasonMoving)
					}
				}
			}
		}
	}
}
