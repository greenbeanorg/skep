package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/pkg/client"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Step 8e-2a, D15 and D24: --node on every command that takes it, against
// a server that answers for star as skep-api does: node routes with
// ?node=star, guest routes by the guest's ID. A VM on star is found by its
// name with --node and not without; no guest route gets a node parameter.
func TestNodeFlag(t *testing.T) {
	s := newStack(t)
	const farVM, starID = "0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22", "b2b2b2b2-0000-4000-8000-00000000000b"
	far := models.VM{ID: farVM, Name: "far1", DesiredState: "stopped\x1b[31m", Observed: models.VMObserved{State: "stopped"}}
	task := models.Task{ID: "task-far", NodeID: starID, Type: "vm.x\x1b[2J", Status: models.TaskSucceeded}
	snap := models.Snapshot{ID: fakeSnapID, Name: "s1"}
	var mu sync.Mutex
	var seen []string
	s.other = func(w http.ResponseWriter, r *http.Request) bool {
		path := strings.TrimPrefix(r.URL.Path, client.Prefix)
		node, named := r.URL.Query()["node"]
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		guest := strings.HasPrefix(path, "/vms/")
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
		case path == "/cluster":
			return answer(200, models.Cluster{Members: []models.ClusterMember{{ID: starID, Name: "star"}}})
		case path == "/nodes/"+starID+"/hardware":
			return answer(200, models.Hardware{NodeID: starID})
		case guest && strings.HasPrefix(path, "/vms/"+farVM):
			switch {
			case strings.HasSuffix(path, "/snapshots") && r.Method == http.MethodGet:
				return answer(200, models.SnapshotList{Items: []models.Snapshot{snap}})
			case strings.HasSuffix(path, "/snapshots"):
				return answer(202, models.SnapshotCreated{Snapshot: snap, Task: task})
			case strings.HasSuffix(path, "/clone"):
				return answer(202, models.VMCreated{VM: models.VM{ID: fakeCloneID, Name: "far2"}, Task: task})
			case r.Method == http.MethodGet:
				return answer(200, far)
			}
			return answer(202, task)
		case !named || (node[0] != "star" && node[0] != starID):
			return false
		case path == "/system":
			return answer(200, models.System{NodeID: starID, Hostname: "star\x1b[31m"})
		case path == "/tasks":
			return answer(200, models.TaskList{Items: []models.Task{task}, NextCursor: "cur-9"})
		case path == "/tasks/task-far":
			return answer(200, models.TaskDetail{Task: task})
		case path == "/vms" && r.Method == http.MethodGet:
			return answer(200, models.VMList{Items: []models.VM{far}})
		case path == "/vms":
			return answer(202, models.VMCreated{VM: far, Task: task})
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
	def := `{"name":"far1","cpu_count":1,"memory":"1G","disks":[]}`
	const list, vmPath = "GET /api/v1/vms?limit=200&node=star", "/api/v1/vms/" + farVM
	for _, c := range []struct {
		args []string
		in   string
		out  string
		reqs []string
	}{
		{[]string{"system"}, "", starID, []string{"GET /api/v1/system?node=star"}},
		{[]string{"tasks", "list"}, "", "task-far", []string{"GET /api/v1/tasks?node=star"}},
		{[]string{"tasks", "list", "--cursor", "c", "--limit", "1"}, "", "task-far", []string{"GET /api/v1/tasks?cursor=c&limit=1&node=star"}},
		{[]string{"tasks", "show", "task-far"}, "", "task-far", []string{"GET /api/v1/tasks/task-far?node=star"}},
		{[]string{"hardware"}, "", starID, []string{"GET /api/v1/cluster", "GET /api/v1/nodes/" + starID + "/hardware"}},
		{[]string{"vm", "list"}, "", "far1", []string{list}},
		{[]string{"vm", "create", "-f", "-", "--wait"}, def, "VM far1", []string{"POST /api/v1/vms?node=star", "GET /api/v1/tasks/task-far?node=" + starID}},
		{[]string{"vm", "show", "far1"}, "", farVM, []string{list}},
		{[]string{"vm", "start", "far1", "--wait"}, "", "far1", []string{list, "POST " + vmPath + "/actions", "GET /api/v1/tasks/task-far?node=" + starID}},
		{[]string{"vm", "stop", "far1"}, "", "far1", []string{list, "POST " + vmPath + "/actions"}},
		{[]string{"vm", "force-stop", "far1"}, "", "far1", []string{list, "POST " + vmPath + "/actions"}},
		{[]string{"vm", "restart", "far1"}, "", "far1", []string{list, "POST " + vmPath + "/actions"}},
		{[]string{"vm", "delete", "far1"}, "", "far1", []string{list, "DELETE " + vmPath}},
		{[]string{"vm", "clone", "far1", "far2", "--snapshot", "s1"}, "", "far2", []string{list, "GET " + vmPath + "/snapshots", "POST " + vmPath + "/clone"}},
		{[]string{"vm", "snapshot", "list", "far1"}, "", "s1", []string{list, "GET " + vmPath + "/snapshots"}},
		{[]string{"vm", "snapshot", "create", "far1", "s1"}, "", "s1", []string{list, "POST " + vmPath + "/snapshots"}},
		{[]string{"vm", "snapshot", "rollback", "far1", "s1"}, "", "s1", []string{list, "GET " + vmPath + "/snapshots", "POST " + vmPath + "/snapshots/" + fakeSnapID + "/rollback"}},
		{[]string{"vm", "snapshot", "delete", "far1", "s1"}, "", "s1", []string{list, "GET " + vmPath + "/snapshots", "DELETE " + vmPath + "/snapshots/" + fakeSnapID}},
	} {
		out, errOut, reqs, err := run(c.in, append(append([]string{}, c.args...), "--node", "star")...)
		if err != nil || !strings.Contains(out, c.out) || strings.Join(reqs, "\n") != strings.Join(c.reqs, "\n") {
			t.Errorf("%v: %v\n%s%s\nsent:\n%s\nwant:\n%s", c.args, err, out, errOut, strings.Join(reqs, "\n"), strings.Join(c.reqs, "\n"))
		}
		// A VM by its name without --node is looked up here, and not found.
		if c.args[0] == "vm" && c.args[1] != "list" && c.args[1] != "create" {
			if _, _, reqs, err := run("", c.args...); err == nil || !strings.Contains(err.Error(), `no VM is named "far1"`) ||
				strings.Join(reqs, "\n") != "GET /api/v1/vms?limit=200" {
				t.Errorf("%v without --node: %v, sent %v", c.args, err, reqs)
			}
		}
	}
	// The hint for the next page keeps the node.
	if _, errOut, _, _ := run("", "tasks", "list", "--node", "star"); !strings.Contains(errOut, "tasks list --node star --cursor cur-9") {
		t.Errorf("next page: %s", errOut)
	}
	// By the node's ID: hardware does not ask for the cluster.
	if _, _, reqs, err := run("", "hardware", "--node", starID); err != nil || len(reqs) != 1 {
		t.Errorf("hardware by ID: %v %v", err, reqs)
	}
	if _, _, reqs, err := run("", "hardware", "--node", "nobody"); err == nil || !strings.Contains(err.Error(), `no node is named "nobody"`) || len(reqs) != 1 {
		t.Errorf("hardware of an unknown name: %v %v", err, reqs)
	}
	// By the VM's ID --node is not needed and not sent.
	if _, _, reqs, err := run("", "vm", "stop", farVM, "--node", "star"); err != nil || strings.Join(reqs, "\n") != "GET "+vmPath+"\nPOST "+vmPath+"/actions" {
		t.Errorf("by ID: %v %v", err, reqs)
	}
	// Without --node nothing carries the parameter.
	for _, args := range [][]string{{"system"}, {"tasks", "list"}, {"tasks", "show", "task-1"}, {"vm", "list"}} {
		if _, _, reqs, err := run("", args...); err != nil || len(reqs) != 1 || strings.Contains(reqs[0], "node=") {
			t.Errorf("%v: %v %v", args, err, reqs)
		}
	}
	// The usage texts name the flag.
	for _, u := range []string{usage, tasksUsage, vmUsage, snapshotUsage} {
		if !strings.Contains(u, "--node NODE") {
			t.Errorf("a usage text lacks --node:\n%s", u)
		}
	}
}
