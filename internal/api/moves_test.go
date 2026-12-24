package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/pkg/models"
)

const testMoveID = "e1f2a3b4-0000-4000-8000-0000000000a1"

// fakeMoves is the mover as the handler sees it; rec, when set, records
// each call as an agent call would be.
type fakeMoves struct {
	mu         sync.Mutex
	calls      []string
	rec        func(ctx context.Context, op, id string)
	err        error
	activating map[string]bool
	gotReq     models.MoveRequest
}

func (f *fakeMoves) note(ctx context.Context, op, id string) {
	f.mu.Lock()
	f.calls = append(f.calls, op+" "+id)
	f.mu.Unlock()
	if f.rec != nil {
		f.rec(ctx, op, id)
	}
}

func (f *fakeMoves) Start(ctx context.Context, kind, id string, req models.MoveRequest) (models.MoveStarted, error) {
	f.note(ctx, "move.start", id)
	f.mu.Lock()
	f.gotReq = req
	f.mu.Unlock()
	return models.MoveStarted{MoveID: testMoveID, GuestID: id, To: req.To, MediaDropped: []string{}}, f.err
}
func (f *fakeMoves) Show(ctx context.Context, kind, id string) (models.MoveView, error) {
	f.note(ctx, "move.show", id)
	return models.MoveView{GuestID: id}, f.err
}
func (f *fakeMoves) Abort(ctx context.Context, kind, id, moveID string) (models.MoveAbortStarted, error) {
	f.note(ctx, "move.abort", id)
	return models.MoveAbortStarted{MoveID: moveID, GuestID: id}, f.err
}
func (f *fakeMoves) Activating(_ context.Context, id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.activating[id]
}

// moveBody is a valid body of a move route, "" for a GET.
func moveBody(method, path string) string {
	switch {
	case method == http.MethodPost && strings.HasSuffix(path, "/move"):
		return `{"to":"star"}`
	case method == http.MethodPost && strings.HasSuffix(path, "/move/abort"):
		return `{"move_id":"` + testMoveID + `"}`
	}
	return ""
}

// V10 (D29): the move routes, their permissions and bodies, their codes,
// and the audit of a write.
func TestMoveRoutes(t *testing.T) {
	e := shared(t)
	mv := &fakeMoves{activating: map[string]bool{}}
	h := NewHandler(Options{Backend: newRecAgent(fwSelf), Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access,
		Logger: quietLog(), Moves: mv})
	for _, kind := range []string{"vms", "containers"} {
		base := Prefix + "/" + kind + "/" + fwGuest + "/move"
		rec := e.serve(h, request{method: http.MethodPost, path: base, role: auth.RoleAdmin, body: `{"to":"star","discard_snapshots":true}`})
		if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), testMoveID) || !mv.gotReq.DiscardSnapshots {
			t.Fatalf("%s start: %d %s", kind, rec.Code, rec.Body)
		}
		for _, body := range []string{`{}`, `{"to":""}`, `{"to":"star","x":1}`} {
			if rec := e.serve(h, request{method: http.MethodPost, path: base, role: auth.RoleAdmin, body: body}); rec.Code != http.StatusBadRequest {
				t.Errorf("%s start %s: %d", kind, body, rec.Code)
			}
		}
		if rec := e.serve(h, request{method: http.MethodPost, path: base + "/abort", role: auth.RoleAdmin, body: `{"move_id":"x"}`}); rec.Code != http.StatusBadRequest {
			t.Errorf("%s abort with a bad ID: %d", kind, rec.Code)
		}
		if rec := e.serve(h, request{method: http.MethodPost, path: base + "/abort", role: auth.RoleAdmin, body: moveBody(http.MethodPost, base+"/abort")}); rec.Code != http.StatusAccepted {
			t.Errorf("%s abort: %d %s", kind, rec.Code, rec.Body)
		}
		if rec := e.serve(h, request{method: http.MethodGet, path: base, role: auth.RoleViewer}); rec.Code != http.StatusOK {
			t.Errorf("%s show as a viewer: %d %s", kind, rec.Code, rec.Body)
		}
		// A viewer may not move or abort.
		for _, p := range []string{base, base + "/abort"} {
			if rec := e.serve(h, request{method: http.MethodPost, path: p, role: auth.RoleViewer, body: moveBody(http.MethodPost, p)}); rec.Code != http.StatusForbidden {
				t.Errorf("%s as a viewer: %d", p, rec.Code)
			}
		}
	}
	// A refusal is 409 with its reason, and audited denied.
	mv.err = models.MoveRefused(models.ReasonNotTarget, "a guest moves only to its replication target", nil)
	rec := e.serve(h, request{method: http.MethodPost, path: Prefix + "/vms/" + fwGuest + "/move", role: auth.RoleAdmin, body: `{"to":"smith"}`})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"reason":"not_target"`) {
		t.Fatalf("refusal: %d %s", rec.Code, rec.Body)
	}
	if n := e.auditCount(t, "action = ? AND outcome = ? AND details LIKE ?", actionMove, "denied", `%"error_code":"move_refused"%`); n == 0 {
		t.Error("the refusal was not audited denied")
	}
	mv.err = models.ActivationRefused(models.ReasonMACInUse, "a MAC address is in use", nil)
	rec = e.serve(h, request{method: http.MethodPost, path: Prefix + "/vms/" + fwGuest + "/move", role: auth.RoleAdmin, body: `{"to":"star"}`})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), models.CodeActivationRefused) {
		t.Fatalf("activation refusal: %d %s", rec.Code, rec.Body)
	}
}

// noGuests is an agent that holds no guest.
type noGuests struct{ *recAgent }

func (noGuests) VM(context.Context, string) (models.VM, error) {
	return models.VM{}, models.ErrNotFound
}
func (noGuests) Container(context.Context, string) (models.Container, error) {
	return models.Container{}, models.ErrNotFound
}

// V10 (D30): a guest this node owns with its activation pending is 409
// resource_busy, reason activating, never 404; any other missing guest is
// still 404.
func TestReadDuringActivation(t *testing.T) {
	e := shared(t)
	mv := &fakeMoves{activating: map[string]bool{fwGuest: true}}
	h := NewHandler(Options{Backend: noGuests{newRecAgent(fwSelf)}, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access,
		Logger: quietLog(), Moves: mv})
	for _, p := range []string{"/vms/" + fwGuest, "/containers/" + fwGuest} {
		rec := e.serve(h, request{method: http.MethodGet, path: Prefix + p, role: auth.RoleAdmin})
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"reason":"activating"`) {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Body)
		}
	}
	other := "f0000000-0000-4000-8000-0000000000ff"
	if rec := e.serve(h, request{method: http.MethodGet, path: Prefix + "/vms/" + other, role: auth.RoleAdmin}); rec.Code != http.StatusNotFound {
		t.Errorf("another guest: %d", rec.Code)
	}
}
