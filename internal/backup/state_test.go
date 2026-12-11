package backup

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/migrations"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeStateDB writes what each program's db backup writes, into the test's
// parent, and refuses as the real one does: a name not of the one form.
type fakeStateDB struct {
	parent string
	mu     sync.Mutex
	fail   map[string]error
	// seq answers a part's calls in turn before fail does.
	seq    map[string][]error
	noInit bool
	calls  []string
	// after, when set, runs on the directory once a part has written.
	after func(dir string)
}

func (f *fakeStateDB) ClusterInitialised(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "init -check")
	return !f.noInit, f.fail["init"]
}

func (f *fakeStateDB) DBBackup(_ context.Context, part, name string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, part)
	err := f.fail[part]
	if q := f.seq[part]; len(q) > 0 {
		err, f.seq[part] = q[0], q[1:]
	}
	f.mu.Unlock()
	if _, perr := hostops.StateDir(name); perr != nil {
		return nil, perr
	}
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(f.parent, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	os.WriteFile(filepath.Join(dir, ".skep-backup"), nil, 0o600)
	files := map[string][]string{hostops.StatePartAgent: {"agent.db", "agent.db.sha256", "agent-audit-archive.txt"},
		hostops.StatePartAPI:     {"api.db", "api.db.sha256", "api-audit-archive.txt"},
		hostops.StatePartCluster: {"cluster-store.json", "cluster-store.json.sha256"}}[part]
	for _, n := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(strings.Repeat(n, 1000)), 0o600); err != nil {
			return nil, err
		}
	}
	if f.after != nil {
		f.after(dir)
	}
	return []byte("ok\n"), nil
}

type stateRig struct {
	t      *testing.T
	engine *tasks.Engine
	c      *StateCopier
	db     *fakeStateDB
	dir    string // the backup directory
	src    string // the programs' parent
	now    time.Time
	mu     sync.Mutex
	store  *database.TaskStore
	// slept is what the copier's waits added to the clock.
	slept time.Duration
}

func (r *stateRig) clock() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now
}

func (r *stateRig) set(t time.Time) {
	r.mu.Lock()
	r.now = t
	r.mu.Unlock()
}

// sleep is the copier's wait on the test's clock: it moves the clock.
func (r *stateRig) sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	r.now = r.now.Add(d)
	r.slept += d
	r.mu.Unlock()
	return nil
}

func newStateRig(t *testing.T) *stateRig {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := database.Migrate(ctx, db, migrations.Agent()); err != nil {
		t.Fatal(err)
	}
	nodeID, err := database.EnsureLocalNode(ctx, db, "smith")
	if err != nil {
		t.Fatal(err)
	}
	c, top := testChecker(t, 0)
	r := &stateRig{t: t, dir: filepath.Join(top, "bk"), src: filepath.Join(top, "db", "backup"),
		now: time.Date(2026, 12, 11, 2, 0, 0, 0, time.UTC), store: database.NewTaskStore(db)}
	// The engine runs on the test's clock too: the tasks' times decide
	// what is due, whatever day the test runs on.
	engine, err := tasks.New(tasks.Options{Store: r.store, Audit: database.NewAuditLog(db), NodeID: nodeID, Now: r.clock,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MaintenanceStore: database.NewMaintenanceStore(db)})
	if err != nil {
		t.Fatal(err)
	}
	r.engine = engine
	mkdirs(t, r.dir, 0o700)
	mkdirs(t, r.src, 0o700)
	r.db = &fakeStateDB{parent: r.src, fail: map[string]error{}, seq: map[string][]error{}}
	r.c = NewStateCopier(StateOptions{Engine: engine, History: r.store, DB: r.db, Directory: r.dir, Checker: c, Source: c,
		SourceParent: r.src, NodeID: nodeID, DailyHour: 2, Now: r.clock, Sleep: r.sleep,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := engine.Register(r.c.Definition()); err != nil {
		t.Fatal(err)
	}
	if err := engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = engine.Shutdown(sctx)
	})
	return r
}

// pass runs one look and waits for the copy it started, if any.
func (r *stateRig) pass() (tasks.Task, bool) {
	r.t.Helper()
	before := r.list()
	r.c.Pass(context.Background())
	after := r.list()
	if len(after) == len(before) {
		return tasks.Task{}, false
	}
	id := after[0].ID
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		task, err := r.engine.Get(context.Background(), id)
		if err != nil {
			r.t.Fatal(err)
		}
		if task.Status.Terminal() {
			return task, true
		}
	}
	r.t.Fatalf("copy %s did not finish", id)
	return tasks.Task{}, false
}

func (r *stateRig) list() []tasks.Task {
	r.t.Helper()
	l, err := r.store.ResourceTasks(context.Background(), ResourceState, r.c.o.NodeID, models.TaskNodeStateBackup, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	return l
}

func sum(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// V5 (step 9a-3c, D11, D12): at the hour, one copy by skep:backup: the
// three programs into daily-<UTC>, every regular file copied with the same
// bytes into skep-state/<UTC>/ (0700, files 0600, marked); no second copy
// that day, after a restart either.
func TestStateCopy(t *testing.T) {
	r := newStateRig(t)
	r.set(time.Date(2026, 12, 11, 1, 59, 0, 0, time.UTC))
	if _, ran := r.pass(); ran {
		t.Fatal("a copy before the hour")
	}
	r.set(time.Date(2026, 12, 11, 2, 0, 30, 0, time.UTC))
	task, ran := r.pass()
	if !ran || task.Status != models.TaskSucceeded || task.Actor.ID != audit.ActorBackup {
		t.Fatalf("%v %s %s %s", ran, task.Status, task.ErrorMessage, task.Actor.ID)
	}
	var res models.StateBackupResult
	json.Unmarshal(task.Result, &res)
	copyDir := filepath.Join(r.dir, StateDirName, "20261211T020030Z")
	src := filepath.Join(r.src, "daily-20261211T020030Z")
	if res.Copy != copyDir || res.Source != src || len(res.Files) != 9 || len(res.Missing) != 0 || res.NoCluster {
		t.Fatalf("result %+v", res)
	}
	for _, f := range res.Files {
		if sum(t, filepath.Join(copyDir, f.Name)) != sum(t, filepath.Join(src, f.Name)) {
			t.Errorf("%s differs", f.Name)
		}
		if st, _ := os.Stat(filepath.Join(copyDir, f.Name)); st.Mode().Perm() != 0o600 || st.Size() != f.Bytes {
			t.Errorf("%s: %v", f.Name, st.Mode())
		}
	}
	if st, err := os.Stat(filepath.Join(copyDir, stateMarker)); err != nil || !st.Mode().IsRegular() {
		t.Errorf("marker: %v", err)
	}
	for _, d := range []string{copyDir, filepath.Join(r.dir, StateDirName)} {
		if st, _ := os.Stat(d); st.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v", d, st.Mode())
		}
	}
	// The cluster store first (the review's F2).
	if !slices.Equal(r.db.calls, []string{"init -check", hostops.StatePartCluster, hostops.StatePartAgent, hostops.StatePartAPI}) {
		t.Errorf("calls %v", r.db.calls)
	}
	r.set(time.Date(2026, 12, 11, 23, 59, 0, 0, time.UTC))
	if _, ran := r.pass(); ran {
		t.Fatal("a second copy the same day")
	}
	// A restart is a new copier over the same tasks.
	r.c = NewStateCopier(r.c.o)
	if _, ran := r.pass(); ran {
		t.Fatal("a second copy after a restart")
	}
	r.set(time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC))
	if task, ran := r.pass(); !ran || task.Status != models.TaskSucceeded {
		t.Fatal("no copy the next day")
	}
}

// V5 (D12): a host without a cluster is not a failure, and the result
// says so.
func TestStateCopyNoCluster(t *testing.T) {
	r := newStateRig(t)
	r.db.noInit = true
	task, _ := r.pass()
	var res models.StateBackupResult
	json.Unmarshal(task.Result, &res)
	if task.Status != models.TaskSucceeded || !res.NoCluster || len(res.Files) != 7 || slices.Contains(r.db.calls, hostops.StatePartCluster) {
		t.Fatalf("%s %+v %v", task.Status, res, r.db.calls)
	}
}

// V5 (D12, D13; the review's F2, F3): skep-cluster's exit 3 is waited for
// 5 minutes, then the task fails naming the part; what was written is
// copied as <UTC>.incomplete, without the marker; the backup check says
// so, from memory and after a restart from the tasks; the next try is an
// hour after the failure ended; a copy that succeeds clears the check.
func TestStateCopyFailedPart(t *testing.T) {
	r := newStateRig(t)
	r.db.fail[hostops.StatePartCluster] = &hostops.CommandError{Name: "skep-cluster", ExitCode: 3, Stderr: "not now"}
	task, _ := r.pass()
	if task.Status != models.TaskFailed || !strings.Contains(task.ErrorMessage, "skep-cluster (skep-cluster exited 3: not now)") {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	if r.slept < 5*time.Minute || r.slept > 5*time.Minute+15*time.Second {
		t.Fatalf("waited %v for skep_cluster", r.slept)
	}
	ents, _ := os.ReadDir(filepath.Join(r.dir, StateDirName, "20261211T020000Z.incomplete"))
	if len(ents) != 7 { // the agent's and the API's files and their marker; no copy marker
		t.Fatalf("incomplete copy holds %d entries", len(ents))
	}
	if task.ErrorDetails["copy"] != filepath.Join(r.dir, StateDirName, "20261211T020000Z.incomplete") {
		t.Fatalf("details %v", task.ErrorDetails)
	}
	want := "the last copy of Skep's own state failed: skep-cluster (skep-cluster exited 3: not now)"
	if p := r.c.Problem(); p != want {
		t.Fatalf("problem %q", p)
	}
	svc := New(Options{Directory: r.dir, StateProblem: r.c.Problem})
	if p := svc.Probe(context.Background()); p != want {
		t.Fatalf("probe %q", p)
	}
	fresh := NewStateCopier(r.c.o)
	if err := fresh.Rebuild(context.Background()); err != nil || fresh.Problem() != want {
		t.Fatalf("rebuilt %q %v", fresh.Problem(), err)
	}
	delete(r.db.fail, hostops.StatePartCluster)
	fin := *task.FinishedAt
	r.set(fin.Add(59 * time.Minute))
	if _, ran := r.pass(); ran {
		t.Fatal("tried again before the hour was up")
	}
	r.set(fin.Add(time.Hour + time.Second))
	if task, ran := r.pass(); !ran || task.Status != models.TaskSucceeded || r.c.Problem() != "" {
		t.Fatalf("retry: %v %s %q", ran, task.Status, r.c.Problem())
	}
}

// V5 (D12): an unsafe backup directory is refused before any program runs.
func TestStateCopyUnsafeDirectory(t *testing.T) {
	r := newStateRig(t)
	os.Chmod(r.dir, 0o770)
	task, _ := r.pass()
	if task.Status != models.TaskFailed || task.ErrorCode != models.CodeBackupRefused || task.ErrorDetails["reason"] != models.ReasonDirectoryUnsafe ||
		len(r.db.calls) != 0 || !strings.Contains(r.c.Problem(), "not safe") {
		t.Fatalf("%s %s %v %v %q", task.Status, task.ErrorCode, task.ErrorDetails, r.db.calls, r.c.Problem())
	}
}

// V5 (D12): files larger than the free space are refused no_space before
// the first byte.
func TestStateCopyNoSpace(t *testing.T) {
	r := newStateRig(t)
	r.set(time.Date(2026, 12, 11, 2, 0, 0, 0, time.UTC))
	big := filepath.Join(r.src, "daily-20261211T020000Z")
	mkdirs(t, big, 0o700)
	f, err := os.Create(filepath.Join(big, "huge.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(15 << 40); err != nil {
		f.Close()
		t.Skipf("this file system cannot hold a 15 TiB sparse file: %v", err)
	}
	f.Close()
	task, _ := r.pass()
	if task.Status != models.TaskFailed || task.ErrorDetails["reason"] != models.ReasonNoSpace {
		t.Fatalf("%s %s %v", task.Status, task.ErrorMessage, task.ErrorDetails)
	}
	if ents, _ := os.ReadDir(filepath.Join(r.dir, StateDirName)); len(ents) != 0 {
		t.Fatalf("skep-state holds %d entries", len(ents))
	}
}

// V5 (D12): keep 14 by name of the marked copies; a leftover .partial is
// removed; an unmarked directory, one holding a subdirectory, a link, a
// file and a directory of another name are left.
func TestStateCopyKeep(t *testing.T) {
	r := newStateRig(t)
	top := filepath.Join(r.dir, StateDirName)
	mkdirs(t, top, 0o700)
	mk := func(name string, marked bool, extra ...string) {
		d := filepath.Join(top, name)
		mkdirs(t, d, 0o700)
		os.WriteFile(filepath.Join(d, "agent.db"), []byte("x"), 0o600)
		if marked {
			os.WriteFile(filepath.Join(d, stateMarker), nil, 0o600)
		}
		for _, e := range extra {
			mkdirs(t, filepath.Join(d, e), 0o700)
		}
	}
	for i := 1; i <= 15; i++ {
		mk(fmt.Sprintf("202611%02dT020000Z", i), true)
	}
	mk("20261101T030000Z", true, "sub") // old, but holds a directory
	mk("20261020T020000Z", false)       // unmarked: not counted, not removed
	mk("20261210T020000Z.partial", false)
	mk("mine", true)
	os.WriteFile(filepath.Join(top, "20261001T020000Z"), nil, 0o600)
	os.Symlink(filepath.Join(top, "20261101T020000Z"), filepath.Join(top, "20260901T020000Z"))
	task, _ := r.pass()
	var res models.StateBackupResult
	json.Unmarshal(task.Result, &res)
	if task.Status != models.TaskSucceeded {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	// Seventeen marked copies with today's: the three oldest by name are
	// beyond 14; two go, and 20261101T030000Z, which holds a directory, is
	// left. The leftover .partial goes too.
	got, _ := os.ReadDir(top)
	var names []string
	for _, e := range got {
		names = append(names, e.Name())
	}
	for _, gone := range []string{"20261101T020000Z", "20261102T020000Z", "20261210T020000Z.partial"} {
		if slices.Contains(names, gone) {
			t.Errorf("%s left: %v", gone, names)
		}
	}
	for _, kept := range []string{"20261101T030000Z", "20261020T020000Z", "mine", "20261001T020000Z", "20260901T020000Z", "20261103T020000Z", "20261211T020000Z"} {
		if !slices.Contains(names, kept) {
			t.Errorf("%s removed: %v", kept, names)
		}
	}
	if len(res.Removed) != 3 {
		t.Errorf("removed %v", res.Removed)
	}
	if _, err := os.Stat(filepath.Join(top, "20261101T030000Z", "agent.db")); err != nil {
		t.Errorf("a file of the copy left in place was removed: %v", err)
	}
}

// V5 (D11): no copy while draining or in maintenance, and none without a
// directory.
func TestStateCopyNotWhileDrainingOrInMaintenance(t *testing.T) {
	r := newStateRig(t)
	by := tasks.DrainActor{Actor: models.TaskActor{ID: "u-1", Name: "admin"}, PeerUID: 0, RequestID: "r"}
	if _, err := r.engine.SetMaintenance(context.Background(), true, by); err != nil {
		t.Fatal(err)
	}
	if _, ran := r.pass(); ran {
		t.Fatal("a copy in maintenance")
	}
	r.engine.SetMaintenance(context.Background(), false, by)
	r.c.o.Directory = ""
	if _, ran := r.pass(); ran {
		t.Fatal("a copy without a directory")
	}
	r.c.o.Directory = r.dir
	r.db.fail["init"] = errors.New("cannot run")
	if task, ran := r.pass(); !ran || task.Status != models.TaskFailed || !strings.Contains(task.ErrorMessage, "skep-cluster (skep-cluster init -check: cannot run)") {
		t.Fatalf("%v %s", ran, task.ErrorMessage)
	}
}

// V5 (D12): a link and a subdirectory in the programs' directory are
// neither copied nor followed (the link's target is not read into the
// copy); a program's exit 1 fails the task naming the part, as exit 3
// does; no copy while the node drains.
func TestStateCopyLinksExitOneAndDrain(t *testing.T) {
	r := newStateRig(t)
	outside := filepath.Join(t.TempDir(), "secret.db")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.db.after = func(dir string) {
		os.Symlink(outside, filepath.Join(dir, "linked.db"))
		os.Mkdir(filepath.Join(dir, "sub"), 0o700)
		os.WriteFile(filepath.Join(dir, "sub", "inner.db"), []byte("inner"), 0o600)
	}
	task, ran := r.pass()
	if !ran || task.Status != models.TaskSucceeded {
		t.Fatalf("%v %s %s", ran, task.Status, task.ErrorMessage)
	}
	var res models.StateBackupResult
	json.Unmarshal(task.Result, &res)
	for _, f := range res.Files {
		if f.Name == "linked.db" || f.Name == "sub" || strings.Contains(f.Name, "inner") {
			t.Errorf("copied %s", f.Name)
		}
	}
	ents, err := os.ReadDir(res.Copy)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.Name() == "linked.db" || e.Name() == "sub" || e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			t.Errorf("the copy holds %s (%v)", e.Name(), e.Type())
		}
	}
	if b, _ := os.ReadFile(outside); string(b) != "outside" {
		t.Error("the link's target changed")
	}
	if len(res.Files) != 9 {
		t.Errorf("%d files copied, want the 9 regular ones", len(res.Files))
	}
	// Exit 1 of a program, the next day.
	r.db.after = nil
	r.db.fail[hostops.StatePartAgent] = &hostops.CommandError{Name: "skep-agent", ExitCode: 1, Stderr: "locked"}
	r.set(time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC))
	task, _ = r.pass()
	if task.Status != models.TaskFailed || !strings.Contains(task.ErrorMessage, "skep-agent (skep-agent exited 1: locked)") ||
		!strings.Contains(r.c.Problem(), "skep-agent exited 1") {
		t.Fatalf("exit 1: %s %q %q", task.Status, task.ErrorMessage, r.c.Problem())
	}
	// A drain, the day after: nothing is submitted until it is cleared.
	delete(r.db.fail, hostops.StatePartAgent)
	// The drain expires on the engine's clock, which is the test's: the
	// clock is set first.
	r.set(time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC))
	by := tasks.DrainActor{Actor: models.TaskActor{ID: "u-1", Name: "admin"}, RequestID: "r"}
	if _, _, err := r.engine.SetDrain(context.Background(), "upgrade", by); err != nil {
		t.Fatal(err)
	}
	if _, ran := r.pass(); ran {
		t.Fatal("a copy while draining")
	}
	if err := r.engine.ClearDrain(context.Background(), "upgrade", by); err != nil {
		t.Fatal(err)
	}
	if task, ran := r.pass(); !ran || task.Status != models.TaskSucceeded {
		t.Fatalf("after the drain: %v %s", ran, task.Status)
	}
}
