package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	fwSelf  = "a1a1a1a1-0000-4000-8000-00000000000a" // smith, this node
	fwStar  = "b2b2b2b2-0000-4000-8000-00000000000b"
	fwJoin  = "c3c3c3c3-0000-4000-8000-00000000000c"
	fwGuest = "dddddddd-0000-4000-8000-00000000000d"
	fwTask  = "eeeeeeee-0000-4000-8000-00000000000e"
	fwSnap  = "ffffffff-0000-4000-8000-00000000000f"
)

// fakeForwarding is the origin's forwarding: a fixed peer list, guest
// owners, and a recorded Forward.
type fakeForwarding struct {
	mu     sync.Mutex
	ans    peerapi.PeersAnswer
	fresh  bool
	owners map[string]peerapi.GuestOwnerAnswer
	sent   []forward.Request
	to     []peerapi.Peer
	res    forward.Result
}

func newFakeForwarding() *fakeForwarding {
	return &fakeForwarding{fresh: true, owners: map[string]peerapi.GuestOwnerAnswer{}, res: forward.Result{Status: 202,
		Header: http.Header{"Content-Type": {"application/json"}, "X-Other": {"x"}}, Body: []byte(`{"id":"remote"}`)},
		ans: peerapi.PeersAnswer{ClusterID: "c", NodeID: fwSelf, NodeName: "smith", Current: true, Peers: []peerapi.Peer{
			{NodeID: fwSelf, Name: "smith", State: "member", APIPin: "sha256:1", RaftServer: true},
			{NodeID: fwStar, Name: "star", State: "member", APIPin: "sha256:2", RaftServer: true},
			{NodeID: fwJoin, Name: "blazanov", State: "joining", RaftServer: false},
		}}}
}

func (f *fakeForwarding) PeersNow() (peerapi.PeersAnswer, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ans, f.fresh
}

func (f *fakeForwarding) GuestOwner(_ context.Context, id string) (peerapi.GuestOwnerAnswer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a, ok := f.owners[id]; ok {
		return a, nil
	}
	return peerapi.GuestOwnerAnswer{}, nil
}

func (f *fakeForwarding) Forward(_ context.Context, p peerapi.Peer, req forward.Request) forward.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent, f.to = append(f.sent, req), append(f.to, p)
	return f.res
}

func (f *fakeForwarding) OpenStream(ctx context.Context, p peerapi.Peer, req forward.Request) (*websocket.Conn, forward.Result) {
	return nil, f.Forward(ctx, p, req)
}

func (f *fakeForwarding) Streams() *forward.Streams { return forward.NewStreams() }

func (f *fakeForwarding) PeerHasKey(string, string) bool { return true }

func (f *fakeForwarding) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

// localGuests is this node's agent: it answers every guest as its own and
// records the caller.
type localGuests struct {
	noContainers
	noVMs
	mu     sync.Mutex
	caller agentproto.Caller
	calls  int
}

func (l *localGuests) record(ctx context.Context) {
	l.mu.Lock()
	l.caller, _ = agentproto.CallerFrom(ctx)
	l.calls++
	l.mu.Unlock()
}

func (l *localGuests) Container(ctx context.Context, id string) (models.Container, error) {
	l.record(ctx)
	return models.Container{ID: id, Name: "local"}, nil
}

func (l *localGuests) ContainerAction(ctx context.Context, id string, _ models.ContainerAction) (models.Task, error) {
	l.record(ctx)
	return models.Task{ID: fwTask, NodeID: fwSelf, Type: "container.stop"}, nil
}

func (l *localGuests) VM(ctx context.Context, id string) (models.VM, error) {
	l.record(ctx)
	return models.VM{ID: id, Name: "local"}, nil
}

type fwRig struct {
	e      *env
	f      *fakeForwarding
	agent  *localGuests
	tasks  *fakeBackend
	h      http.Handler
	quorum bool
}

func newFwRig(t *testing.T, e *env) *fwRig {
	r := &fwRig{e: e, f: newFakeForwarding(), agent: &localGuests{}, quorum: true,
		tasks: &fakeBackend{task: models.TaskDetail{Task: models.Task{ID: fwTask, NodeID: fwSelf, Status: models.TaskSucceeded}}}}
	r.h = NewHandler(Options{Backend: r.tasks, Containers: r.agent, VMs: r.agent, Auth: e.authn, Users: e.users, Audit: e.access,
		AuditLog: e.access, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Forward: r.f, Quorum: func() bool { return r.quorum }})
	return r
}

// d1Guest, d1Node and d1Path are the forwardable routes of step 8e-2a's D1,
// by scope, the six of step 8e-1 included.
var (
	d1Guest = []string{
		"GET /vms/{id}", "POST /vms/{id}/actions", "PUT /vms/{id}", "DELETE /vms/{id}", "GET /vms/{id}/snapshots",
		"POST /vms/{id}/snapshots", "GET /vms/{id}/snapshots/{sid}", "DELETE /vms/{id}/snapshots/{sid}",
		"POST /vms/{id}/snapshots/{sid}/rollback", "POST /vms/{id}/clone", "GET /vms/{id}/console/serial",
		"GET /containers/{id}", "POST /containers/{id}/actions", "PUT /containers/{id}", "DELETE /containers/{id}",
		"GET /containers/{id}/console-log", "GET /containers/{id}/snapshots", "POST /containers/{id}/snapshots",
		"GET /containers/{id}/snapshots/{sid}", "DELETE /containers/{id}/snapshots/{sid}",
		"POST /containers/{id}/snapshots/{sid}/rollback", "POST /containers/{id}/clone",
		// Replication between nodes (step 9a-2b, D17).
		"GET /vms/{id}/replication", "PUT /vms/{id}/replication", "POST /vms/{id}/replication/run",
		"GET /containers/{id}/replication", "PUT /containers/{id}/replication", "POST /containers/{id}/replication/run",
		// A guest's backup (step 9a-3a, D20).
		"POST /vms/{id}/backups", "POST /containers/{id}/backups",
		// A guest's daily backup job (step 9a-3c, D23, D24).
		"GET /vms/{id}/backup-job", "PUT /vms/{id}/backup-job", "GET /containers/{id}/backup-job", "PUT /containers/{id}/backup-job",
		// HA of a guest (ADR 0014 amendment 13, D16).
		"GET /vms/{id}/ha", "PUT /vms/{id}/ha", "GET /containers/{id}/ha", "PUT /containers/{id}/ha",
		// A planned move (step 9b-1a, D29).
		"POST /vms/{id}/move", "GET /vms/{id}/move", "POST /vms/{id}/move/abort",
		"POST /containers/{id}/move", "GET /containers/{id}/move", "POST /containers/{id}/move/abort",
	}
	d1Node = []string{
		"GET /tasks/{id}", "POST /tasks/{id}/cancel", "GET /system", "GET /tasks", "GET /vms", "POST /vms", "GET /containers",
		"POST /containers", "GET /storage/pools", "GET /storage/datasets", "GET /storage/media", "GET /metrics",
		"GET /storage/template-sources", "GET /storage/templates", "POST /storage/templates", "GET /storage/templates/{id}",
		"DELETE /storage/templates/{id}",
		// The replicas a node holds (step 9a-2c, D15, D16).
		"GET /replicas", "DELETE /replicas/{guest_id}",
		// A node's backup files and a restore (step 9a-3a, D13, D14).
		"GET /backups", "POST /backups/restore",
		// A node's set-aside copies (ADR 0014 amendment 6, D14, D17).
		"GET /ha/set-aside", "POST /ha/set-aside/{id}/discard",
	}
	d1Path = []string{"GET /nodes/{id}/hardware"}
)

// D29, and step 8e-2a's D1 and V1: every route declares a scope; exactly
// D1's routes are forwardable, with their scopes; the node listener
// registers those and no other.
func TestRouteScopes(t *testing.T) {
	h := newHandler(Options{})
	want := map[string]routeScope{}
	for sc, list := range map[routeScope][]string{scopeGuest: d1Guest, scopeNode: d1Node, scopeNodePath: d1Path} {
		for _, k := range list {
			want[k] = sc
		}
	}
	if len(want) != 68 { // 8 + 9 + 15 new, the six of step 8e-1, the hardware route, the console, six replication routes, two replica routes, four backup routes, two set-aside routes, four backup-job routes, four HA routes, six move routes
		t.Fatalf("%d routes listed", len(want))
	}
	nodeHandler, recv, _, _ := nodeRig(t, shared(t), true)
	recv.ref = &forward.Refusal{Code: forward.CodeNotMember, Message: "no"}
	got := 0
	for _, rt := range h.routes() {
		key := rt.method + " " + rt.path
		sc, fwd := want[key]
		if rt.scope == scopeUndeclared {
			t.Errorf("%s declares no scope", key)
		}
		if rt.fwd != fwd || (fwd && rt.scope != sc) {
			t.Errorf("%s: forwardable %v, scope %d", key, rt.fwd, rt.scope)
		}
		if rt.fwd {
			got++
		}
		local := strings.HasPrefix(rt.path, "/auth/") || strings.HasPrefix(rt.path, "/users") || strings.HasPrefix(rt.path, "/cluster") ||
			rt.path == "/health" || rt.path == "/roles" || rt.path == "/audit"
		if local != (rt.scope == scopeLocal) {
			t.Errorf("%s: scope %d", key, rt.scope)
		}
		// The node listener: a forwardable route reaches the receiver's
		// checks, any other is no_route.
		n := recv.n
		rec := shared(t).serve(nodeHandler, request{method: rt.method, path: concretePath(rt), role: auth.RoleAdmin})
		code := forward.CodeNoRoute
		if fwd {
			code = forward.CodeNotMember
		}
		if rec.Header().Get(forward.RefusalHeader) != code || (recv.n > n) != fwd {
			t.Errorf("%s on the node listener: %q", key, rec.Header().Get(forward.RefusalHeader))
		}
	}
	if got != len(want) {
		t.Fatalf("%d forwardable routes", got)
	}
	// A route that declares none is refused for everyone.
	rec := httptestRecorder()
	h.fwd = newFakeForwarding()
	if !h.routeElsewhere(route{method: "GET", path: "/x"}, rec, newRequest("GET", "/api/v1/x")) || rec.Code != http.StatusForbidden {
		t.Fatalf("undeclared: %d", rec.Code)
	}
}

// concretePath is a route's path with IDs filled in.
func concretePath(rt route) string {
	return Prefix + strings.NewReplacer("{id}", fwGuest, "{guest_id}", fwGuest, "{sid}", fwSnap, "{name}", "x").Replace(rt.path)
}

// D30: the node parameter.
func TestNodeParameter(t *testing.T) {
	r := newFwRig(t, shared(t))
	get := func(path string) (int, string) {
		rec := r.e.serve(r.h, request{method: http.MethodGet, path: Prefix + path, role: auth.RoleViewer})
		return rec.Code, rec.Body.String()
	}
	if c, b := get("/containers/" + fwGuest + "?node=star"); c != 400 || !strings.Contains(b, "this route takes no node parameter") {
		t.Fatalf("a node parameter on a guest route: %d %s", c, b)
	}
	if c, _ := get("/roles?node=" + fwSelf); c != 400 && c != 403 {
		t.Fatalf("on a local route: %d", c)
	}
	if c, _ := get("/nodes/" + fwSelf + "/hardware?node=" + fwSelf); c != 400 {
		t.Fatalf("on the hardware route: %d", c)
	}
	for _, self := range []string{fwSelf, "smith"} {
		if c, _ := get("/tasks/" + fwTask + "?node=" + self); c != 200 || r.f.count() != 0 {
			t.Fatalf("this node (%s): %d, %d forwards", self, c, r.f.count())
		}
	}
	if c, _ := get("/tasks/" + fwTask + "?node=nobody"); c != 404 {
		t.Fatalf("no such node: %d", c)
	}
	if c, b := get("/tasks/" + fwTask + "?node=blazanov"); c != 503 || !strings.Contains(b, models.CodeNodeUnreachable) || !strings.Contains(b, "joining") {
		t.Fatalf("a joining node: %d %s", c, b)
	}
	rec := r.e.serve(r.h, request{method: http.MethodGet, path: Prefix + "/tasks/" + fwTask + "?node=star", role: auth.RoleViewer})
	if rec.Code != 202 || rec.Header().Get(models.NodeHeader) != fwStar || rec.Header().Get("X-Other") != "" || r.f.count() != 1 {
		t.Fatalf("star: %d %v", rec.Code, rec.Header())
	}
	sent := r.f.sent[0]
	if sent.Method != "GET" || sent.URI != Prefix+"/tasks/"+fwTask+"?node=star" || sent.UserID != r.e.ids[auth.RoleViewer] || sent.Epoch == 0 {
		t.Fatalf("sent %+v", sent)
	}
	// A cancellation by node; and a stale peer list.
	rec = r.e.serve(r.h, request{method: http.MethodPost, path: Prefix + "/tasks/" + fwTask + "/cancel?node=" + fwStar, role: auth.RoleOperator})
	if rec.Code != 202 || r.f.count() != 2 {
		t.Fatalf("cancel on star: %d", rec.Code)
	}
	// F2: the origin never builds an envelope with a malformed key.
	rec = r.e.serve(r.h, request{method: http.MethodPost, path: Prefix + "/tasks/" + fwTask + "/cancel?node=star", role: auth.RoleOperator,
		headers: map[string]string{agentproto.HeaderIdempotencyKey: "k 1"}})
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), httpkit.CodeInvalidRequest) || r.f.count() != 2 {
		t.Fatalf("a malformed idempotency key: %d %s", rec.Code, rec.Body)
	}
	r.f.fresh = false
	if c, b := get("/tasks/" + fwTask + "?node=star"); c != 503 || !strings.Contains(b, "no current peer list") {
		t.Fatalf("stale list: %d %s", c, b)
	}
	if c, _ := get("/tasks/" + fwTask + "?node=smith"); c != 200 {
		t.Fatalf("this node with a stale list: %d", c)
	}
}

// 8e-1 fix F1: a node parameter that names this node by its ID is served
// here from the agent's node ID, whatever the peer list says; F4: a node
// parameter of neither shape is 400 and never echoed.
func TestNodeParameterSelfAndShape(t *testing.T) {
	r := newFwRig(t, shared(t))
	r.f.ans, r.f.fresh = peerapi.PeersAnswer{}, false // no peers answer since start
	r.tasks.systemErr = errors.New("the agent is down")
	get := func(node string) (int, string) {
		rec := r.e.serve(r.h, request{method: http.MethodGet, path: Prefix + "/tasks/" + fwTask + "?node=" + node, role: auth.RoleViewer})
		return rec.Code, rec.Body.String()
	}
	if c, b := get(fwSelf); c != 503 || !strings.Contains(b, models.CodeNodeUnreachable) {
		t.Fatalf("the agent down, no peers answer: %d %s", c, b)
	}
	r.tasks.systemErr, r.tasks.system = nil, models.System{NodeID: fwSelf}
	if c, b := get(fwSelf); c != 200 || r.f.count() != 0 {
		t.Fatalf("this node's ID, no peers answer: %d %s", c, b)
	}
	if c, b := get(fwStar); c != 503 || !strings.Contains(b, models.CodeNodeUnreachable) {
		t.Fatalf("another node's ID, no peers answer: %d %s", c, b)
	}
	if c, _ := get("smith"); c != 503 {
		t.Fatalf("this node's name needs a peers answer: %d", c)
	}
	r.tasks.system = models.System{} // kept once known
	if c, _ := get(fwSelf); c != 200 {
		t.Fatalf("the kept node ID: %d", c)
	}
	for _, bad := range []string{"", "bad_name", "-x", "a%20b", "%3Cb%3E"} {
		for _, path := range []string{"/tasks/" + fwTask, "/containers/" + fwGuest} {
			rec := r.e.serve(r.h, request{method: http.MethodGet, path: Prefix + path + "?node=" + bad, role: auth.RoleViewer})
			b := rec.Body.String()
			if rec.Code != 400 || !strings.Contains(b, httpkit.CodeInvalidRequest) || !strings.Contains(b, "neither a node ID nor a node name") ||
				(bad != "" && strings.Contains(b, bad)) || strings.Contains(b, "<b>") || strings.Contains(b, "a b") {
				t.Errorf("node=%q on %s: %d %s", bad, path, rec.Code, b)
			}
		}
	}
	if r.f.count() != 0 {
		t.Fatal("forwarded")
	}
}

// D31: a guest route by its owner.
func TestGuestRoutedByOwner(t *testing.T) {
	e := shared(t)
	r := newFwRig(t, e)
	path := Prefix + "/containers/" + fwGuest
	get := func() *httptestResponse {
		return r.e.serve(r.h, request{method: http.MethodGet, path: path, role: auth.RoleViewer})
	}
	// Not found, another kind, this node, skep-cluster not answering:
	// local.
	for name, o := range map[string]peerapi.GuestOwnerAnswer{
		"not found":    {},
		"another kind": {Found: true, Kind: "vm", Owner: fwStar},
		"this node":    {Found: true, Kind: "container", Owner: fwSelf},
	} {
		r.f.owners[fwGuest] = o
		if rec := get(); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"local"`) || r.f.count() != 0 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	r.f.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: "container", Owner: fwStar, OwnerName: "star"}
	rec := get()
	if rec.Code != 202 || rec.Header().Get(models.NodeHeader) != fwStar || rec.Body.String() != `{"id":"remote"}` || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("star's guest: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	// A power action: forwarded, and audited on the origin (D36); a GET
	// is not.
	const sentOK = "action = ? AND details LIKE ? AND details LIKE ?"
	before := e.auditCount(t, sentOK, ActionForwardSend, "%"+fwStar+"%", "%\"status\":202%")
	rec = r.e.serve(r.h, request{method: http.MethodPost, path: path + "/actions", role: auth.RoleOperator, body: `{"action":"stop"}`})
	if rec.Code != 202 || r.f.count() != 2 || string(r.f.sent[1].Body) != `{"action":"stop"}` || r.f.sent[1].ContentType != "application/json" {
		t.Fatalf("power action: %d %+v", rec.Code, r.f.sent)
	}
	if e.auditCount(t, sentOK, ActionForwardSend, "%"+fwStar+"%", "%\"status\":202%") != before+1 {
		t.Fatal("forward.send not audited")
	}
	// A viewer's power action is refused here, never forwarded.
	if rec := r.e.serve(r.h, request{method: http.MethodPost, path: path + "/actions", role: auth.RoleViewer, body: `{"action":"stop"}`}); rec.Code != 403 || r.f.count() != 2 {
		t.Fatalf("viewer: %d", rec.Code)
	}
	// The owner not usable: 503 naming it and why, nothing sent.
	r.f.ans.Peers[1].APIPin = ""
	if rec := get(); rec.Code != 503 || !strings.Contains(rec.Body.String(), "has not registered its API key") || !strings.Contains(rec.Body.String(), `"node_name":"star"`) || r.f.count() != 2 {
		t.Fatalf("no API key: %d %s", rec.Code, rec.Body)
	}
	r.f.ans.Peers[1].APIPin = "sha256:2"
	r.f.ans.Peers[1].Clock = peerapi.Clock{Known: true, OffsetMillis: 20000}
	if rec := get(); rec.Code != 503 || !strings.Contains(rec.Body.String(), models.CodeNodeClockSkew) {
		t.Fatalf("clock: %d %s", rec.Code, rec.Body)
	}
	r.f.ans.Peers[1].Clock = peerapi.Clock{}
	r.f.fresh = false
	if rec := get(); rec.Code != 503 || !strings.Contains(rec.Body.String(), "no current peer list") {
		t.Fatalf("stale: %d %s", rec.Code, rec.Body)
	}
	r.f.fresh = true
	// Without quorum the origin's gate is unchanged: a forwardable route
	// is served without quorum, so it is forwarded (D32).
	r.quorum = false
	if rec := get(); rec.Code != 202 {
		t.Fatalf("without quorum: %d", rec.Code)
	}
	// The receiver's error answers: stale_origin is 401.
	r.f.res = forward.Result{Err: &models.Error{Code: auth.CodeUnauthenticated}}
	if rec := get(); rec.Code != 401 || rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("stale origin: %d", rec.Code)
	}
}

// D46: the user listener answers a request that carries a forged envelope
// exactly as without it: it never reads the header.
func TestUserListenerIgnoresAnEnvelope(t *testing.T) {
	r := newFwRig(t, shared(t))
	path := Prefix + "/containers/" + fwGuest
	for _, role := range []string{"", auth.RoleViewer} {
		plain := r.e.serve(r.h, request{method: http.MethodGet, path: path, role: role})
		forged := r.e.serve(r.h, request{method: http.MethodGet, path: path, role: role, headers: map[string]string{forward.Header: "v1.e30.AAAA"}})
		strip := func(b string) string { return regexp.MustCompile(`"request_id":"[^"]*"`).ReplaceAllString(b, "") }
		if plain.Code != forged.Code || strip(plain.Body.String()) != strip(forged.Body.String()) {
			t.Fatalf("role %q: %d %s vs %d %s", role, plain.Code, plain.Body, forged.Code, forged.Body)
		}
	}
	if rec := r.e.serve(r.h, request{method: http.MethodGet, path: path, headers: map[string]string{forward.Header: "v1.e30.AAAA"}}); rec.Code != 401 {
		t.Fatalf("no session: %d", rec.Code)
	}
}

// fakeReceiver answers Check with a fixed outcome.
type fakeReceiver struct {
	acc *forward.Accepted
	ref *forward.Refusal
	n   int
	// nacc and nref are CheckNode's answer (step 9a-2b).
	nacc *forward.NodeAccepted
	nref *forward.Refusal
	nn   int
}

func (f *fakeReceiver) CheckNode(r *http.Request) (*forward.NodeAccepted, *forward.Refusal) {
	f.nn++
	if f.nacc == nil && f.nref == nil {
		return nil, &forward.Refusal{Code: forward.CodeBadEnvelope, Message: "no node envelope in this test"}
	}
	return f.nacc, f.nref
}

func (f *fakeReceiver) Check(r *http.Request) (*forward.Accepted, *forward.Refusal) {
	f.n++
	return f.acc, f.ref
}

func nodeRig(t *testing.T, e *env, quorum bool) (http.Handler, *fakeReceiver, *localGuests, *fakeForwarding) {
	agent := &localGuests{}
	f := newFakeForwarding()
	u, err := e.stack.Store.UserByID(context.Background(), e.ids[auth.RoleOperator])
	if err != nil {
		t.Fatal(err)
	}
	recv := &fakeReceiver{acc: &forward.Accepted{User: u, Envelope: &forward.Envelope{Raw: "v1.payload.signature",
		Payload: forward.Payload{Origin: fwStar, RequestID: "req-origin", SourceIP: "198.51.100.9", Target: fwSelf}}}}
	h := NewNodeHandler(Options{Backend: &fakeBackend{}, Containers: agent, VMs: agent, Auth: e.authn, Users: e.users, Audit: e.access,
		AuditLog: e.access, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Forward: f, Quorum: func() bool { return quorum }}, recv)
	return h, recv, agent, f
}

// D19, D24–D28, V1, V3: the node listener's handler.
func TestNodeHandler(t *testing.T) {
	e := shared(t)
	h, recv, agent, f := nodeRig(t, e, true)
	serve := func(method, path, body string) *httptestResponse {
		return e.serve(h, request{method: method, path: path, body: body})
	}
	// Nothing outside the forwardable routes, whatever the credentials.
	for _, p := range []struct{ m, p string }{{"GET", "/api/v1/health"}, {"POST", "/api/v1/auth/login"}, {"GET", "/api/v1/users"},
		{"GET", "/api/v1/cluster"}, {"GET", "/api/v1/audit"}, {"GET", "/"}, {"PATCH", "/api/v1/containers/" + fwGuest}, {"GET", "/api/v1/roles"}} {
		rec := e.serve(h, request{method: p.m, path: p.p, role: auth.RoleAdmin})
		if rec.Code != 404 || rec.Header().Get(forward.RefusalHeader) != forward.CodeNoRoute {
			t.Errorf("%s %s: %d %v", p.m, p.p, rec.Code, rec.Header())
		}
	}
	if recv.n != 0 {
		t.Fatal("the receiver ran for a path it does not serve")
	}
	// Accepted: the handler runs as the user of this node's copy, with
	// the envelope recorded for the agent.
	before := e.auditCount(t, "details LIKE ?", "%\"origin_node\":\""+fwStar+"\"%")
	rec := serve("POST", "/api/v1/containers/"+fwGuest+"/actions", `{"action":"stop"}`)
	if rec.Code != 202 {
		t.Fatalf("power action: %d %s", rec.Code, rec.Body)
	}
	c := agent.caller
	if c.ActorID != e.ids[auth.RoleOperator] || c.OriginNode != fwStar || c.Envelope != "v1.payload.signature" || c.RequestID != "req-origin" || c.SourceIP != "198.51.100.9" {
		t.Fatalf("caller %+v", c)
	}
	if e.auditCount(t, "details LIKE ?", "%\"origin_node\":\""+fwStar+"\"%") != before+1 || f.count() != 0 {
		t.Fatal("the access audit entry lacks origin_node, or the receiver forwarded")
	}
	if rec := serve("GET", "/api/v1/containers/"+fwGuest, ""); rec.Code != 200 {
		t.Fatalf("read: %d", rec.Code)
	}
	// A refusal before the signature verified: the header, not audited.
	n := e.auditCount(t, "action = ?", ActionForwardRefused)
	recv.ref = &forward.Refusal{Code: forward.CodeNotMember, Message: "no"}
	if rec := serve("GET", "/api/v1/containers/"+fwGuest, ""); rec.Code != 403 || rec.Header().Get(forward.RefusalHeader) != forward.CodeNotMember || e.auditCount(t, "action = ?", ActionForwardRefused) != n {
		t.Fatalf("not member: %d", rec.Code)
	}
	// After it: audited with the origin node and the code.
	// F3: with the envelope's user ID. V1: with the origin's request ID
	// (the X-Request-ID header the origin sends), as the handler's entries
	// (the envelope's request ID, req-origin above).
	refused := e.auditCount(t, "action = ? AND request_id = ?", ActionForwardRefused, "req-refused")
	recv.ref = &forward.Refusal{Code: forward.CodeBehind, Message: "behind", Verified: true, Origin: fwStar, UserID: e.ids[auth.RoleOperator]}
	if rec := e.serve(h, request{method: "POST", path: "/api/v1/containers/" + fwGuest + "/actions", body: `{}`,
		headers: map[string]string{"X-Request-ID": "req-refused"}}); rec.Code != 503 || rec.Header().Get(forward.RefusalHeader) != forward.CodeBehind {
		t.Fatalf("behind: %d", rec.Code)
	}
	if e.auditCount(t, "action = ? AND request_id = ? AND details LIKE ? AND details LIKE ? AND details LIKE ?", ActionForwardRefused, "req-refused",
		"%\"code\":\"behind\"%", "%"+fwStar+"%", "%\"user_id\":\""+e.ids[auth.RoleOperator]+"\"%") != refused+1 {
		t.Fatal("forward.refused not audited with the origin node, the user and the request ID")
	}
	if e.auditCount(t, "request_id = ? AND details LIKE ?", "req-origin", "%\"origin_node\":\""+fwStar+"\"%") == 0 {
		t.Fatal("the handler's entry lacks the origin's request ID")
	}
	// The permission check uses this node's role: a viewer's power
	// action is a 403, audited with the origin node.
	recv.ref = nil
	v, _ := e.stack.Store.UserByID(context.Background(), e.ids[auth.RoleViewer])
	recv.acc.User = v
	if rec := serve("POST", "/api/v1/containers/"+fwGuest+"/actions", `{"action":"stop"}`); rec.Code != 403 {
		t.Fatalf("viewer: %d", rec.Code)
	}
	if e.auditCount(t, "action = ? AND details LIKE ?", auth.ActionDenied, "%\"origin_node\":\""+fwStar+"\"%") == 0 {
		t.Fatal("the denial lacks origin_node")
	}
}

// D46, A5, and step 8e-2a's D22: a receiver without quorum serves every
// forwarded route that needs none, and refuses every other forwardable
// route with its own 503 no_quorum before its handler runs.
func TestNodeHandlerWithoutQuorum(t *testing.T) {
	e := shared(t)
	h, recv, agent, _ := nodeRig(t, e, false)
	admin, err := e.stack.Store.UserByID(context.Background(), e.ids[auth.RoleAdmin])
	if err != nil {
		t.Fatal(err)
	}
	recv.acc.User = admin
	needs := 0
	for _, rt := range newHandler(Options{}).routes() {
		if !rt.fwd {
			continue
		}
		n := agent.calls
		before := e.auditCount(t, "action = ? AND details LIKE ?", ActionNoQuorum, "%\"origin_node\":\""+fwStar+"\"%")
		rec := e.serve(h, request{method: rt.method, path: concretePath(rt), body: `{}`})
		refused := rec.Code == 503 && strings.Contains(rec.Body.String(), auth.CodeNoQuorum)
		if refused != (rt.quorum == needsQuorum) || rec.Header().Get(QuorumHeader) != "none" || rec.Header().Get(forward.RefusalHeader) != "" {
			t.Errorf("%s %s: %d %v %s", rt.method, rt.path, rec.Code, rec.Header(), rec.Body)
		}
		if rt.quorum == needsQuorum {
			needs++
			if agent.calls != n || e.auditCount(t, "action = ? AND details LIKE ?", ActionNoQuorum, "%\"origin_node\":\""+fwStar+"\"%") != before+1 {
				t.Errorf("%s %s: the agent was asked, or the refusal lacks origin_node", rt.method, rt.path)
			}
		}
	}
	if needs != 32 { // with the four replication writes (step 9a-2b), the replica discard (step 9a-2c), the restore (step 9a-3a), the set-aside discard (amendment 6), the two backup-job writes (step 9a-3c), the two HA writes (step 9c-1b1) and the four move writes (step 9b-1a)
		t.Errorf("%d forwardable routes need quorum", needs)
	}
	for _, c := range []struct {
		m, p, body string
		code       int
	}{
		{"GET", "/api/v1/containers/" + fwGuest, "", 200},
		{"GET", "/api/v1/containers", "", 200},
		{"POST", "/api/v1/containers/" + fwGuest + "/actions", `{"action":"start"}`, 202},
	} {
		if rec := e.serve(h, request{method: c.m, path: c.p, body: c.body}); rec.Code != c.code {
			t.Errorf("%s %s: %d %s", c.m, c.p, rec.Code, rec.Body)
		}
	}
}

// V6 of step 8e-2a: no handler of the node listener reaches the forwarding
// client, although the options name one, the guest's owner is another node
// and the request names another node.
func TestNodeHandlerNeverForwards(t *testing.T) {
	e := shared(t)
	h, recv, _, f := nodeRig(t, e, true)
	admin, err := e.stack.Store.UserByID(context.Background(), e.ids[auth.RoleAdmin])
	if err != nil {
		t.Fatal(err)
	}
	recv.acc.User = admin
	for _, rt := range newHandler(Options{}).routes() {
		if !rt.fwd {
			continue
		}
		f.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: routeKind(rt.path), Owner: fwStar, OwnerName: "star"}
		path := concretePath(rt) + "?node=star"
		if rt.scope == scopeNodePath {
			path = Prefix + "/nodes/" + fwStar + "/hardware"
		}
		rec := e.serve(h, request{method: rt.method, path: path, body: `{}`})
		if f.count() != 0 || rec.Header().Get(models.NodeHeader) != "" || rec.Header().Get(forward.RefusalHeader) != "" {
			t.Fatalf("%s %s: %d, %d forwards", rt.method, rt.path, rec.Code, f.count())
		}
	}
}

// Step 8e-2a, D12: the origin's quorum gate on every forwardable route that
// needs quorum: a node without quorum and a degraded session get 503
// no_quorum, and nothing is sent, although the guest's owner and the named
// node are another node that could be forwarded to.
func TestOriginGateOnForwardableRoutes(t *testing.T) {
	e := freshEnv(t)
	r := newFwRig(t, e)
	serve := func(rt route) *httptestResponse {
		kind := routeKind(rt.path)
		r.f.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: kind, Owner: fwStar, OwnerName: "star"}
		path := concretePath(rt)
		if rt.scope == scopeNode {
			path += "?node=star"
		}
		rq := request{method: rt.method, path: path, role: auth.RoleAdmin}
		if rt.method != http.MethodGet {
			rq.body = `{}`
		}
		return e.serve(r.h, rq)
	}
	var gated []route
	for _, rt := range newHandler(Options{}).routes() {
		if rt.fwd && rt.quorum == needsQuorum {
			gated = append(gated, rt)
		}
	}
	if len(gated) != 32 { // with the four replication writes (step 9a-2b), the replica discard (step 9a-2c), the restore (step 9a-3a), the set-aside discard (amendment 6), the two backup-job writes (step 9a-3c), the two HA writes (step 9c-1b1) and the four move writes (step 9b-1a)
		t.Fatalf("%d routes", len(gated))
	}
	// With quorum and a normal session each is forwarded.
	for i, rt := range gated {
		if rec := serve(rt); rec.Code != 202 || r.f.count() != i+1 {
			t.Fatalf("%s %s is not forwarded: %d %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
	sent := r.f.count()
	check := func(reason string) {
		t.Helper()
		for _, rt := range gated {
			rec := serve(rt)
			eb := errorOf(t, rec.Body.Bytes())
			if rec.Code != 503 || eb.Code != auth.CodeNoQuorum || eb.Details["reason"] != reason || eb.Details["outcome"] != auth.OutcomeNotWritten {
				t.Errorf("%s %s (%s): %d %s", rt.method, rt.path, reason, rec.Code, rec.Body)
			}
		}
		if r.f.count() != sent || r.agent.calls != 0 {
			t.Fatalf("%s: something was sent", reason)
		}
	}
	r.quorum = false
	check("no_quorum")
	r.quorum = true
	if _, err := e.db.Exec(`UPDATE sessions SET degraded = 1 WHERE token_hash = ?`, auth.HashToken(e.tokens[auth.RoleAdmin])); err != nil {
		t.Fatal(err)
	}
	check("degraded_session")
}

type httptestResponse = httptest.ResponseRecorder

func httptestRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

func newRequest(method, path string) *http.Request { return httptest.NewRequest(method, path, nil) }
