package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/store"
	"github.com/greenbeanorg/skep/internal/dbbackup/backupdir"
	"github.com/greenbeanorg/skep/pkg/models"
)

// upToDate is the status answer of a node with a leader that has applied
// everything.
const upToDate = `{"raft":{"leader_id":"x"},"state_machine":{"up_to_date":true}}`

// backupService answers "backup" with a status and a body, health, and
// status as an up-to-date node.
func backupService(t *testing.T, status int, body string) string {
	t.Helper()
	return backupServiceStatus(t, status, body, http.StatusOK, upToDate)
}

// backupServiceStatus is backupService with the answer to "status".
func backupServiceStatus(t *testing.T, status int, body string, nodeCode int, nodeStatus string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "c.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == localapi.PathHealth {
			json.NewEncoder(w).Encode(models.Health{Status: models.HealthOK})
			return
		}
		if r.URL.Path == localapi.PathStatus {
			w.WriteHeader(nodeCode)
			w.Write([]byte(nodeStatus))
			return
		}
		if status == 0 { // the answer breaks off
			w.Header().Set("Content-Length", "1000")
			w.Write([]byte("{"))
			return
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return path
}

func opError(code, msg string) string {
	b, _ := json.Marshal(models.ErrorResponse{Error: models.ErrorBody{Code: code, Message: msg}})
	return string(b)
}

func goodDocument(t *testing.T) (clusterbackup.Document, string) {
	t.Helper()
	m := clusterstate.New()
	e, err := clusterstate.NewEntry(clusterstate.TypeClusterInit, "init-1", clusterstate.ActorSystem, agentNode,
		clusterstate.ClusterInit{ClusterID: "1b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11", Member: clusterstate.Member{ID: agentNode, Name: "smith",
			Pin: "sha256:" + strings.Repeat("a", 64), State: clusterstate.StateMember}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(e)
	if r := m.Apply(3, raw); r.Err != nil {
		t.Fatal(r.Err)
	}
	d, err := clusterbackup.New(m, agentNode, "smith", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(d)
	return d, string(b)
}

func (w *world) backup(euid int, socket string, extra ...string) error {
	w.out.Reset()
	args := append([]string{"db", "backup", "-config", w.config, "-data-dir", w.dataDir, "-socket", socket}, extra...)
	return run(context.Background(), args, w.env(euid))
}

func (w *world) parent() string { return filepath.Join(w.dir, "db", "backup") }

// backups are the backup files under the parent.
func (w *world) backups() []string {
	var out []string
	filepath.WalkDir(w.parent(), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func exitCode(err error) int {
	var e *exitCodeError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &e):
		return e.code
	}
	return 1
}

// D12: exit 0, the files and their modes.
func TestBackupCommand(t *testing.T) {
	w := newWorld(t)
	want, body := goodDocument(t)
	if err := w.backup(0, backupService(t, 200, body)); err != nil {
		t.Fatal(err)
	}
	files := w.backups()
	if len(files) != 3 || filepath.Base(files[1]) != "cluster-store.json" || filepath.Base(files[2]) != "cluster-store.json.sha256" {
		t.Fatalf("%v", files)
	}
	b, _ := os.ReadFile(files[1])
	got, _, err := clusterbackup.Parse(b)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", err)
	}
	if st, _ := os.Stat(files[1]); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	sum, _ := os.ReadFile(files[2])
	if line := "skep-cluster db backup: " + files[1] + " sha256 " + strings.Fields(string(sum))[0] + " (applied index 3)\n"; w.out.String() != line {
		t.Fatalf("printed %q, want %q", w.out.String(), line)
	}
	// Into a given directory; a second time there it is refused, and the
	// file is as it was.
	dir := filepath.Join(w.parent(), "0.1.0+x-20261201T120000Z")
	if err := w.backup(0, backupService(t, 200, body), "-dir", dir); err != nil {
		t.Fatal(err)
	}
	if err := w.backup(0, backupService(t, 200, body), "-dir", dir); exitCode(err) != 1 || !strings.Contains(err.Error(), "never overwritten") {
		t.Fatalf("%v", err)
	}
	// Pruning prints each directory.
	if err := w.backup(0, backupService(t, 200, body), "-dir", filepath.Join(w.parent(), "0.1.0+x-20991201T120000Z"), "-keep", "1"); err != nil ||
		strings.Count(w.out.String(), "removed the old backup") != 2 || len(w.backups()) != 3 {
		t.Fatalf("%v\n%s", err, w.out.String())
	}
}

// F5 of the 8g-2 review fixes (decision A2 of 2026-12-04): without -keep
// nothing is deleted, also not skep-setup upgrade's backups, which share
// the directory; -keep 0 is still refused (TestBackupCommandRefusals).
func TestBackupWithoutKeepDeletesNothing(t *testing.T) {
	w := newWorld(t)
	_, body := goodDocument(t)
	earlier := []string{"0.1.0+2088e85-20261101T000000Z", "0.1.0+2088e85-20261102T000000Z", "0.1.0+a5bef51-20261103T000000Z"}
	for _, d := range earlier {
		p := filepath.Join(w.parent(), d)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(p, backupdir.Marker), nil, 0o600)
	}
	// One like skep-setup upgrade's: the agent's and API's databases.
	os.WriteFile(filepath.Join(w.parent(), earlier[2], "agent.db"), []byte("x"), 0o600)
	for i := 0; i < 2; i++ {
		if err := w.backup(0, backupService(t, 200, body), "-dir", filepath.Join(w.parent(), fmt.Sprintf("0.1.0+x-2099120%dT120000Z", i+1))); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(w.out.String(), "removed") {
			t.Fatalf("printed %q", w.out.String())
		}
	}
	for _, d := range earlier {
		if _, err := os.Stat(filepath.Join(w.parent(), d, backupdir.Marker)); err != nil {
			t.Fatalf("%s: %v", d, err)
		}
	}
	if _, err := os.Stat(filepath.Join(w.parent(), earlier[2], "agent.db")); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(w.parent())
	if len(entries) != 5 {
		t.Fatalf("%d backup directories", len(entries))
	}
}

// F1 of step 8f-1's fix run: a copy from a node that may be behind its
// cluster is written with a warning on standard output, and exit 0.
func TestBackupWarnsWhenTheNodeMayBeBehind(t *testing.T) {
	_, body := goodDocument(t)
	const tail = " (applied index 3); the cluster may be ahead of this copy: compare its index with another member's\n"
	const behind = "skep-cluster db backup: warning: this node has no leader or its state machine is not up to date" + tail
	const unread = "skep-cluster db backup: warning: the node's status could not be read" + tail
	for _, c := range []struct {
		name   string
		code   int
		status string
		want   string
	}{
		{"up to date", 200, upToDate, ""},
		{"no leader", 200, `{"raft":{"leader_id":""},"state_machine":{"up_to_date":true,"applied_index":99}}`, behind},
		{"not up to date", 200, `{"raft":{"leader_id":"x"},"state_machine":{"up_to_date":false}}`, behind},
		{"status refused", 503, opError("unavailable", "secret text"), unread},
		{"status not JSON", 200, "x", unread},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			if err := w.backup(0, backupServiceStatus(t, 200, body, c.code, c.status)); exitCode(err) != 0 {
				t.Fatal(err)
			}
			first, rest, _ := strings.Cut(w.out.String(), "\n")
			if !strings.HasSuffix(first, "(applied index 3)") || rest != c.want || len(w.backups()) != 3 {
				t.Fatalf("printed %q, want %q after the first line", w.out.String(), c.want)
			}
		})
	}
}

// D12: the refusals and their exit codes; nothing is written.
func TestBackupCommandRefusals(t *testing.T) {
	good, body := goodDocument(t)
	bad := good
	bad.StateSHA256 = strings.Repeat("0", 64)
	badBody, _ := json.Marshal(bad)
	for _, c := range []struct {
		name   string
		euid   int
		status int
		body   string
		args   []string
		code   int
		text   string
	}{
		{"not root", 1000, 200, body, nil, 1, "must be run as root"},
		{"older build", 0, 404, opError("not_found", "no such endpoint"), nil, 3, "skep_cluster is an older build without the backup operation"},
		{"stalled", 0, 409, opError("stalled", "its state machine is stopped at index 9"), nil, 3, "its state machine is stopped at index 9"},
		{"removed", 0, 409, opError("removed", "this node was removed"), nil, 1, "removed"},
		{"joining", 0, 409, opError("joining", "this node is joining"), nil, 1, "joining"},
		{"too large", 0, 500, opError("too_large", "the cluster state is"), nil, 1, "too_large"},
		{"forbidden", 0, 403, opError("forbidden", "no"), nil, 1, "forbidden"},
		{"wrong sha256", 0, 200, string(badBody), nil, 1, "does not match its state_sha256; nothing was written"},
		{"not a document", 0, 200, "{}", nil, 1, "nothing was written"},
		{"broken off", 0, 0, "", nil, 1, "did not answer the backup completely"},
		{"dir elsewhere", 0, 200, body, []string{"-dir", "/tmp/0.1.0-20261201T120000Z"}, 1, "must be"},
		{"dir name", 0, 200, body, []string{"-dir", "PARENT/x"}, 1, "must be"},
		{"keep 0", 0, 200, body, []string{"-keep", "0"}, 1, "keep must be at least 1"},
		{"argument", 0, 200, body, []string{"x"}, 1, "unexpected argument"},
		{"offline while it runs", 0, 200, body, []string{"-offline"}, 1, "refused: skep_cluster is running"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			for i, a := range c.args {
				c.args[i] = strings.Replace(a, "PARENT", w.parent(), 1)
			}
			err := w.backup(c.euid, backupService(t, c.status, c.body), c.args...)
			if exitCode(err) != c.code || err == nil || !strings.Contains(err.Error(), c.text) {
				t.Fatalf("exit %d, %v", exitCode(err), err)
			}
			if _, serr := os.Stat(w.parent()); serr == nil {
				t.Fatalf("written: %v", w.backups())
			}
			if len(w.stages) != 0 {
				t.Fatal("a stage ran")
			}
		})
	}
	w := newWorld(t)
	err := w.backup(0, filepath.Join(t.TempDir(), "none.sock"))
	if exitCode(err) != 4 || !strings.Contains(err.Error(), "skep_cluster is not running; with the service stopped use -offline, which works only on a node alone in its cluster") {
		t.Fatalf("%d %v", exitCode(err), err)
	}
	if err := run(context.Background(), []string{"db"}, w.env(0)); exitCode(err) != 2 {
		t.Fatalf("%v", err)
	}
	// The root-owned-file check ends the command with 1, whatever the
	// backup's own code was.
	w = newWorld(t)
	os.MkdirAll(w.dataDir, 0o700)
	e := w.env(0)
	e.owner = func(fs.FileInfo) (uint32, bool) { return 0, true }
	err = run(context.Background(), []string{"db", "backup", "-data-dir", w.dataDir, "-socket", filepath.Join(w.dir, "none")}, e)
	if exitCode(err) != 1 || !strings.Contains(err.Error(), "root-owned") || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("%v", err)
	}
}

func stateTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// D13: -offline on a node alone; state/ is unchanged; the event is in the
// cluster audit; the stage ran as the service account, and root wrote only
// under the parent.
func TestBackupOffline(t *testing.T) {
	w := newWorld(t)
	none := filepath.Join(w.dir, "none.sock")
	if err := w.init(0); err != nil {
		t.Fatal(err)
	}
	before := stateTree(t, layout.State(w.dataDir))
	w.stages = nil
	if err := w.backup(0, none, "-offline"); err != nil {
		t.Fatal(err)
	}
	if len(w.stages) != 1 || w.stages[0][0] != stageCommand || w.stages[0][1] != "backup-read" {
		t.Fatalf("stages %v", w.stages)
	}
	if strings.Contains(w.out.String(), "warning") {
		t.Fatalf("-offline warned: %s", w.out.String())
	}
	if after := stateTree(t, layout.State(w.dataDir)); !reflect.DeepEqual(before, after) {
		t.Fatal("state/ changed")
	}
	files := w.backups()
	if len(files) != 3 {
		t.Fatalf("%v", files)
	}
	b, _ := os.ReadFile(files[1])
	d, m, err := clusterbackup.Parse(b)
	if err != nil || d.NodeID != agentNode || len(m.View().Members) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	recs, err := audit.ReadAll(audit.Dir(w.dataDir))
	if err != nil || recs[len(recs)-1].Kind != clusterbackup.EventTaken || recs[len(recs)-1].Details["state_sha256"] != d.StateSHA256 {
		t.Fatalf("%+v %v", recs, err)
	}

	refused := func(text string) {
		t.Helper()
		n := len(w.backups())
		tree := stateTree(t, w.dataDir)
		err := w.backup(0, none, "-offline")
		if exitCode(err) != 1 || !strings.Contains(err.Error(), text) || !strings.Contains(err.Error(), "nothing was written") || len(w.backups()) != n {
			t.Fatalf("%v", err)
		}
		if !reflect.DeepEqual(tree, stateTree(t, w.dataDir)) {
			t.Fatal("a refusal changed the data directory")
		}
	}
	for f, text := range map[string]string{"wipe.json": "a wipe", "join.json": "joining", "rotate.json": "rotating its key", "state/removed.json": "removed"} {
		p := filepath.Join(w.dataDir, f)
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		refused(text)
		os.Remove(p)
	}
	// The stage refuses to run as root.
	if err := run(context.Background(), []string{stageCommand, "backup-read"}, w.env(0)); err == nil {
		t.Fatal("the stage ran as root")
	}
	// A node in a cluster.
	n, err := store.Open(store.Options{Dir: layout.State(w.dataDir), NodeID: agentNode, Quiet: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := n.WaitLeader(ctx); err != nil {
		t.Fatal(err)
	}
	if err := n.AddNonvoter("1b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11", "127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	n.Close()
	refused("this node is in a cluster of 2 servers; with the service stopped its last log entries may be uncommitted: start skep_cluster, or take the backup on another member")
	// No store.
	w2 := newWorld(t)
	if err := clusterconf.Write(w2.config, clusterconf.Config{NodeID: agentNode, NodeName: "smith"}, -1, -1); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(w2.dataDir, 0o700)
	if err := w2.backup(0, none, "-offline"); exitCode(err) != 1 || !strings.Contains(err.Error(), "no cluster store") {
		t.Fatalf("%v", err)
	}
}

// D1: the join's clear names its reason on the agent's socket.
func TestJoinDrainClearNamesItsReason(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.RequestURI())
		w.Write([]byte(`{"unfinished_tasks":0}`))
	})}
	go srv.Serve(ln)
	defer srv.Close()
	for _, m := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		if _, err := agentDrain(context.Background(), path, m); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"POST /internal/v1/drain", "GET /internal/v1/drain", "DELETE /internal/v1/drain?reason=join"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
}
