package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The review's fixes to the copy of Skep's own state (ADR 0014 step 9a-3c,
// amendment 7, "The review's fixes", F1 to F6).

func exitErr(code int, line string) error {
	return &hostops.CommandError{Name: "skep-cluster", ExitCode: code, Stderr: line}
}

// skepState lists skep-state's entries, sorted.
func (r *stateRig) skepState() []string {
	r.t.Helper()
	ents, err := os.ReadDir(filepath.Join(r.dir, StateDirName))
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// interrupt records a node.state_backup that an agent's restart
// interrupted, created at the rig's clock, as the engine's start leaves it.
func (r *stateRig) interrupt() tasks.Task {
	r.t.Helper()
	ctx := context.Background()
	t := tasks.Task{ID: fmt.Sprintf("int-%d", r.clock().UnixNano()), NodeID: r.c.o.NodeID, Type: models.TaskNodeStateBackup,
		ResourceType: ResourceState, ResourceID: r.c.o.NodeID, Actor: models.TaskActor{ID: audit.ActorBackup, Name: audit.ActorBackup},
		RequestHash: "h", Payload: json.RawMessage(`{}`), CreatedAt: r.clock()}
	if _, _, err := r.store.Create(ctx, t, "", nil); err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.store.InterruptAll(ctx, r.clock(), "interrupted", "the agent restarted"); err != nil {
		r.t.Fatal(err)
	}
	got, err := r.store.Get(ctx, t.ID)
	if err != nil || got.Status != models.TaskInterrupted {
		r.t.Fatalf("interrupt: %v %s", err, got.Status)
	}
	return got
}

// F1: the loop's first look is one interval after its start, never at once.
func TestStateLoopFirstLookWaitsOneInterval(t *testing.T) {
	r := newStateRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const interval = 400 * time.Millisecond
	started := time.Now()
	done := make(chan struct{})
	go func() { r.c.Loop(ctx, interval); close(done) }()
	time.Sleep(interval / 2)
	if l := r.list(); len(l) != 0 {
		t.Fatalf("a copy %v after the loop's start, before one interval", time.Since(started))
	}
	var l []tasks.Task
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if l = r.list(); len(l) == 1 && l[0].Status.Terminal() {
			break
		}
	}
	if len(l) != 1 || l[0].Status != models.TaskSucceeded {
		t.Fatalf("after one interval: %+v", l)
	}
	cancel()
	<-done
}

// F2: skep-cluster's exit 4 (not running) is tried again every 15 s; once
// it answers, the copy is complete and the task succeeds, the cluster's
// part taken before the other two.
func TestStateCopyWaitsForSkepCluster(t *testing.T) {
	r := newStateRig(t)
	r.db.seq[hostops.StatePartCluster] = []error{exitErr(4, "skep_cluster is not running"), exitErr(4, "skep_cluster is not running")}
	task, ran := r.pass()
	if !ran || task.Status != models.TaskSucceeded {
		t.Fatalf("%v %s %s", ran, task.Status, task.ErrorMessage)
	}
	want := []string{"init -check", hostops.StatePartCluster, hostops.StatePartCluster, hostops.StatePartCluster,
		hostops.StatePartAgent, hostops.StatePartAPI}
	if !slices.Equal(r.db.calls, want) {
		t.Fatalf("calls %v", r.db.calls)
	}
	if r.slept != 30*time.Second {
		t.Fatalf("waited %v, want two waits of 15 s", r.slept)
	}
	var res models.StateBackupResult
	json.Unmarshal(task.Result, &res)
	var raw map[string]any
	json.Unmarshal(task.Result, &raw)
	if len(res.Missing) != 0 || len(res.Files) != 9 || raw["incomplete"] != nil {
		t.Fatalf("result %s", task.Result)
	}
	if got := r.skepState(); !slices.Equal(got, []string{"20261211T020000Z"}) {
		t.Fatalf("skep-state %v", got)
	}
	if _, err := os.Stat(filepath.Join(r.dir, StateDirName, "20261211T020000Z", stateMarker)); err != nil {
		t.Fatalf("marker: %v", err)
	}
	ev, err := r.store.Events(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range ev {
		found = found || strings.Contains(e.Message, "waiting for skep_cluster")
	}
	if !found {
		t.Errorf("no progress says it waits for skep_cluster: %+v", ev)
	}
}

// F2, F3: skep-cluster that exits 4 for the whole 5 minutes: the task
// fails naming the last exit code and line; the agent's and the API's parts
// are copied into <UTC>.incomplete without the marker; no marked copy.
func TestStateCopySkepClusterNeverBack(t *testing.T) {
	r := newStateRig(t)
	r.db.fail[hostops.StatePartCluster] = exitErr(4, "skep_cluster is not running")
	task, _ := r.pass()
	if task.Status != models.TaskFailed ||
		!strings.Contains(task.ErrorMessage, "skep-cluster (skep-cluster exited 4: skep_cluster is not running)") {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	if r.slept < 5*time.Minute || r.slept > 5*time.Minute+15*time.Second {
		t.Fatalf("waited %v", r.slept)
	}
	if got := r.skepState(); !slices.Equal(got, []string{"20261211T020000Z.incomplete"}) {
		t.Fatalf("skep-state %v", got)
	}
	inc := filepath.Join(r.dir, StateDirName, "20261211T020000Z.incomplete")
	if _, err := os.Stat(filepath.Join(inc, stateMarker)); !os.IsNotExist(err) {
		t.Fatalf("the incomplete copy is marked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(inc, "agent.db")); err != nil {
		t.Fatalf("the agent's part is not in it: %v", err)
	}
	if task.ErrorDetails["copy"] != inc || task.ErrorDetails["incomplete"] != true {
		t.Fatalf("details %v", task.ErrorDetails)
	}
	// The agent's and the API's parts were taken after the wait.
	if n := len(r.db.calls); n < 3 || r.db.calls[n-2] != hostops.StatePartAgent || r.db.calls[n-1] != hostops.StatePartAPI {
		t.Fatalf("calls %v", r.db.calls)
	}
}

// F3: only the newest .incomplete is kept; keep 14 counts and removes
// complete copies only, so an incomplete run pushes no complete copy out.
func TestStateCopyIncompleteKeep(t *testing.T) {
	r := newStateRig(t)
	top := filepath.Join(r.dir, StateDirName)
	mkdirs(t, top, 0o700)
	mk := func(name string, marked bool) {
		d := filepath.Join(top, name)
		mkdirs(t, d, 0o700)
		if err := os.WriteFile(filepath.Join(d, "agent.db"), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		if marked {
			os.WriteFile(filepath.Join(d, stateMarker), nil, 0o600)
		}
	}
	var complete []string
	for i := 1; i <= 14; i++ {
		n := fmt.Sprintf("202611%02dT020000Z", i)
		complete = append(complete, n)
		mk(n, true)
	}
	for _, n := range []string{"20261208T020000Z.incomplete", "20261209T020000Z.incomplete", "20261210T020000Z.incomplete"} {
		mk(n, false)
	}
	// An incomplete run: the 14 stay; the new .incomplete is the only one.
	r.db.fail[hostops.StatePartCluster] = exitErr(1, "the state machine has applied nothing")
	task, _ := r.pass()
	if task.Status != models.TaskFailed {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	want := append(slices.Clone(complete), "20261211T020000Z.incomplete")
	if got := r.skepState(); !slices.Equal(got, want) {
		t.Fatalf("after an incomplete run:\n got %v\nwant %v", got, want)
	}
	for _, n := range complete {
		if b, err := os.ReadFile(filepath.Join(top, n, "agent.db")); err != nil || string(b) != n {
			t.Fatalf("%s changed: %v", n, err)
		}
	}
	// A complete run the next day: the newest 14 complete copies and the
	// one .incomplete.
	delete(r.db.fail, hostops.StatePartCluster)
	r.set(time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC))
	task, _ = r.pass()
	if task.Status != models.TaskSucceeded {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	want = append(slices.Clone(complete[1:]), "20261211T020000Z.incomplete", "20261212T020000Z")
	sort.Strings(want)
	if got := r.skepState(); !slices.Equal(got, want) {
		t.Fatalf("after a complete run:\n got %v\nwant %v", got, want)
	}
}

// F4: a failed copy is tried again 1, 2, 4 and 8 hours after it ended, by
// the failed copies of this UTC day, and the next UTC day at the hour
// whatever the count.
func TestStateCopyRetryDoubles(t *testing.T) {
	r := newStateRig(t)
	r.db.fail[hostops.StatePartAgent] = &hostops.CommandError{Name: "skep-agent", ExitCode: 1, Stderr: "locked"}
	task, ran := r.pass()
	if !ran || task.Status != models.TaskFailed {
		t.Fatalf("first: %v %s", ran, task.Status)
	}
	for i, wait := range []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour} {
		fin := *task.FinishedAt
		r.set(fin.Add(wait - time.Minute))
		if _, ran := r.pass(); ran {
			t.Fatalf("failure %d: tried again before %v", i+1, wait)
		}
		r.set(fin.Add(wait))
		if task, ran = r.pass(); !ran || task.Status != models.TaskFailed {
			t.Fatalf("failure %d: not tried again after %v (%v)", i+1, wait, ran)
		}
	}
	// The fifth failure ended at 17:00; 8 h later is the next day, before
	// the hour: the next try is the next day at the hour.
	if got := task.FinishedAt.UTC().Format(stampLayout); got != "20261211T170000Z" {
		t.Fatalf("fifth failure at %s", got)
	}
	r.set(time.Date(2026, 12, 12, 1, 59, 0, 0, time.UTC))
	if _, ran := r.pass(); ran {
		t.Fatal("tried again the next day before the hour")
	}
	delete(r.db.fail, hostops.StatePartAgent)
	r.set(time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC))
	if task, ran := r.pass(); !ran || task.Status != models.TaskSucceeded {
		t.Fatalf("the next day at the hour: %v %s", ran, task.Status)
	}
}

// F5: an interrupted copy is due at the next look and neither sets nor
// clears the backup check's text, in memory or after a restart.
func TestStateCopyInterrupted(t *testing.T) {
	r := newStateRig(t)
	r.db.fail[hostops.StatePartAgent] = &hostops.CommandError{Name: "skep-agent", ExitCode: 1, Stderr: "locked"}
	failed, _ := r.pass()
	if failed.Status != models.TaskFailed {
		t.Fatal(failed.Status)
	}
	want := r.c.Problem()
	if want == "" {
		t.Fatal("no text after a failed copy")
	}
	// The retry, an hour later, is interrupted by a restart of the agent.
	r.set(failed.FinishedAt.Add(time.Hour))
	r.interrupt()
	fresh := NewStateCopier(r.c.o)
	if err := fresh.Rebuild(context.Background()); err != nil || fresh.Problem() != want {
		t.Fatalf("after the restart the text is %q, want %q (%v)", fresh.Problem(), want, err)
	}
	// The engine runs the copier registered at the rig's start (in the
	// agent the same one that rebuilt): r.c stays the one that looks.
	r.set(r.clock().Add(time.Minute))
	delete(r.db.fail, hostops.StatePartAgent)
	if task, ran := r.pass(); !ran || task.Status != models.TaskSucceeded || r.c.Problem() != "" {
		t.Fatalf("the look after an interrupted copy: %v %s %q", ran, task.Status, r.c.Problem())
	}
	// An interrupted copy after a succeeded one: the text stays empty, and
	// the next day's copy is due as usual.
	r.set(time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC))
	r.interrupt()
	fresh = NewStateCopier(r.c.o)
	if err := fresh.Rebuild(context.Background()); err != nil || fresh.Problem() != "" {
		t.Fatalf("rebuilt %q %v", fresh.Problem(), err)
	}
	r.set(r.clock().Add(time.Minute))
	if task, ran := r.pass(); !ran || task.Status != models.TaskSucceeded {
		t.Fatalf("after the second interruption: %v %s", ran, task.Status)
	}
}

// F6: an interrupted daily backup of a guest is not the last daily backup
// and is no failure, as a cancelled one is not.
func TestDailyInterruptedIsNotLastDaily(t *testing.T) {
	day := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	at := func(h int) *time.Time { x := day.Add(time.Duration(h) * time.Hour); return &x }
	bk := models.TaskActor{ID: audit.ActorBackup, Name: audit.ActorBackup}
	list := []tasks.Task{ // newest first
		{ID: "today", Actor: bk, Status: models.TaskInterrupted, StartedAt: at(2), FinishedAt: at(2)},
		{ID: "yesterday", Actor: bk, Status: models.TaskSucceeded, StartedAt: at(-22), FinishedAt: at(-22)},
	}
	var st models.BackupStatus
	Daily(&st, list)
	if st.LastDaily == nil || st.LastDaily.TaskID != "yesterday" || st.DailyFailuresInARow != 0 || st.RunningTaskID != "" {
		t.Fatalf("%+v %+v", st, st.LastDaily)
	}
	st = models.BackupStatus{}
	Daily(&st, list[:1])
	if st.LastDaily != nil || st.DailyFailuresInARow != 0 {
		t.Fatalf("only an interrupted one: %+v", st)
	}
}
