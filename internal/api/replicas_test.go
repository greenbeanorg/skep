package api

import (
	"net/http"
	"slices"
	"testing"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/pkg/models"
)

// V8, V10 (step 9a-2c, D15, D16): a viewer lists and cannot discard; a
// discard without quorum is refused before the replication service; a
// refusal submits nothing and is audited; an accepted discard answers 202
// and its access-audit entry names the replica and the user.
func TestReplicaRoutes(t *testing.T) {
	e := shared(t)
	quorum := true
	repl := &fakeRepl{}
	h := NewHandler(Options{Backend: newRecAgent(fwSelf), Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access,
		Logger: quietLog(), Replication: repl, Quorum: func() bool { return quorum }})
	const id = "eeeeeeee-0000-4000-8000-00000000c0de"
	if rec := e.serve(h, request{method: http.MethodGet, path: Prefix + "/replicas", role: auth.RoleViewer}); rec.Code != 200 {
		t.Fatalf("viewer lists: %d %s", rec.Code, rec.Body)
	}
	if got := repl.take(); !slices.Equal(got, []string{"NodeReplicas"}) {
		t.Fatalf("list: %v", got)
	}
	for _, role := range []string{auth.RoleViewer, auth.RoleOperator} {
		if rec := e.serve(h, request{method: http.MethodDelete, path: Prefix + "/replicas/" + id, role: role}); rec.Code != 403 {
			t.Fatalf("%s discards: %d", role, rec.Code)
		}
	}
	quorum = false
	if rec := e.serve(h, request{method: http.MethodDelete, path: Prefix + "/replicas/" + id, role: auth.RoleAdmin}); rec.Code != 503 {
		t.Fatalf("no quorum: %d %s", rec.Code, rec.Body)
	}
	if got := repl.take(); len(got) != 0 {
		t.Fatalf("calls without quorum or permission: %v", got)
	}
	quorum = true
	repl.err = models.ReplicationRefused(models.ReasonInUse, "this node is the guest's replication target", nil)
	if rec := e.serve(h, request{method: http.MethodDelete, path: Prefix + "/replicas/" + id, role: auth.RoleAdmin}); rec.Code != 409 {
		t.Fatalf("in use: %d %s", rec.Code, rec.Body)
	}
	if e.auditCount(t, "resource_id = ? AND action = ? AND outcome = 'failure' AND details LIKE ?", id, ActionReplicaDiscard, "%in_use%") != 1 &&
		e.auditCount(t, "resource_id = ? AND action = ? AND outcome = 'failure'", id, ActionReplicaDiscard) != 1 {
		t.Fatal("the refusal is not audited")
	}
	repl.err = nil
	rec := e.serve(h, request{method: http.MethodDelete, path: Prefix + "/replicas/" + id, role: auth.RoleAdmin})
	if rec.Code != 202 {
		t.Fatalf("discard: %d %s", rec.Code, rec.Body)
	}
	if e.auditCount(t, "resource_id = ? AND action = ? AND outcome = 'success' AND actor_id = ? AND details LIKE ? AND details LIKE ? AND details LIKE ?",
		id, ActionReplicaDiscard, e.ids[auth.RoleAdmin], "%\"task_id\":\"discard-1\"%", "%\"origin\":\"n-1\"%", "%\"bytes\":7%") != 1 {
		t.Fatal("the discard's audit entry")
	}
	if rec := e.serve(h, request{method: http.MethodDelete, path: Prefix + "/replicas/a%21b", role: auth.RoleAdmin}); rec.Code != 400 {
		t.Fatalf("bad ID: %d", rec.Code)
	}
}
