package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/internal/ids"
	"github.com/greenbeanorg/skep/pkg/models"
)

// agentCall is one call an agent saw.
type agentCall struct {
	op, id string
	caller agentproto.Caller
}

// recAgent is one node's agent: it answers every operation, its answers
// carry its node ID, and it records each call with its caller.
type recAgent struct {
	node string
	mu   sync.Mutex
	got  []agentCall
	vms  map[string]models.VM
	cts  map[string]models.Container
	// console, when set, opens consoles; without it no VM runs.
	console func(ctx context.Context, id string) (*websocket.Conn, error)
	// backups are the backup requests, as sent (step 9a-3c, D21).
	backups []models.BackupRequest
}

func (a *recAgent) DialConsole(ctx context.Context, id string) (*websocket.Conn, error) {
	a.rec(ctx, "DialConsole", id)
	if a.console == nil {
		return nil, &models.Error{Code: models.CodeVMNotRunning, Message: "the virtual machine is not running"}
	}
	return a.console(ctx, id)
}

func newRecAgent(node string) *recAgent {
	return &recAgent{node: node, vms: map[string]models.VM{}, cts: map[string]models.Container{}}
}

func (a *recAgent) rec(ctx context.Context, op, id string) {
	c, _ := agentproto.CallerFrom(ctx)
	a.mu.Lock()
	a.got = append(a.got, agentCall{op, id, c})
	a.mu.Unlock()
}

// take returns the calls since the last take, without the system document
// the origin reads to learn its own ID.
func (a *recAgent) take() []agentCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []agentCall
	for _, c := range a.got {
		if c.caller.ActorID != agentproto.APIActor {
			out = append(out, c)
		}
	}
	a.got = nil
	return out
}

// fwBackup is the one backup file recAgent's directory holds.
const fwBackup = "bbbbbbbb-0000-4000-8000-00000000000b"

func (a *recAgent) Backups(ctx context.Context) (models.BackupList, error) {
	a.rec(ctx, "Backups", "")
	return models.BackupList{Configured: true, Directory: &models.DirectoryCheck{Directory: "/var/skep-backup", OK: true},
		Items: []models.BackupFile{{Path: "x.skepbak", BackupID: fwBackup, GuestID: fwGuest, Kind: "vm", Name: "rb-vm"}}}, nil
}

func (a *recAgent) Backup(ctx context.Context, req models.BackupRequest) (models.Task, error) {
	a.rec(ctx, "Backup", req.GuestID)
	a.mu.Lock()
	a.backups = append(a.backups, req)
	a.mu.Unlock()
	return a.task(models.TaskGuestBackup, req.GuestID), nil
}

func (a *recAgent) Restore(ctx context.Context, req models.AgentRestoreRequest) (models.RestoreStarted, error) {
	a.rec(ctx, "Restore", req.BackupID)
	id, _ := ids.NewUUID()
	if req.Mode == models.RestoreOver {
		return models.RestoreStarted{Task: a.task(models.TaskGuestRestore, fwGuest), GuestID: fwGuest, Kind: req.Kind, Name: "rb-vm", Pool: "tank",
			Mode: models.RestoreOver, SetAsideID: id}, nil
	}
	return models.RestoreStarted{Task: a.task(models.TaskGuestRestore, id), GuestID: id, Kind: req.Kind, Name: req.Name, Pool: "tank"}, nil
}

// fwSetAside is the one set-aside copy recAgent's node holds.
const fwSetAside = "aaaaaaaa-0000-4000-8000-00000000000a"

func (a *recAgent) SetAsides(ctx context.Context) (models.SetAsideList, error) {
	a.rec(ctx, "SetAsides", "")
	return models.SetAsideList{NodeID: a.node, Items: []models.SetAsideCopy{{ID: fwSetAside, GuestID: fwGuest, GuestName: "rb-vm", Kind: "vm",
		Reason: models.SetAsideRestore, Dataset: "tank/skep/setaside/" + fwGuest + "-20261210T160000Z"}}, Unfinished: []models.SetAsideCopy{}}, nil
}

func (a *recAgent) DiscardSetAside(ctx context.Context, id string, req models.SetAsideDiscardRequest) (models.Task, error) {
	a.rec(ctx, "DiscardSetAside", id)
	return a.task(models.TaskSetAsideDiscard, id), nil
}

func (a *recAgent) task(typ, id string) models.Task {
	t, _ := ids.NewUUID()
	return models.Task{ID: t, NodeID: a.node, Type: typ, ResourceID: id, Status: models.TaskPending}
}

func (a *recAgent) Health(context.Context) models.Health {
	return models.Health{Status: models.HealthOK}
}
func (a *recAgent) System(ctx context.Context) (models.System, error) {
	a.rec(ctx, "System", "")
	return models.System{NodeID: a.node}, nil
}
func (a *recAgent) Hardware(ctx context.Context, id string) (models.Hardware, error) {
	a.rec(ctx, "Hardware", id)
	if id != a.node {
		return models.Hardware{}, models.ErrNotFound
	}
	return models.Hardware{NodeID: id}, nil
}
func (a *recAgent) Tasks(ctx context.Context, o models.TaskListOptions) (models.TaskList, error) {
	a.rec(ctx, "Tasks", o.Cursor)
	return models.TaskList{Items: []models.Task{a.task("t", "")}, NextCursor: "after-" + o.Cursor}, nil
}
func (a *recAgent) Task(ctx context.Context, id string) (models.TaskDetail, error) {
	a.rec(ctx, "Task", id)
	return models.TaskDetail{Task: models.Task{ID: id, NodeID: a.node}}, nil
}
func (a *recAgent) CancelTask(ctx context.Context, id string) (models.Task, error) {
	a.rec(ctx, "CancelTask", id)
	return models.Task{ID: id, NodeID: a.node}, nil
}

func (a *recAgent) VMs(ctx context.Context, o models.VMListOptions) (models.VMList, error) {
	a.rec(ctx, "VMs", o.Cursor)
	return models.VMList{Items: []models.VM{}}, nil
}
func (a *recAgent) VM(ctx context.Context, id string) (models.VM, error) {
	a.rec(ctx, "VM", id)
	a.mu.Lock()
	defer a.mu.Unlock()
	if v, ok := a.vms[id]; ok {
		return v, nil
	}
	return models.VM{ID: id, Name: "v"}, nil
}
func (a *recAgent) newVM(name string) models.VMCreated {
	id, _ := ids.NewUUID()
	v := models.VM{ID: id, Name: name}
	a.mu.Lock()
	a.vms[id] = v
	a.mu.Unlock()
	return models.VMCreated{VM: v, Task: a.task(models.TaskVMCreate, id)}
}
func (a *recAgent) CreateVM(ctx context.Context, req models.VMCreate) (models.VMCreated, error) {
	a.rec(ctx, "CreateVM", req.Name)
	return a.newVM(req.Name), nil
}
func (a *recAgent) UpdateVM(ctx context.Context, id string, _ models.VMUpdate) (models.Task, error) {
	a.rec(ctx, "UpdateVM", id)
	return a.task(models.TaskVMUpdate, id), nil
}
func (a *recAgent) DeleteVM(ctx context.Context, id string) (models.Task, error) {
	a.rec(ctx, "DeleteVM", id)
	return a.task(models.TaskVMDelete, id), nil
}
func (a *recAgent) VMAction(ctx context.Context, id string, _ models.VMAction) (models.Task, error) {
	a.rec(ctx, "VMAction", id)
	return a.task("vm.stop", id), nil
}
func (a *recAgent) StoragePools(ctx context.Context) (models.StoragePoolList, error) {
	a.rec(ctx, "StoragePools", "")
	return models.StoragePoolList{Items: []models.StoragePool{}}, nil
}
func (a *recAgent) StorageDatasets(ctx context.Context, o models.DatasetListOptions) (models.DatasetList, error) {
	a.rec(ctx, "StorageDatasets", o.Cursor)
	return models.DatasetList{Items: []models.Dataset{}}, nil
}
func (a *recAgent) Media(ctx context.Context) (models.MediaList, error) {
	a.rec(ctx, "Media", "")
	return models.MediaList{Items: []models.Media{}}, nil
}
func (a *recAgent) Metrics(ctx context.Context) (models.Metrics, error) {
	a.rec(ctx, "Metrics", "")
	return models.Metrics{NodeID: a.node}, nil
}
func (a *recAgent) Snapshots(ctx context.Context, id string) (models.SnapshotList, error) {
	a.rec(ctx, "Snapshots", id)
	return models.SnapshotList{Items: []models.Snapshot{}}, nil
}
func (a *recAgent) Snapshot(ctx context.Context, id, sid string) (models.Snapshot, error) {
	a.rec(ctx, "Snapshot", id)
	return models.Snapshot{ID: sid}, nil
}
func (a *recAgent) CreateSnapshot(ctx context.Context, id string, _ models.SnapshotCreate) (models.SnapshotCreated, error) {
	a.rec(ctx, "CreateSnapshot", id)
	return models.SnapshotCreated{Snapshot: models.Snapshot{ID: fwSnap}, Task: a.task(models.TaskVMSnapshotCreate, id)}, nil
}
func (a *recAgent) RollbackSnapshot(ctx context.Context, id, _ string, _ models.SnapshotRollback) (models.Task, error) {
	a.rec(ctx, "RollbackSnapshot", id)
	return a.task(models.TaskVMSnapshotRollback, id), nil
}
func (a *recAgent) DeleteSnapshot(ctx context.Context, id, _ string) (models.Task, error) {
	a.rec(ctx, "DeleteSnapshot", id)
	return a.task(models.TaskVMSnapshotDelete, id), nil
}
func (a *recAgent) CloneVM(ctx context.Context, id string, req models.VMClone) (models.VMCreated, error) {
	a.rec(ctx, "CloneVM", id)
	return a.newVM(req.Name), nil
}

func (a *recAgent) TemplateSources(ctx context.Context) (models.TemplateSources, error) {
	a.rec(ctx, "TemplateSources", "")
	return models.TemplateSources{Packages: []string{}}, nil
}
func (a *recAgent) Templates(ctx context.Context, o models.TemplateListOptions) (models.TemplateList, error) {
	a.rec(ctx, "Templates", o.Cursor)
	return models.TemplateList{Items: []models.Template{}}, nil
}
func (a *recAgent) Template(ctx context.Context, id string) (models.Template, error) {
	a.rec(ctx, "Template", id)
	return models.Template{ID: id}, nil
}
func (a *recAgent) CreateTemplate(ctx context.Context, _ models.TemplateCreate) (models.TemplateCreated, error) {
	a.rec(ctx, "CreateTemplate", "")
	return models.TemplateCreated{Template: models.Template{ID: fwSnap}, Task: a.task(models.TaskTemplateCreate, fwSnap)}, nil
}
func (a *recAgent) DeleteTemplate(ctx context.Context, id string) (models.Task, error) {
	a.rec(ctx, "DeleteTemplate", id)
	return a.task(models.TaskTemplateDelete, id), nil
}

func (a *recAgent) Containers(ctx context.Context, o models.ContainerListOptions) (models.ContainerList, error) {
	a.rec(ctx, "Containers", o.Cursor)
	return models.ContainerList{Items: []models.Container{}}, nil
}
func (a *recAgent) Container(ctx context.Context, id string) (models.Container, error) {
	a.rec(ctx, "Container", id)
	a.mu.Lock()
	defer a.mu.Unlock()
	if c, ok := a.cts[id]; ok {
		return c, nil
	}
	return models.Container{ID: id, Name: "c"}, nil
}
func (a *recAgent) ContainerConsoleLog(ctx context.Context, id string) (models.ContainerConsoleLog, error) {
	a.rec(ctx, "ContainerConsoleLog", id)
	return models.ContainerConsoleLog{Text: "log"}, nil
}
func (a *recAgent) newContainer(name string) models.ContainerCreated {
	id, _ := ids.NewUUID()
	c := models.Container{ID: id, Name: name}
	a.mu.Lock()
	a.cts[id] = c
	a.mu.Unlock()
	return models.ContainerCreated{Container: c, Task: a.task(models.TaskContainerCreate, id)}
}
func (a *recAgent) CreateContainer(ctx context.Context, req models.ContainerCreate) (models.ContainerCreated, error) {
	a.rec(ctx, "CreateContainer", req.Name)
	return a.newContainer(req.Name), nil
}
func (a *recAgent) UpdateContainer(ctx context.Context, id string, _ models.ContainerUpdate) (models.Task, error) {
	a.rec(ctx, "UpdateContainer", id)
	return a.task(models.TaskContainerUpdate, id), nil
}
func (a *recAgent) DeleteContainer(ctx context.Context, id string) (models.Task, error) {
	a.rec(ctx, "DeleteContainer", id)
	return a.task(models.TaskContainerDelete, id), nil
}
func (a *recAgent) ContainerAction(ctx context.Context, id string, _ models.ContainerAction) (models.Task, error) {
	a.rec(ctx, "ContainerAction", id)
	return a.task("container.stop", id), nil
}
func (a *recAgent) ContainerSnapshots(ctx context.Context, id string) (models.SnapshotList, error) {
	a.rec(ctx, "ContainerSnapshots", id)
	return models.SnapshotList{Items: []models.Snapshot{}}, nil
}
func (a *recAgent) ContainerSnapshot(ctx context.Context, id, sid string) (models.Snapshot, error) {
	a.rec(ctx, "ContainerSnapshot", id)
	return models.Snapshot{ID: sid}, nil
}
func (a *recAgent) CreateContainerSnapshot(ctx context.Context, id string, _ models.SnapshotCreate) (models.SnapshotCreated, error) {
	a.rec(ctx, "CreateContainerSnapshot", id)
	return models.SnapshotCreated{Snapshot: models.Snapshot{ID: fwSnap}, Task: a.task(models.TaskContainerSnapshotCreate, id)}, nil
}
func (a *recAgent) RollbackContainerSnapshot(ctx context.Context, id, _ string, _ models.SnapshotRollback) (models.Task, error) {
	a.rec(ctx, "RollbackContainerSnapshot", id)
	return a.task(models.TaskContainerSnapshotRollback, id), nil
}
func (a *recAgent) DeleteContainerSnapshot(ctx context.Context, id, _ string) (models.Task, error) {
	a.rec(ctx, "DeleteContainerSnapshot", id)
	return a.task(models.TaskContainerSnapshotDelete, id), nil
}
func (a *recAgent) CloneContainer(ctx context.Context, id string, req models.ContainerClone) (models.ContainerCreated, error) {
	a.rec(ctx, "CloneContainer", id)
	return a.newContainer(req.Name), nil
}

// D3 (step 8e-2a): the node parameter on every forwardable node route:
// this node by ID, by name, and by the agent's ID without a peers answer;
// an unknown node; every kind of unusable peer; no current peer list.
func TestNodeParameterOnEveryNodeRoute(t *testing.T) {
	e := shared(t)
	type setup func(r *fwRig)
	none := func(*fwRig) {}
	stale := func(r *fwRig) { r.f.fresh = false }
	gone := func(r *fwRig) { r.f.ans, r.f.fresh = peerapi.PeersAnswer{}, false }
	peer := func(fn func(p *peerapi.Peer)) setup { return func(r *fwRig) { fn(&r.f.ans.Peers[1]) } }
	cases := []struct {
		name, node string
		set        setup
		want       int // 0: served here; 202: forwarded
		text       string
	}{
		{"this node by ID", fwSelf, none, 0, ""},
		{"this node by name", "smith", none, 0, ""},
		{"this node by ID, stale list", fwSelf, stale, 0, ""},
		{"this node by the agent's ID, skep-cluster not answering", fwSelf, gone, 0, ""},
		{"this node by name, skep-cluster not answering", "smith", gone, 503, "no current peer list"},
		{"star by name", "star", none, 202, ""},
		{"star by ID", fwStar, none, 202, ""},
		{"unknown name", "nobody", none, 404, "no node is named"},
		{"unknown ID", fwTask, none, 404, "no node is named"},
		{"joining", "blazanov", none, 503, "joining"},
		{"removing", "star", peer(func(p *peerapi.Peer) { p.State = "removing" }), 503, "being removed"},
		{"no API key", "star", peer(func(p *peerapi.Peer) { p.APIPin = "" }), 503, "has not registered its API key"},
		{"not a Raft server", "star", peer(func(p *peerapi.Peer) { p.RaftServer = false }), 503, "Raft"},
		{"clock", "star", peer(func(p *peerapi.Peer) { p.Clock = peerapi.Clock{Known: true, OffsetMillis: -20000} }), 503, models.CodeNodeClockSkew},
		{"stale list", "star", stale, 503, "no current peer list"},
		{"not current", "star", func(r *fwRig) { r.f.ans.Current = false }, 503, "no current peer list"},
		{"malformed", "bad_name", none, 400, "neither a node ID nor a node name"},
		{"empty", "", none, 400, "neither a node ID nor a node name"},
	}
	for _, rt := range newHandler(Options{}).routes() {
		if rt.scope != scopeNode {
			continue
		}
		for _, c := range cases {
			r := newFwRig(t, e)
			agent := newRecAgent(fwSelf)
			repl := &fakeRepl{}
			r.h = NewHandler(Options{Backend: agent, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access,
				Logger: quietLog(), Forward: r.f, Replication: repl, BackupJobs: &fakeJobs{}, HA: &fakeHA{}})
			c.set(r)
			rq := request{method: rt.method, path: concretePath(rt) + "?node=" + c.node, role: auth.RoleAdmin}
			if rt.method != http.MethodGet {
				rq.body = `{}`
			}
			if rt.path == "/backups/restore" {
				rq.body = `{"backup_id":"` + fwBackup + `","mode":"new"}`
			}
			rec := e.serve(r.h, rq)
			// The replica routes are served by the replication service.
			forwarded, local := r.f.count(), len(agent.take())+len(repl.take())
			ok := false
			switch c.want {
			case 0:
				ok = rec.Code < 300 && forwarded == 0 && local > 0 && rec.Header().Get(models.NodeHeader) == ""
			case 202:
				ok = rec.Code == 202 && forwarded == 1 && local == 0 && rec.Header().Get(models.NodeHeader) == fwStar
			default:
				ok = rec.Code == c.want && forwarded == 0 && local == 0 && strings.Contains(rec.Body.String(), c.text)
			}
			// The unknown node's 404 carries details.reason and
			// details.node (the client tests the reason); its message
			// stays as it was. No other answer carries the reason.
			reason, node, message, details := errorDetails(rec.Body.Bytes())
			if c.text == "no node is named" {
				ok = ok && reason == reasonUnknownNode && node == c.node && details == 2 && message == "no node is named "+c.node+" in this cluster"
			} else if reason == reasonUnknownNode {
				ok = false
			}
			if !ok {
				t.Errorf("%s %s, %s: %d, %d forwards, %d agent calls: %s", rt.method, rt.path, c.name, rec.Code, forwarded, local, rec.Body)
			}
		}
	}
}

// D2, D3: a node parameter on a guest route, a local route and the
// hardware route is 400, and nothing is sent or asked.
func TestNoNodeParameterElsewhere(t *testing.T) {
	e := freshEnv(t) // a logout ends the session: each route gets its own rig but one identity
	r := newFwRig(t, e)
	for _, rt := range newHandler(Options{}).routes() {
		if rt.scope == scopeNode || rt.path == "/auth/logout" {
			continue
		}
		rq := request{method: rt.method, path: concretePath(rt) + "?node=star", role: auth.RoleAdmin}
		if rt.method != http.MethodGet {
			rq.body = `{}`
		}
		if rec := e.serve(r.h, rq); rec.Code != 400 || !strings.Contains(rec.Body.String(), "this route takes no node parameter") {
			t.Errorf("%s %s: %d %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
	if r.f.count() != 0 || r.agent.calls != 0 {
		t.Fatal("forwarded or asked")
	}
}

// Step 8e-2a fix F1: a query string that cannot be parsed, or a node
// parameter given more than once, is 400 on every kind of route, before any
// other node rule; nothing is echoed, sent or asked.
func TestQueryRefused(t *testing.T) {
	e := shared(t)
	r := newFwRig(t, e)
	r.f.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: "container", Owner: fwStar, OwnerName: "star"}
	const bad, twice = "the query string cannot be parsed", "the node parameter is given more than once"
	for q, msg := range map[string]string{
		"node=%zz":                  bad,
		"x=%zz":                     bad,
		"limit=1;node=star":         bad,
		"node=star;node=smith":      bad,
		"node=smith&x=%zz":          bad,
		"node=star&node=star&x=%zz": bad,
		"%zz=1&node=nobody":         bad,
		"node=star&node=smith":      twice,
		"node=smith&node=star":      twice,
		"node=star&node=star":       twice,
		"node=&node=star":           twice,
		"node&node":                 twice,
		"%6eode=star&node=smith":    twice,
		"node=bad_name&node=-x":     twice,
	} {
		for _, rq := range []request{
			{method: http.MethodGet, path: "/containers", role: auth.RoleViewer},
			{method: http.MethodPost, path: "/containers", role: auth.RoleAdmin, body: `{}`},
			{method: http.MethodGet, path: "/tasks/" + fwTask, role: auth.RoleViewer},
			{method: http.MethodGet, path: "/containers/" + fwGuest, role: auth.RoleViewer},
			{method: http.MethodDelete, path: "/containers/" + fwGuest, role: auth.RoleAdmin},
			{method: http.MethodGet, path: "/nodes/" + fwStar + "/hardware", role: auth.RoleViewer},
			{method: http.MethodGet, path: "/users", role: auth.RoleAdmin},
			{method: http.MethodGet, path: "/health", role: auth.RoleViewer},
			{method: http.MethodPost, path: "/auth/login", body: `{}`},
		} {
			rq.path = Prefix + rq.path + "?" + q
			rec := e.serve(r.h, rq)
			b := rec.Body.String()
			if rec.Code != 400 || !strings.Contains(b, `"`+httpkit.CodeInvalidRequest+`"`) || !strings.Contains(b, msg) ||
				strings.Contains(b, "zz") || strings.Contains(b, "star") || strings.Contains(b, "nobody") || strings.Contains(b, "bad_name") {
				t.Errorf("%s %s: %d %s", rq.method, rq.path, rec.Code, b)
			}
		}
	}
	// Authentication still comes first.
	if rec := e.serve(r.h, request{method: http.MethodGet, path: Prefix + "/users?x=%zz"}); rec.Code != 401 {
		t.Errorf("without a session: %d", rec.Code)
	}
	if r.f.count() != 0 || r.agent.calls != 0 {
		t.Fatalf("%d forwards, %d agent calls", r.f.count(), r.agent.calls)
	}
	// A query that parses is served as before.
	if rec := e.serve(r.h, request{method: http.MethodGet, path: Prefix + "/containers?node=star&limit=1&limit=2&x=%25zz", role: auth.RoleViewer}); rec.Code != 202 || r.f.count() != 1 {
		t.Errorf("a query that parses: %d, %d forwards", rec.Code, r.f.count())
	}
}

// D2: every forwardable guest route goes by the owner of the path's ID.
func TestEveryGuestRouteByOwner(t *testing.T) {
	e := shared(t)
	for _, rt := range newHandler(Options{}).routes() {
		if rt.scope != scopeGuest {
			continue
		}
		kind, other := routeKind(rt.path), clusterstate.KindVM
		if kind == other {
			other = clusterstate.KindContainer
		}
		for _, c := range []struct {
			name    string
			owner   peerapi.GuestOwnerAnswer
			set     func(r *fwRig)
			forward bool
			code    int
		}{
			{"not found", peerapi.GuestOwnerAnswer{}, nil, false, 0},
			{"another kind", peerapi.GuestOwnerAnswer{Found: true, Kind: other, Owner: fwStar}, nil, false, 0},
			{"this node", peerapi.GuestOwnerAnswer{Found: true, Kind: kind, Owner: fwSelf}, nil, false, 0},
			{"star", peerapi.GuestOwnerAnswer{Found: true, Kind: kind, Owner: fwStar, OwnerName: "star"}, nil, true, 202},
			{"star, no API key", peerapi.GuestOwnerAnswer{Found: true, Kind: kind, Owner: fwStar, OwnerName: "star"},
				func(r *fwRig) { r.f.ans.Peers[1].APIPin = "" }, false, 503},
			{"star, stale list", peerapi.GuestOwnerAnswer{Found: true, Kind: kind, Owner: fwStar, OwnerName: "star"},
				func(r *fwRig) { r.f.fresh = false }, false, 503},
		} {
			r := newFwRig(t, e)
			agent := newRecAgent(fwSelf)
			r.h = NewHandler(Options{Backend: agent, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access,
				Logger: quietLog(), Forward: r.f, Replication: &fakeRepl{}, BackupJobs: &fakeJobs{}, HA: &fakeHA{}, Moves: &fakeMoves{rec: agent.rec}})
			r.f.owners[fwGuest] = c.owner
			if c.set != nil {
				c.set(r)
			}
			rq := request{method: rt.method, path: concretePath(rt), role: auth.RoleAdmin}
			if rt.method != http.MethodGet {
				rq.body = `{}`
			}
			if rt.method == http.MethodPut && strings.HasSuffix(rt.path, "/replication") {
				rq.body = `{"target":null}`
			}
			if rt.method == http.MethodPut && strings.HasSuffix(rt.path, "/backup-job") {
				rq.body = `{"enabled":false}`
			}
			if rt.method == http.MethodPut && strings.HasSuffix(rt.path, "/ha") {
				rq.body = `{"on":false}`
			}
			if b := moveBody(rt.method, rt.path); b != "" {
				rq.body = b
			}
			rec := e.serve(r.h, rq)
			want := c.forward && rt.fwd
			if rt.fwd && (r.f.count() == 1) != want {
				t.Errorf("%s %s, %s: %d forwards, %d %s", rt.method, rt.path, c.name, r.f.count(), rec.Code, rec.Body)
			}
			// This node's agent refuses its console: no VM runs.
			refused := rt.path == consolePath && rec.Code == http.StatusConflict
			switch {
			case c.code == 0 && ((rec.Code >= 300 && !refused) || len(agent.take()) == 0):
				t.Errorf("%s %s, %s: not served here: %d %s", rt.method, rt.path, c.name, rec.Code, rec.Body)
			case c.code != 0 && rec.Code != c.code:
				t.Errorf("%s %s, %s: %d %s", rt.method, rt.path, c.name, rec.Code, rec.Body)
			case c.code == 503 && (!strings.Contains(rec.Body.String(), models.CodeNodeUnreachable) || !strings.Contains(rec.Body.String(), `"node_name":"star"`)):
				t.Errorf("%s %s, %s: %s", rt.method, rt.path, c.name, rec.Body)
			}
		}
	}
}

// errorDetails reads an error answer's details.reason, details.node, its
// message and how many details it has.
func errorDetails(body []byte) (reason, node, message string, n int) {
	var doc struct {
		Error struct {
			Message string         `json:"message"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &doc)
	reason, _ = doc.Error.Details["reason"].(string)
	node, _ = doc.Error.Details["node"].(string)
	return reason, node, doc.Error.Message, len(doc.Error.Details)
}

// D4: the hardware route goes by the ID in its path.
func TestHardwareByPathNode(t *testing.T) {
	e := shared(t)
	for _, c := range []struct {
		name, id string
		set      func(r *fwRig)
		code     int // 202: forwarded
		forward  bool
	}{
		{"this node by the peer list", fwSelf, nil, 200, false},
		{"this node by the agent, skep-cluster not answering", fwSelf, func(r *fwRig) { r.f.ans, r.f.fresh = peerapi.PeersAnswer{}, false }, 200, false},
		{"star", fwStar, nil, 202, true},
		{"star, no API key", fwStar, func(r *fwRig) { r.f.ans.Peers[1].APIPin = "" }, 503, false},
		{"joining", fwJoin, nil, 503, false},
		{"star, stale list", fwStar, func(r *fwRig) { r.f.fresh = false }, 503, false},
		{"no member, stale list", fwTask, func(r *fwRig) { r.f.fresh = false }, 503, false},
		{"no member", fwTask, nil, 404, false},
		{"a name, never resolved", "star", nil, 404, false},
		{"a name, stale list", "star", func(r *fwRig) { r.f.fresh = false }, 404, false},
		{"malformed", "a%20b", nil, 400, false},
	} {
		r := newFwRig(t, e)
		agent := newRecAgent(fwSelf)
		r.h = NewHandler(Options{Backend: agent, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access,
			Logger: quietLog(), Forward: r.f})
		if c.set != nil {
			c.set(r)
		}
		rec := e.serve(r.h, request{method: http.MethodGet, path: Prefix + "/nodes/" + c.id + "/hardware", role: auth.RoleViewer})
		// An ID no member has is the agent's own 404, not the unknown
		// node's: it carries no reason.
		reason, _, _, _ := errorDetails(rec.Body.Bytes())
		if rec.Code != c.code || (r.f.count() == 1) != c.forward || (c.forward && rec.Header().Get(models.NodeHeader) != fwStar) || reason != "" {
			t.Errorf("%s: %d, %d forwards: %s", c.name, rec.Code, r.f.count(), rec.Body)
		}
	}
}

// F6: a body on a route that reads none is neither sent nor refused; one
// of exactly the local limit is sent.
func TestForwardedBodies(t *testing.T) {
	e := shared(t)
	r := newFwRig(t, e)
	r.f.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: "container", Owner: fwStar, OwnerName: "star"}
	big := strings.Repeat("a", maxBodyBytes+1)
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		if rec := e.serve(r.h, request{method: m, path: Prefix + "/containers/" + fwGuest, role: auth.RoleAdmin, body: big}); rec.Code != 202 {
			t.Errorf("%s: %d %s", m, rec.Code, rec.Body)
		}
	}
	for _, s := range r.f.sent {
		if len(s.Body) != 0 {
			t.Errorf("%s: a body of %d bytes was sent", s.Method, len(s.Body))
		}
	}
	if rec := e.serve(r.h, request{method: http.MethodPut, path: Prefix + "/containers/" + fwGuest, role: auth.RoleAdmin, body: big}); rec.Code != 400 {
		t.Errorf("a PUT over the limit: %d", rec.Code)
	}
	if rec := e.serve(r.h, request{method: http.MethodPut, path: Prefix + "/containers/" + fwGuest, role: auth.RoleAdmin, body: big[1:]}); rec.Code != 202 || len(r.f.sent[2].Body) != maxBodyBytes {
		t.Errorf("a PUT at the limit: %d", rec.Code)
	}
}

// D21: every forwardable route, across three skep-apis: the owner's or the
// named node's agent runs it as the user, with the origin node and the
// envelope; the origin's agent sees nothing; both sides record the user.
func TestEveryRouteAcrossThreeNodes(t *testing.T) {
	e := shared(t)
	r := newThreeNodes(t, e)
	ops := map[string]string{
		"GET /vms/{id}": "VM", "POST /vms/{id}/actions": "VMAction", "PUT /vms/{id}": "UpdateVM", "DELETE /vms/{id}": "DeleteVM",
		"GET /vms/{id}/snapshots": "Snapshots", "POST /vms/{id}/snapshots": "CreateSnapshot", "GET /vms/{id}/snapshots/{sid}": "Snapshot",
		"DELETE /vms/{id}/snapshots/{sid}": "DeleteSnapshot", "POST /vms/{id}/snapshots/{sid}/rollback": "RollbackSnapshot",
		"POST /vms/{id}/clone": "CloneVM", "GET /containers/{id}": "Container", "POST /containers/{id}/actions": "ContainerAction",
		"PUT /containers/{id}": "UpdateContainer", "DELETE /containers/{id}": "DeleteContainer",
		"GET /containers/{id}/console-log": "ContainerConsoleLog", "GET /containers/{id}/snapshots": "ContainerSnapshots",
		"POST /containers/{id}/snapshots": "CreateContainerSnapshot", "GET /containers/{id}/snapshots/{sid}": "ContainerSnapshot",
		"DELETE /containers/{id}/snapshots/{sid}":        "DeleteContainerSnapshot",
		"POST /containers/{id}/snapshots/{sid}/rollback": "RollbackContainerSnapshot", "POST /containers/{id}/clone": "CloneContainer",
		"GET /tasks/{id}": "Task", "POST /tasks/{id}/cancel": "CancelTask", "GET /system": "System", "GET /tasks": "Tasks",
		"GET /vms": "VMs", "POST /vms": "CreateVM", "GET /containers": "Containers", "POST /containers": "CreateContainer",
		"GET /storage/pools": "StoragePools", "GET /storage/datasets": "StorageDatasets", "GET /storage/media": "Media",
		"GET /metrics": "Metrics", "GET /storage/template-sources": "TemplateSources", "GET /storage/templates": "Templates",
		"POST /storage/templates": "CreateTemplate", "GET /storage/templates/{id}": "Template",
		"DELETE /storage/templates/{id}": "DeleteTemplate", "GET /nodes/{id}/hardware": "Hardware",
		// The replication routes check the guest on the owner's agent
		// first (step 9a-2b).
		"GET /vms/{id}/replication": "VM", "PUT /vms/{id}/replication": "VM", "POST /vms/{id}/replication/run": "VM",
		"GET /containers/{id}/replication": "Container", "PUT /containers/{id}/replication": "Container",
		"POST /containers/{id}/replication/run": "Container",
		"GET /replicas":                         "NodeReplicas", "DELETE /replicas/{guest_id}": "DiscardLeftOver",
		// Backups (step 9a-3a): a guest's backup reads the guest first;
		// a restore reads the node's list first.
		"POST /vms/{id}/backups": "VM", "POST /containers/{id}/backups": "Container",
		"GET /backups": "Backups", "POST /backups/restore": "Backups",
		// The backup-job routes read the guest first (step 9a-3c).
		"GET /vms/{id}/backup-job": "VM", "PUT /vms/{id}/backup-job": "VM",
		"GET /containers/{id}/backup-job": "Container", "PUT /containers/{id}/backup-job": "Container",
		// The HA routes read the guest first (step 9c-1b1).
		"GET /vms/{id}/ha": "VM", "PUT /vms/{id}/ha": "VM", "GET /containers/{id}/ha": "Container", "PUT /containers/{id}/ha": "Container",
		"GET /ha/set-aside": "SetAsides", "POST /ha/set-aside/{id}/discard": "DiscardSetAside",
		// The move routes are the mover's (step 9b-1a); the test's mover
		// records its calls as the agent's.
		"POST /vms/{id}/move": "move.start", "GET /vms/{id}/move": "move.show", "POST /vms/{id}/move/abort": "move.abort",
		"POST /containers/{id}/move": "move.start", "GET /containers/{id}/move": "move.show", "POST /containers/{id}/move/abort": "move.abort",
	}
	bodies := map[string]string{
		"POST /vms/{id}/actions": `{"action":"stop"}`, "POST /containers/{id}/actions": `{"action":"stop"}`,
		"POST /vms/{id}/clone": `{"name":"cl-vm"}`, "POST /containers/{id}/clone": `{"name":"cl-ct"}`,
		"POST /vms": `{"name":"new-vm"}`, "POST /containers": `{"name":"new-ct","template_id":"x"}`,
		"PUT /vms/{id}/replication": `{"target":"langrishe"}`, "PUT /containers/{id}/replication": `{"target":"langrishe"}`,
		"POST /backups/restore":           `{"backup_id":"` + fwBackup + `","mode":"new"}`,
		"POST /ha/set-aside/{id}/discard": `{"guest_id":"` + fwGuest + `"}`,
		"PUT /vms/{id}/ha":                `{"on":true}`, "PUT /containers/{id}/ha": `{"on":false}`,
		"PUT /vms/{id}/backup-job":         `{"enabled":true,"keep":2}`,
		"PUT /containers/{id}/backup-job":  `{"enabled":false}`,
		"POST /vms/{id}/move":              `{"to":"star"}`,
		"POST /containers/{id}/move":       `{"to":"star"}`,
		"POST /vms/{id}/move/abort":        `{"move_id":"` + testMoveID + `"}`,
		"POST /containers/{id}/move/abort": `{"move_id":"` + testMoveID + `"}`,
	}
	for _, rt := range newHandler(Options{}).routes() {
		if !rt.fwd || rt.path == consolePath { // a stream: console_forward_test.go
			continue
		}
		key := rt.method + " " + rt.path
		r.m.mu.Lock()
		r.m.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: routeKind(rt.path), Owner: r.star.id, OwnerName: "star"}
		r.m.mu.Unlock()
		path := concretePath(rt)
		switch rt.scope {
		case scopeNode:
			path += "?node=star&limit=1&cursor=abc"
			if rt.method != http.MethodGet {
				path = concretePath(rt) + "?node=" + r.star.id
			}
		case scopeNodePath:
			path = Prefix + "/nodes/" + r.star.id + "/hardware"
		}
		rq := request{method: rt.method, path: path, role: auth.RoleAdmin}
		if rt.method != http.MethodGet {
			rq.body = `{}`
			if b := bodies[key]; b != "" {
				rq.body = b
			}
		}
		rec := e.serve(r.smith.h, rq)
		if rec.Code >= 300 || rec.Header().Get(models.NodeHeader) != r.star.id {
			t.Errorf("%s: %d %v %s", key, rec.Code, rec.Header(), rec.Body)
			r.star.agent.take()
			continue
		}
		rid := rec.Header().Get("X-Request-ID")
		calls := r.star.agent.take()
		if strings.HasPrefix(rt.path, "/replicas") {
			// Served by star's replication service, as the user, with
			// smith's envelope (step 9a-2c, D15, D16).
			got := r.star.repl.takeCallers()
			if len(got) != 1 || got[0].op != ops[key] || got[0].caller.ActorID != e.ids[auth.RoleAdmin] ||
				got[0].caller.OriginNode != r.smith.id || !strings.HasPrefix(got[0].caller.Envelope, "v1.") || len(calls) != 0 {
				t.Errorf("%s: star's replication service saw %+v, its agent %+v", key, got, calls)
			}
			continue
		}
		if len(calls) == 0 || calls[0].op != ops[key] || calls[0].caller.ActorID != e.ids[auth.RoleAdmin] ||
			calls[0].caller.OriginNode != r.smith.id || !strings.HasPrefix(calls[0].caller.Envelope, "v1.") || calls[0].caller.RequestID != rid {
			t.Errorf("%s: star's agent saw %+v", key, calls)
		}
		if n := len(r.smith.agent.take()) + len(r.langrishe.agent.take()); n != 0 {
			t.Errorf("%s: another agent was asked", key)
		}
		if strings.HasPrefix(rec.Body.String(), `{"items"`) && rt.path == "/tasks" && !strings.Contains(rec.Body.String(), "after-abc") {
			t.Errorf("%s: the cursor did not arrive: %s", key, rec.Body)
		}
		if rt.method != http.MethodGet {
			if e.auditCount(t, "request_id = ? AND action = ? AND actor_id = ?", rid, ActionForwardSend, e.ids[auth.RoleAdmin]) != 1 ||
				e.auditCount(t, "request_id = ? AND action <> ? AND actor_id = ? AND details LIKE ?", rid, ActionForwardSend,
					e.ids[auth.RoleAdmin], "%\"origin_node\":\""+r.smith.id+"\"%") != 1 {
				t.Errorf("%s: the user is not recorded on both sides", key)
			}
		}
	}
	// The created guests and clones are star's, in the one inventory.
	for _, g := range r.cl.Machine().Guests().Guests {
		if g.Owner != r.star.id {
			t.Errorf("%s is owned by %s", g.Name, g.Owner)
		}
	}
	// With the restored guest (step 9a-3a).
	if n := len(r.cl.Machine().Guests().Guests); n != 5 {
		t.Errorf("%d guests in the inventory", n)
	}
	// A list without the parameter, and with this node's name: here.
	for _, p := range []string{"/containers", "/containers?node=smith"} {
		rec := e.serve(r.smith.h, request{method: http.MethodGet, path: Prefix + p, role: auth.RoleViewer})
		if rec.Code != 200 || rec.Header().Get(models.NodeHeader) != "" || len(r.smith.agent.take()) != 1 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
}

// D5, V3, V4: a create with a node parameter is handed over whole: the
// origin's inventory socket and agent see no call, the receiver reserves
// the name and owns the guest; the same name again from a third node is
// refused as taken, naming the owner.
func TestCreateOnAnotherNode(t *testing.T) {
	e := shared(t)
	r := newThreeNodes(t, e)
	create := func(st *nodeStack, path, body string) *httptestResponse {
		return e.serve(st.h, request{method: http.MethodPost, path: Prefix + path, role: auth.RoleOperator, body: body})
	}
	for _, k := range []struct{ path, kind, body, code string }{
		{"/containers", clusterstate.KindContainer, `{"name":"fa1","template_id":"x"}`, models.CodeContainerNameTaken},
		{"/vms", clusterstate.KindVM, `{"name":"fa1"}`, models.CodeVMNameTaken},
	} {
		rec := create(r.smith, k.path+"?node=star", k.body)
		if rec.Code != 202 || rec.Header().Get(models.NodeHeader) != r.star.id || !strings.HasPrefix(rec.Header().Get("Location"), Prefix+k.path+"/") {
			t.Fatalf("%s: %d %v %s", k.kind, rec.Code, rec.Header(), rec.Body)
		}
		id := strings.TrimPrefix(rec.Header().Get("Location"), Prefix+k.path+"/")
		if r.smith.sock.Calls != 0 || len(r.smith.agent.take()) != 0 || r.langrishe.sock.Calls != 0 {
			t.Fatalf("%s: the origin wrote to the inventory or asked its agent", k.kind)
		}
		if r.star.sock.Calls != 2 { // the reservation and the guest
			t.Fatalf("%s: star's socket saw %d calls", k.kind, r.star.sock.Calls)
		}
		inv := r.cl.Machine().Guests()
		found := false
		for _, g := range inv.Guests {
			if g.ID == id {
				found = g.Owner == r.star.id && g.Name == "fa1" && g.Kind == k.kind && g.TaskID != "" && g.Key != ""
			}
		}
		if !found || len(inv.Reservations) != 0 {
			t.Fatalf("%s: inventory %+v", k.kind, inv)
		}
		// The new guest through a third node, by its ID.
		if rec := e.serve(r.langrishe.h, request{method: http.MethodGet, path: Prefix + k.path + "/" + id, role: auth.RoleViewer}); rec.Code != 200 || rec.Header().Get(models.NodeHeader) != r.star.id {
			t.Fatalf("%s through langrishe: %d", k.kind, rec.Code)
		}
		r.star.agent.take()
		r.star.sock.Calls = 0
		// Taken: on a third node, and on star through smith again.
		for name, rec := range map[string]*httptestResponse{
			"on langrishe":       create(r.langrishe, k.path, k.body),
			"on star via smith":  create(r.smith, k.path+"?node="+r.star.id, k.body),
			"on langrishe, node": create(r.smith, k.path+"?node=langrishe", k.body),
		} {
			if rec.Code != 409 || errorOf(t, rec.Body.Bytes()).Code != k.code || !strings.Contains(rec.Body.String(), "star") {
				t.Errorf("%s %s: %d %s", k.kind, name, rec.Code, rec.Body)
			}
		}
		if len(r.star.agent.take())+len(r.langrishe.agent.take())+len(r.smith.agent.take()) != 0 || r.smith.sock.Calls != 0 {
			t.Errorf("%s: a taken name reached an agent, or smith's socket", k.kind)
		}
		r.star.sock.Calls, r.langrishe.sock.Calls = 0, 0
	}
	// D5: the origin does not decode the body; star's handler refuses it.
	if rec := create(r.smith, "/containers?node=star", `not json`); rec.Code != 400 || rec.Header().Get(models.NodeHeader) != r.star.id {
		t.Errorf("a body that is not JSON: %d %v", rec.Code, rec.Header())
	}
}

// D22: a receiver without quorum refuses a forwarded create, update and
// delete with its own 503 no_quorum, passed through, and serves a
// forwarded list; an update that removes a disk is refused by the
// receiver for a user without vm:delete.
func TestReceiverGateAndBodyPermission(t *testing.T) {
	e := freshEnv(t)
	r := newThreeNodes(t, e)
	r.m.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: "vm", Owner: r.star.id, OwnerName: "star"}
	r.star.quorum.Store(false)
	for _, rq := range []request{
		{method: http.MethodPost, path: "/vms?node=star", body: `{"name":"nq"}`},
		{method: http.MethodPut, path: "/vms/" + fwGuest, body: `{}`},
		{method: http.MethodDelete, path: "/vms/" + fwGuest},
	} {
		rq.path, rq.role = Prefix+rq.path, auth.RoleAdmin
		rec := e.serve(r.smith.h, rq)
		eb := errorOf(t, rec.Body.Bytes())
		if rec.Code != 503 || eb.Code != auth.CodeNoQuorum || eb.Details["reason"] != "no_quorum" || rec.Header().Get(models.NodeHeader) != r.star.id ||
			rec.Header().Get(QuorumHeader) != "" {
			t.Errorf("%s: %d %v %s", rq.method, rec.Code, rec.Header(), rec.Body)
		}
		rid := rec.Header().Get("X-Request-ID")
		if e.auditCount(t, "request_id = ? AND action = ? AND details LIKE ?", rid, ActionNoQuorum, "%\"origin_node\":\""+r.smith.id+"\"%") != 1 ||
			e.auditCount(t, "request_id = ? AND action = ? AND details LIKE ?", rid, ActionForwardSend, "%\"status\":503%") != 1 {
			t.Errorf("%s: not audited on both sides", rq.method)
		}
	}
	if len(r.star.agent.take()) != 0 || r.star.sock.Calls != 0 {
		t.Fatal("a refused request reached star's agent or inventory")
	}
	if rec := e.serve(r.smith.h, request{method: http.MethodGet, path: Prefix + "/vms?node=star", role: auth.RoleAdmin}); rec.Code != 200 || rec.Header().Get(models.NodeHeader) != r.star.id {
		t.Errorf("a forwarded list: %d", rec.Code)
	}
	r.star.quorum.Store(true)
	r.star.agent.take()
	// A role with vm:write and without vm:delete.
	if _, err := e.db.Exec(`INSERT INTO roles (id, name, permissions) VALUES ('vmwriter', 'vmwriter', '["vm:read","vm:write"]')`); err != nil {
		t.Fatal(err)
	}
	u, err := e.createWithLocalRole(context.Background(), "writer", "vmwriter")
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.authn.Login(context.Background(), auth.LoginRequest{Username: "writer", Password: testPassword, Kind: auth.BearerSession, SourceIP: "192.0.2.201"})
	if err != nil {
		t.Fatal(err)
	}
	e.tokens["writer"], e.ids["writer"] = res.Token, u.ID
	put := func(body string) *httptestResponse {
		return e.serve(r.smith.h, request{method: http.MethodPut, path: Prefix + "/vms/" + fwGuest, role: "writer", body: body})
	}
	rec := put(`{"remove_disks":[1]}`)
	var er models.ErrorResponse
	if rec.Code != 403 || rec.Header().Get(models.NodeHeader) != r.star.id || json.Unmarshal(rec.Body.Bytes(), &er) != nil ||
		er.Error.Details["permission"] != auth.PermVMDelete || len(r.star.agent.take()) != 0 {
		t.Fatalf("remove_disks: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if e.auditCount(t, "request_id = ? AND action = ? AND details LIKE ?", rec.Header().Get("X-Request-ID"), auth.ActionDenied, "%\"origin_node\":\""+r.smith.id+"\"%") != 1 {
		t.Error("star's denial is not audited with the origin node")
	}
	if rec := put(`{}`); rec.Code != 202 || rec.Header().Get(models.NodeHeader) != r.star.id {
		t.Errorf("an update without remove_disks: %d %s", rec.Code, rec.Body)
	}
}

var _ Forwarding = (*forward.Node)(nil)
