package internalapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/internalapi"
	"github.com/greenbeanorg/skep/internal/peercred"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeEngine is the drain and the key lookup.
type fakeEngine struct {
	drain   *tasks.Drain
	sets    []tasks.DrainActor
	cleared int

	maintenance    tasks.Maintenance
	maintenanceBy  []tasks.DrainActor
	maintenanceErr error
}

func (f *fakeEngine) SetDrain(_ context.Context, reason string, by tasks.DrainActor) (tasks.Drain, int, error) {
	f.sets = append(f.sets, by)
	d := tasks.Drain{Reason: reason, ExpiresAt: time.Date(2026, 11, 26, 12, 1, 0, 0, time.UTC)}
	f.drain = &d
	return d, 2, nil
}
func (f *fakeEngine) ClearDrain(_ context.Context, reason string, _ tasks.DrainActor) error {
	if !tasks.ValidDrainReason(reason) {
		return models.Invalid("reason")
	}
	if f.drain != nil && f.drain.Reason != reason {
		return &models.Error{Code: models.CodeDrainActive, Message: "active", Details: map[string]any{"reason": f.drain.Reason}}
	}
	f.drain, f.cleared = nil, f.cleared+1
	return nil
}
func (f *fakeEngine) CurrentDrain(context.Context) (tasks.Drain, bool, int) {
	if f.drain == nil {
		return tasks.Drain{}, false, 0
	}
	return *f.drain, true, 2
}
func (f *fakeEngine) SetMaintenance(_ context.Context, on bool, by tasks.DrainActor) (tasks.Maintenance, error) {
	if f.maintenanceErr != nil {
		return tasks.Maintenance{}, f.maintenanceErr
	}
	f.maintenanceBy = append(f.maintenanceBy, by)
	f.maintenance = tasks.Maintenance{}
	if on {
		f.maintenance = tasks.Maintenance{Enabled: true, Since: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), ChangedBy: by.Actor.Name}
	}
	return f.maintenance, nil
}
func (f *fakeEngine) CurrentMaintenance(context.Context) tasks.Maintenance { return f.maintenance }
func (f *fakeEngine) LookupKey(_ context.Context, key string) (tasks.Task, bool, error) {
	if key != "k-1" {
		return tasks.Task{}, false, nil
	}
	return tasks.Task{ID: "task-1", Type: "test.ok", Status: models.TaskSucceeded}, true, nil
}

const apiUID = 409

func tableHandler(eng *fakeEngine) http.Handler {
	return internalapi.NewHandler(&fakeBackend{}, internalapi.Options{Engine: eng, APIUIDs: []uint32{apiUID}, Logger: quiet()})
}

func callAs(h http.Handler, method, path string, peer *peercred.Cred, body string) *httptest.ResponseRecorder {
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, agentproto.Prefix+path, strings.NewReader(body))
	} else {
		req = httptest.NewRequest(method, agentproto.Prefix+path, nil)
	}
	agentproto.Caller{ActorID: "u-1", ActorName: "andy", RequestID: "req-1"}.SetHeaders(req.Header)
	if peer != nil {
		req = req.WithContext(internalapi.WithPeer(req.Context(), *peer))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// The table, pinned: a change to who may call the drain fails here and
// must be made on purpose. Every other operation is open to both.
func TestAgentOperationTable(t *testing.T) {
	rootOnly := map[string]bool{"drain-set": true, "drain-clear": true, "ha-clear": true}
	// No root override of the maintenance mode (step 8f-2, D16).
	apiOnly := map[string]bool{"maintenance-set": true}
	seen := map[string]bool{}
	for _, op := range internalapi.Operations {
		if seen[op.Method+" "+op.Path] || seen[op.Name] {
			t.Errorf("%s (%s %s) is twice in the table", op.Name, op.Method, op.Path)
		}
		seen[op.Method+" "+op.Path], seen[op.Name] = true, true
		want := [2]bool{!apiOnly[op.Name], !rootOnly[op.Name]}
		if [2]bool{op.Root, op.API} != want {
			t.Errorf("operation %+v is not in the reviewed table", op)
		}
	}
	// Six replication operations, root and API both (ADR 0014
	// amendment 2, D18), the check and the clear (amendment 3, D15,
	// D16), the status read (step 9a-2c, D1), and the three backup
	// operations (amendment 5, step 9a-3a), and the two set-aside
	// operations (amendment 6), and the backup status read (step 9a-3c,
	// D9), root and API both, and a move's four tasks, its two checks and
	// its rows (ADR 0014 amendment 9, D11), root and API both, and the
	// agent's lease (amendment 12, D10), root and API both, and the HA flags'
	// read and guest.ha.set (amendment 13), root and API both, and
	// guest.ha.clear, root alone.
	if len(internalapi.Operations) != 73 {
		t.Errorf("%d operations; the reviewed table has 73", len(internalapi.Operations))
	}
}

// D2: who may call what, driven from the table, for the operations this
// handler mounts (the core and the engine's): root, the API account and
// another UID. A refused caller never reaches the handler.
func TestAgentOperationsAdmitOnlyTheirCallers(t *testing.T) {
	h := tableHandler(&fakeEngine{})
	callers := []struct {
		name string
		uid  uint32
		may  func(internalapi.Operation) bool
	}{
		{"root", 0, func(o internalapi.Operation) bool { return o.Root }},
		{"skep", apiUID, func(o internalapi.Operation) bool { return o.API }},
		{"another user", 1001, func(internalapi.Operation) bool { return false }},
	}
	tested := 0
	for _, op := range internalapi.Operations {
		if op.Part != "" && op.Part != "engine" {
			continue
		}
		tested++
		path := strings.NewReplacer("{id}", "task-1", "{key}", "k-1").Replace(op.Path)
		body := ""
		if op.Method == http.MethodPost && op.Path == "/drain" {
			body = `{"reason":"upgrade"}`
		}
		if op.Method == http.MethodPut && op.Path == "/maintenance" {
			body = `{"enabled":true}`
		}
		for _, c := range callers {
			rec := callAs(h, op.Method, path, &peercred.Cred{UID: c.uid}, body)
			if c.may(op) == (rec.Code == http.StatusForbidden) {
				t.Errorf("%s as %s: %d %s", op.Name, c.name, rec.Code, rec.Body)
			}
		}
		if rec := callAs(h, op.Method, path, nil, body); rec.Code != http.StatusForbidden {
			t.Errorf("%s without a peer: %d", op.Name, rec.Code)
		}
	}
	if tested != 12 {
		t.Errorf("%d core and engine operations tested, want 12", tested)
	}
	// A path of the table with another method is a JSON 405; an unknown
	// path a 404.
	if rec := callAs(h, http.MethodPut, "/drain", &peercred.Cred{UID: 0}, ""); rec.Code != http.StatusMethodNotAllowed ||
		rec.Header().Get("Allow") != "GET, HEAD, POST, DELETE" || !strings.Contains(rec.Body.String(), "method_not_allowed") {
		t.Errorf("PUT /drain: %d %q %s", rec.Code, rec.Header().Get("Allow"), rec.Body)
	}
	if rec := callAs(h, http.MethodGet, "/nothing", &peercred.Cred{UID: 0}, ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown path: %d", rec.Code)
	}
}

// V6 (HTTP part) and D3: the API account's UID is refused on POST and
// DELETE /drain whatever its headers say; root sets and clears; GET is
// open to both; the answer carries the reason, the expiry and the
// unfinished tasks.
func TestDrainRoutes(t *testing.T) {
	eng := &fakeEngine{}
	h := tableHandler(eng)
	skep := &peercred.Cred{UID: apiUID}
	for _, m := range []string{http.MethodPost, http.MethodDelete} {
		rec := callAs(h, m, "/drain", skep, `{"reason":"upgrade"}`)
		var e models.ErrorResponse
		if rec.Code != http.StatusForbidden || json.Unmarshal(rec.Body.Bytes(), &e) != nil || e.Error.Code != "forbidden" {
			t.Fatalf("%s as skep: %d %s", m, rec.Code, rec.Body)
		}
	}
	if len(eng.sets) != 0 || eng.cleared != 0 {
		t.Fatal("a refused caller reached the engine")
	}
	rec := callAs(h, http.MethodPost, "/drain", &peercred.Cred{UID: 0}, `{"reason":"upgrade"}`)
	var st internalapi.DrainStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &st) != nil || st.Reason != "upgrade" || st.ExpiresAt == nil || st.UnfinishedTasks != 2 {
		t.Fatalf("set as root: %d %s", rec.Code, rec.Body)
	}
	if eng.sets[0].PeerUID != 0 || eng.sets[0].Actor.Name != "andy" || eng.sets[0].RequestID != "req-1" {
		t.Errorf("drain actor: %+v", eng.sets[0])
	}
	if rec := callAs(h, http.MethodPost, "/drain", &peercred.Cred{UID: 0}, `{"reason":"upgrade","x":1}`); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", rec.Code)
	}
	if rec := callAs(h, http.MethodGet, "/drain", skep, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"reason":"upgrade"`) {
		t.Errorf("GET as skep: %d %s", rec.Code, rec.Body)
	}
	// D1 of step 8f-1: exactly one query parameter, reason; another
	// reason's drain is refused and stays.
	for _, q := range []string{"", "?reason=", "?reason=maintenance", "?reason=upgrade&reason=upgrade", "?reason=upgrade&x=1", "?x=1",
		"?reason=upgrade;x=1", "?reason=upgrade&%zz", "?reason=Upgrade"} {
		if rec := callAs(h, http.MethodDelete, "/drain"+q, &peercred.Cred{UID: 0}, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("DELETE %q: %d %s", q, rec.Code, rec.Body)
		}
	}
	if rec := callAs(h, http.MethodDelete, "/drain?reason=join", &peercred.Cred{UID: 0}, ""); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "drain_active") || !strings.Contains(rec.Body.String(), `"reason":"upgrade"`) {
		t.Errorf("DELETE of another reason: %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(h, http.MethodDelete, "/drain?reason=upgrade", skep, ""); rec.Code != http.StatusForbidden {
		t.Errorf("DELETE with a reason as skep: %d", rec.Code)
	}
	if eng.cleared != 0 || eng.drain == nil {
		t.Fatal("a refused clear changed the drain")
	}
	for range 2 { // the second clear finds no drain and answers the same
		if rec := callAs(h, http.MethodDelete, "/drain?reason=upgrade", &peercred.Cred{UID: 0}, ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "reason") {
			t.Errorf("DELETE as root: %d %s", rec.Code, rec.Body)
		}
	}
	// D7: the task by idempotency key, 404 without one.
	if rec := callAs(h, http.MethodGet, "/tasks/by-key/k-1", skep, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"task-1"`) {
		t.Errorf("by-key: %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(h, http.MethodGet, "/tasks/by-key/k-2", skep, ""); rec.Code != http.StatusNotFound {
		t.Errorf("by-key unknown: %d", rec.Code)
	}
	if rec := callAs(h, http.MethodPost, "/tasks/task-1/cancel", skep, ""); rec.Code != http.StatusOK {
		t.Errorf("cancel beside by-key: %d %s", rec.Code, rec.Body)
	}
}

// D16 of step 8f-2: the API account sets and clears, root is refused
// whatever it sends, both read; the body is decoded strictly; a failed
// store write is an error.
func TestMaintenanceRoutes(t *testing.T) {
	eng := &fakeEngine{}
	h := tableHandler(eng)
	skep, root := &peercred.Cred{UID: apiUID}, &peercred.Cred{UID: 0}
	for _, b := range []string{`{"enabled":true}`, `{"enabled":false}`} {
		rec := callAs(h, http.MethodPut, "/maintenance", root, b)
		if eb := (models.ErrorResponse{}); rec.Code != http.StatusForbidden || json.Unmarshal(rec.Body.Bytes(), &eb) != nil || eb.Error.Code != "forbidden" {
			t.Fatalf("set as root: %d %s", rec.Code, rec.Body)
		}
	}
	for _, b := range []string{"", "{}", `{"enabled":null}`, `{"enabled":"true"}`, `{"enabled":1}`, `{"enabled":true,"by":"x"}`,
		`{"enabled":true}{"enabled":false}`, `{"enabled":true}x`, `[true]`, `true`} {
		if rec := callAs(h, http.MethodPut, "/maintenance", skep, b); rec.Code != http.StatusBadRequest {
			t.Errorf("body %q: %d %s", b, rec.Code, rec.Body)
		}
	}
	if len(eng.maintenanceBy) != 0 {
		t.Fatal("a refused request reached the engine")
	}
	for _, peer := range []*peercred.Cred{skep, root} {
		if rec := callAs(h, http.MethodGet, "/maintenance", peer, ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":false}` {
			t.Errorf("GET: %d %s", rec.Code, rec.Body)
		}
	}
	rec := callAs(h, http.MethodPut, "/maintenance", skep, `{"enabled":true}`)
	want := `{"enabled":true,"since":"2026-12-01T12:00:00Z","changed_by":"andy"}`
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("set as skep: %d %s", rec.Code, rec.Body)
	}
	if by := eng.maintenanceBy[0]; by.PeerUID != apiUID || by.Actor.Name != "andy" || by.RequestID != "req-1" {
		t.Errorf("actor: %+v", by)
	}
	if rec := callAs(h, http.MethodGet, "/maintenance", root, ""); strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("GET as root: %s", rec.Body)
	}
	if rec := callAs(h, http.MethodPut, "/maintenance", skep, `{"enabled":false}`); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":false}` {
		t.Errorf("clear: %d %s", rec.Code, rec.Body)
	}
	eng.maintenanceErr = errors.New("disk full")
	if rec := callAs(h, http.MethodPut, "/maintenance", skep, `{"enabled":true}`); rec.Code != http.StatusInternalServerError {
		t.Errorf("failed write: %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(h, http.MethodDelete, "/maintenance", skep, ""); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD, PUT" {
		t.Errorf("DELETE: %d %q", rec.Code, rec.Header().Get("Allow"))
	}
}

// The documented table is the code's.
func TestDocumentedAgentOperationTable(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "architecture", "overview.md"))
	if err != nil {
		t.Fatal(err)
	}
	yn := map[bool]string{true: "yes", false: "no"}
	rows := 0
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "| `") && strings.Contains(line, " "+agentproto.Prefix+"/") {
			rows++
		}
	}
	if rows != len(internalapi.Operations) {
		t.Errorf("the document lists %d operations, the code has %d", rows, len(internalapi.Operations))
	}
	for _, op := range internalapi.Operations {
		row := "| `" + op.Name + "` | `" + op.Method + " " + agentproto.Prefix + op.Path + "` | " + yn[op.Root] + " | " + yn[op.API] + " |"
		if !strings.Contains(string(b), row) {
			t.Errorf("docs/architecture/overview.md lacks the row %q", row)
		}
	}
}
