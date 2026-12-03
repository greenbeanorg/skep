package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/pkg/client"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeJails is the jail side of the API, in memory. Every write answers
// with task-1, which fakeBackend reports as succeeded.
type fakeJails struct {
	mu    sync.Mutex
	jails []models.Container
	acts  []string
	snaps []models.Snapshot
	log   models.ContainerConsoleLog
}

const fakeJailID = "1c1c6f4e-5d0c-4a52-9a43-0d2f8a1f3c33"
const fakeJailCloneID = "2d2d6f4e-5d0c-4a52-9a43-0d2f8a1f3c44"
const fakeTemplateID = "3e3e6f4e-5d0c-4a52-9a43-0d2f8a1f3c55"

func (f *fakeJails) task(typ, id string) models.Task {
	return models.Task{ID: "task-1", Type: typ, Status: models.TaskPending, ResourceType: models.ContainerResource, ResourceID: id}
}

func (f *fakeJails) Containers(context.Context, models.ContainerListOptions) (models.ContainerList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return models.ContainerList{Items: append([]models.Container{}, f.jails...)}, nil
}

func (f *fakeJails) Container(_ context.Context, id string) (models.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, j := range f.jails {
		if j.ID == id {
			return j, nil
		}
	}
	return models.Container{}, models.ErrNotFound
}

func (f *fakeJails) ContainerConsoleLog(context.Context, string) (models.ContainerConsoleLog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.log, nil
}

func (f *fakeJails) CreateContainer(_ context.Context, req models.ContainerCreate) (models.ContainerCreated, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	jid := 7
	j := models.Container{ID: fakeJailID, Name: req.Name, Hostname: req.Name, TemplateID: req.TemplateID, TemplateName: "lab-tpl",
		Pool: "zroot", Release: "15.1-RELEASE", DesiredState: "stopped", State: "running", JID: &jid, Provisioned: true,
		NICs: []models.ContainerNIC{{Slot: 0, Bridge: "bridge1", MACAddress: "58:9c:fc:00:00:01", Interface: "skep0",
			IPv4: models.ContainerIPv4{Mode: "static", Address: "192.0.2.10/24", Gateway: "192.0.2.1"}}},
		Limits: models.ContainerLimits{Memory: 256 << 20, CPUPercent: 50}}
	f.jails = append(f.jails, j)
	return models.ContainerCreated{Container: j, Task: f.task(models.TaskContainerCreate, j.ID)}, nil
}

func (f *fakeJails) UpdateContainer(context.Context, string, models.ContainerUpdate) (models.Task, error) {
	return models.Task{}, models.ErrNotFound
}

func (f *fakeJails) DeleteContainer(_ context.Context, id string) (models.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acts = append(f.acts, "delete "+id)
	return f.task(models.TaskContainerDelete, id), nil
}

func (f *fakeJails) ContainerAction(_ context.Context, id string, act models.ContainerAction) (models.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := act.Action
	if act.Timeout != nil {
		a += " timeout"
	}
	f.acts = append(f.acts, a+" "+id)
	return f.task("container."+act.Action, id), nil
}

func (f *fakeJails) ContainerSnapshots(context.Context, string) (models.SnapshotList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return models.SnapshotList{Items: append([]models.Snapshot{}, f.snaps...)}, nil
}

func (f *fakeJails) ContainerSnapshot(context.Context, string, string) (models.Snapshot, error) {
	return models.Snapshot{}, models.ErrNotFound
}

func (f *fakeJails) CreateContainerSnapshot(_ context.Context, id string, req models.SnapshotCreate) (models.SnapshotCreated, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sn := models.Snapshot{ID: fakeSnapID, ResourceKind: "container", ResourceID: id, Name: req.Name, Description: req.Description,
		Consistency: "crash_consistent", Provisioned: true, Clones: []models.SnapshotClone{}}
	f.snaps = append(f.snaps, sn)
	f.acts = append(f.acts, "snapshot "+req.Name)
	return models.SnapshotCreated{Snapshot: sn, Task: f.task(models.TaskContainerSnapshotCreate, id)}, nil
}

func (f *fakeJails) RollbackContainerSnapshot(_ context.Context, id, snapID string, req models.SnapshotRollback) (models.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := "rollback " + snapID
	if req.DestroyNewer {
		a += " destroy_newer"
	}
	f.acts = append(f.acts, a)
	return f.task(models.TaskContainerSnapshotRollback, id), nil
}

func (f *fakeJails) DeleteContainerSnapshot(_ context.Context, id, snapID string) (models.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acts = append(f.acts, "delete-snapshot "+snapID)
	return f.task(models.TaskContainerSnapshotDelete, id), nil
}

func (f *fakeJails) CloneContainer(_ context.Context, id string, req models.ContainerClone) (models.ContainerCreated, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acts = append(f.acts, "clone "+req.Name+" from "+req.SnapshotID)
	j := models.Container{ID: fakeJailCloneID, Name: req.Name, State: "stopped"}
	return models.ContainerCreated{Container: j, Task: f.task(models.TaskContainerClone, id)}, nil
}

func TestJailCommands(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")

	def := `{"name":"jail1","template_id":"` + fakeTemplateID + `","nics":[{"bridge":"bridge1","ipv4":{"mode":"static","address":"192.0.2.10/24","gateway":"192.0.2.1"}}]}`
	out, errOut, err := skepctl(stateDir, nil, def, "jail", "create", "-f", "-", "--wait")
	if err != nil || !strings.Contains(out, "jail jail1 ("+fakeJailID+") created; task task-1 is succeeded") {
		t.Fatalf("create: %v\n%s%s", err, out, errOut)
	}
	// A typo is an error, not an ignored setting.
	if _, _, err := skepctl(stateDir, nil, `{"name":"x","template":"y"}`, "jail", "create", "-f", "-"); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("unknown field: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "create"); err == nil || !strings.Contains(err.Error(), "-f FILE is required") {
		t.Errorf("create without -f: %v", err)
	}

	out, _, err = skepctl(stateDir, nil, "", "jail", "list")
	if err != nil || !strings.Contains(out, "jail1") || !strings.Contains(out, fakeJailID) || !strings.Contains(out, "lab-tpl") || !strings.Contains(out, "TEMPLATE") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	out, _, err = skepctl(stateDir, nil, "", "jail", "show", "jail1")
	for _, want := range []string{"State:          running", "JID:            7", "lab-tpl (" + fakeTemplateID + ")",
		"memory 256.0 MiB, cpu 50%", "skep0", "static 192.0.2.10/24 via 192.0.2.1"} {
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("show by name lacks %q: %v\n%s", want, err, out)
		}
	}
	if out, _, err := skepctl(stateDir, nil, "", "jail", "show", fakeJailID, "--json"); err != nil || !strings.Contains(out, `"template_name": "lab-tpl"`) {
		t.Errorf("show --json: %v\n%s", err, out)
	}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "show", "nope"); err == nil || !strings.Contains(err.Error(), `no jail is named "nope"`) {
		t.Errorf("an unknown name: %v", err)
	}

	for _, args := range [][]string{
		{"jail", "start", "jail1", "--wait"},
		{"jail", "stop", fakeJailID, "--timeout", "30"},
		{"jail", "restart", "jail1"},
		{"jail", "delete", "jail1", "--json"},
	} {
		if out, errOut, err := skepctl(stateDir, nil, "", args...); err != nil {
			t.Errorf("%v: %v\n%s%s", args, err, out, errOut)
		}
	}
	want := []string{"start " + fakeJailID, "stop timeout " + fakeJailID, "restart " + fakeJailID, "delete " + fakeJailID}
	if got := strings.Join(s.jails.acts, ","); got != strings.Join(want, ",") {
		t.Errorf("actions = %s", got)
	}
	// No force stop for jails, and no --timeout on a start.
	if _, _, err := skepctl(stateDir, nil, "", "jail", "force-stop", "jail1"); err == nil || !strings.Contains(err.Error(), `unknown jail command "force-stop"`) {
		t.Errorf("force-stop: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "start", "jail1", "--timeout", "5"); err == nil {
		t.Error("start took --timeout")
	}

	// The console log: the jail wrote it, so it is cleaned in text; a cut
	// beginning is said on stderr; --json is the API's answer.
	s.jails.mu.Lock()
	s.jails.log = models.ContainerConsoleLog{Text: "Starting sshd.\n\x1b[2Jowned\u202e\nlast line", Truncated: true}
	s.jails.mu.Unlock()
	out, errOut, err = skepctl(stateDir, nil, "", "jail", "console-log", "jail1")
	if err != nil || out != "Starting sshd.\n [2Jowned\nlast line\n" || !strings.Contains(errOut, "beginning was cut") {
		t.Errorf("console-log: %v\n%q\n%q", err, out, errOut)
	}
	out, errOut, err = skepctl(stateDir, nil, "", "jail", "console-log", "jail1", "--json")
	if err != nil || !strings.Contains(out, `"truncated": true`) || strings.Contains(errOut, "cut") {
		t.Errorf("console-log --json: %v\n%s%s", err, out, errOut)
	}

	// A viewer is refused by the server.
	viewerDir := filepath.Join(t.TempDir(), "viewer")
	login(t, s, viewerDir, "vera")
	if _, _, err := skepctl(viewerDir, nil, "", "jail", "start", fakeJailID); err == nil {
		t.Error("a viewer started a jail")
	}
	if out, _, err := skepctl(viewerDir, nil, "", "jail", "list"); err != nil || !strings.Contains(out, "jail1") {
		t.Errorf("a viewer cannot list jails: %v", err)
	}
}

func TestJailSnapshotCommands(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	if _, _, err := skepctl(stateDir, nil, `{"name":"jail1","template_id":"`+fakeTemplateID+`"}`, "jail", "create", "-f", "-"); err != nil {
		t.Fatal(err)
	}

	out, errOut, err := skepctl(stateDir, nil, "", "jail", "snapshot", "create", "jail1", "before-upgrade", "--description", "x", "--wait")
	if err != nil || !strings.Contains(out, "snapshot before-upgrade ("+fakeSnapID+") of jail1, crash-consistent (taken while running); task task-1 is succeeded") {
		t.Fatalf("create: %v\n%s%s", err, out, errOut)
	}
	out, _, err = skepctl(stateDir, nil, "", "jail", "snapshot", "list", "jail1")
	if err != nil || !strings.Contains(out, "before-upgrade") || !strings.Contains(out, fakeSnapID) || !strings.Contains(out, "CONSISTENCY") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	for _, args := range [][]string{
		{"jail", "snapshot", "rollback", "jail1", "before-upgrade"},
		{"jail", "snapshot", "rollback", fakeJailID, fakeSnapID, "--destroy-newer", "--wait"},
		{"jail", "snapshot", "delete", "jail1", "before-upgrade", "--json"},
	} {
		if out, errOut, err := skepctl(stateDir, nil, "", args...); err != nil {
			t.Errorf("%v: %v\n%s%s", args, err, out, errOut)
		}
	}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "snapshot", "delete", "jail1", "nope"); err == nil || !strings.Contains(err.Error(), `jail jail1 has no snapshot "nope"`) {
		t.Errorf("unknown snapshot: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "snapshot", "create", "jail1"); err == nil {
		t.Error("create without a name was accepted")
	}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "snapshot", "undo", "jail1"); err == nil || !strings.Contains(err.Error(), `unknown jail snapshot command "undo"`) {
		t.Errorf("unknown snapshot command: %v", err)
	}

	out, errOut, err = skepctl(stateDir, nil, "", "jail", "clone", "jail1", "jail2", "--snapshot", "before-upgrade")
	if err != nil || !strings.Contains(out, "jail jail2 ("+fakeJailCloneID+") cloned from jail1") || !strings.Contains(out, "same guest") || !strings.Contains(out, "/etc/hostid") {
		t.Fatalf("clone: %v\n%s%s", err, out, errOut)
	}
	out, errOut, err = skepctl(stateDir, nil, "", "jail", "clone", "jail1", "jail3", "--json")
	if err != nil || strings.Contains(out, "same guest") || !strings.Contains(errOut, "same guest") || !strings.Contains(out, `"name": "jail3"`) {
		t.Fatalf("clone --json: %v\n%s%s", err, out, errOut)
	}

	want := []string{"snapshot before-upgrade", "rollback " + fakeSnapID, "rollback " + fakeSnapID + " destroy_newer",
		"delete-snapshot " + fakeSnapID, "clone jail2 from " + fakeSnapID, "clone jail3 from "}
	if got := strings.Join(s.jails.acts, ","); got != strings.Join(want, ",") {
		t.Errorf("actions = %s\nwant      %s", got, strings.Join(want, ","))
	}
	// The VM commands are untouched by the jail ones.
	if len(s.vms(t).acts) != 0 {
		t.Errorf("a jail command reached the VMs: %v", s.vms(t).acts)
	}

	// A viewer lists, and the server refuses its snapshot.
	viewerDir := filepath.Join(t.TempDir(), "viewer")
	login(t, s, viewerDir, "vera")
	if out, _, err := skepctl(viewerDir, nil, "", "jail", "snapshot", "list", "jail1"); err != nil || !strings.Contains(out, "before-upgrade") {
		t.Errorf("a viewer cannot list snapshots: %v", err)
	}
	if _, _, err := skepctl(viewerDir, nil, "", "jail", "snapshot", "create", "jail1", "v"); err == nil {
		t.Error("a viewer took a snapshot")
	}
}

// --node on every jail command, as TestNodeFlag for the VM commands: node
// routes with ?node=star, guest routes by the jail's ID and never with a
// node parameter; a jail on star is found by its name with --node and not
// without; values from the server are cleaned.
func TestJailNodeFlag(t *testing.T) {
	s := newStack(t)
	const farJail, starID = "4f4f6f4e-5d0c-4a52-9a43-0d2f8a1f3c66", "b2b2b2b2-0000-4000-8000-00000000000b"
	far := models.Container{ID: farJail, Name: "far1", TemplateName: "lab-tpl\x1b[31m", DesiredState: "stopped", State: "stopped\x1b[2J"}
	task := models.Task{ID: "task-far", NodeID: starID, Type: "container.x\x1b[2J", Status: models.TaskSucceeded}
	snap := models.Snapshot{ID: fakeSnapID, Name: "s1"}
	var mu sync.Mutex
	var seen []string
	s.other = func(w http.ResponseWriter, r *http.Request) bool {
		path := strings.TrimPrefix(r.URL.Path, client.Prefix)
		node, named := r.URL.Query()["node"]
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		guest := strings.HasPrefix(path, "/containers/")
		if guest && named {
			t.Errorf("a guest route got a node parameter: %s", r.URL)
		}
		answer := func(code int, v any) bool {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(v)
			return true
		}
		switch {
		case guest && strings.HasPrefix(path, "/containers/"+farJail):
			switch {
			case strings.HasSuffix(path, "/snapshots") && r.Method == http.MethodGet:
				return answer(200, models.SnapshotList{Items: []models.Snapshot{snap}})
			case strings.HasSuffix(path, "/snapshots"):
				return answer(202, models.SnapshotCreated{Snapshot: snap, Task: task})
			case strings.HasSuffix(path, "/clone"):
				return answer(202, models.ContainerCreated{Container: models.Container{ID: fakeJailCloneID, Name: "far2"}, Task: task})
			case strings.HasSuffix(path, "/console-log"):
				return answer(200, models.ContainerConsoleLog{Text: "far log\x1b[31m\n"})
			case r.Method == http.MethodGet:
				return answer(200, far)
			}
			return answer(202, task)
		case !named || (node[0] != "star" && node[0] != starID):
			return false
		case path == "/tasks/task-far":
			return answer(200, models.TaskDetail{Task: task})
		case path == "/containers" && r.Method == http.MethodGet:
			return answer(200, models.ContainerList{Items: []models.Container{far}})
		case path == "/containers":
			return answer(202, models.ContainerCreated{Container: far, Task: task})
		}
		t.Errorf("unexpected for star: %s %s", r.Method, r.URL)
		return false
	}
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	run := func(stdin string, args ...string) (string, string, []string, error) {
		mu.Lock()
		seen = nil
		mu.Unlock()
		out, errOut, err := skepctl(stateDir, nil, stdin, args...)
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(out+errOut, "\x1b") {
			t.Errorf("%v: an escape sequence reached the terminal: %q", args, out+errOut)
		}
		return out, errOut, seen, err
	}
	def := `{"name":"far1","template_id":"` + fakeTemplateID + `"}`
	const list, jailPath = "GET /api/v1/containers?limit=200&node=star", "/api/v1/containers/" + farJail
	for _, c := range []struct {
		args []string
		in   string
		out  string
		reqs []string
	}{
		{[]string{"jail", "list"}, "", "far1", []string{list}},
		{[]string{"jail", "create", "-f", "-", "--wait"}, def, "jail far1", []string{"POST /api/v1/containers?node=star", "GET /api/v1/tasks/task-far?node=" + starID}},
		{[]string{"jail", "show", "far1"}, "", farJail, []string{list}},
		{[]string{"jail", "console-log", "far1"}, "", "far log", []string{list, "GET " + jailPath + "/console-log"}},
		{[]string{"jail", "start", "far1", "--wait"}, "", "far1", []string{list, "POST " + jailPath + "/actions", "GET /api/v1/tasks/task-far?node=" + starID}},
		{[]string{"jail", "stop", "far1"}, "", "far1", []string{list, "POST " + jailPath + "/actions"}},
		{[]string{"jail", "restart", "far1"}, "", "far1", []string{list, "POST " + jailPath + "/actions"}},
		{[]string{"jail", "delete", "far1"}, "", "far1", []string{list, "DELETE " + jailPath}},
		{[]string{"jail", "clone", "far1", "far2", "--snapshot", "s1"}, "", "far2", []string{list, "GET " + jailPath + "/snapshots", "POST " + jailPath + "/clone"}},
		{[]string{"jail", "snapshot", "list", "far1"}, "", "s1", []string{list, "GET " + jailPath + "/snapshots"}},
		{[]string{"jail", "snapshot", "create", "far1", "s1"}, "", "s1", []string{list, "POST " + jailPath + "/snapshots"}},
		{[]string{"jail", "snapshot", "rollback", "far1", "s1"}, "", "s1", []string{list, "GET " + jailPath + "/snapshots", "POST " + jailPath + "/snapshots/" + fakeSnapID + "/rollback"}},
		{[]string{"jail", "snapshot", "delete", "far1", "s1"}, "", "s1", []string{list, "GET " + jailPath + "/snapshots", "DELETE " + jailPath + "/snapshots/" + fakeSnapID}},
	} {
		out, errOut, reqs, err := run(c.in, append(append([]string{}, c.args...), "--node", "star")...)
		if err != nil || !strings.Contains(out, c.out) || strings.Join(reqs, "\n") != strings.Join(c.reqs, "\n") {
			t.Errorf("%v: %v\n%s%s\nsent:\n%s\nwant:\n%s", c.args, err, out, errOut, strings.Join(reqs, "\n"), strings.Join(c.reqs, "\n"))
		}
		// A jail by its name without --node is looked up here, and not found.
		if c.args[1] != "list" && c.args[1] != "create" {
			if _, _, reqs, err := run("", c.args...); err == nil || !strings.Contains(err.Error(), `no jail is named "far1"`) ||
				strings.Join(reqs, "\n") != "GET /api/v1/containers?limit=200" {
				t.Errorf("%v without --node: %v, sent %v", c.args, err, reqs)
			}
		}
	}
	// By the jail's ID --node is not needed and not sent.
	if _, _, reqs, err := run("", "jail", "stop", farJail, "--node", "star"); err != nil || strings.Join(reqs, "\n") != "GET "+jailPath+"\nPOST "+jailPath+"/actions" {
		t.Errorf("by ID: %v %v", err, reqs)
	}
	// Without --node the list carries no parameter.
	if _, _, reqs, err := run("", "jail", "list"); err != nil || len(reqs) != 1 || strings.Contains(reqs[0], "node=") {
		t.Errorf("list: %v %v", err, reqs)
	}
	// The usage texts name the flag and the commands.
	for _, u := range []string{usage, jailUsage, jailSnapshotUsage} {
		if !strings.Contains(u, "--node NODE") {
			t.Errorf("a usage text lacks --node:\n%s", u)
		}
	}
	for _, cmd := range []string{"jail list", "jail console-log", "jail clone", "jail snapshot"} {
		if !strings.Contains(usage, cmd) {
			t.Errorf("the usage lacks %q", cmd)
		}
	}
}
