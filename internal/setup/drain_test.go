package setup

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
)

// drainAgent is an agent with the drain operation. The first set and every
// clear are recorded among the host's commands; renewals are counted.
type drainAgent struct {
	seqAgent
	h *upgradeHost

	mu         sync.Mutex
	reason     string
	unfinished int
	sets       int
	clears     int
	statusErr  error
	setErr     func(n int) error // the n-th set, from 1
	clearErr   error
	onStatus   func(n int, a *drainAgent) // the n-th read; runs under mu
	reads      int
}

func (a *drainAgent) Drain(ctx context.Context) (DrainStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reads++
	if a.onStatus != nil {
		a.onStatus(a.reads, a)
	}
	if err := ctx.Err(); err != nil {
		return DrainStatus{}, err
	}
	if a.statusErr != nil {
		return DrainStatus{}, a.statusErr
	}
	return DrainStatus{Reason: a.reason, UnfinishedTasks: a.unfinished}, nil
}

func (a *drainAgent) SetDrain(context.Context) (DrainStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sets++
	if a.sets == 1 {
		a.h.calls = append(a.h.calls, "drain set")
	}
	if a.setErr != nil {
		if err := a.setErr(a.sets); err != nil {
			return DrainStatus{}, err
		}
	}
	a.reason = drainReason
	return DrainStatus{Reason: a.reason, UnfinishedTasks: a.unfinished}, nil
}

func (a *drainAgent) ClearDrain(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clears++
	a.h.calls = append(a.h.calls, "drain clear")
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.clearErr != nil {
		return a.clearErr
	}
	if a.reason == drainReason {
		a.reason = ""
	}
	return nil
}

func newDrainUpgrade(t *testing.T) (*Upgrader, *upgradeHost, *drainAgent) {
	u, h := newUpgrade(t)
	a := &drainAgent{seqAgent: u.Agent.(seqAgent), h: h}
	u.Agent = a
	u.Wait = 3 * time.Second
	h.on["service skep_agent stop"] = func() { // the drain ends with the process
		a.mu.Lock()
		a.reason = ""
		a.mu.Unlock()
	}
	return u, h, a
}

const drainTestDir = "/var/db/skep/backup/0.1.0+dd7a8b6-20261122T170000Z"

// D4, D5, D8: the drain path's order; skep_api is stopped only at the end.
func TestDrainPathInOrder(t *testing.T) {
	u, h, a := newDrainUpgrade(t)
	if err := u.Upgrade(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		agentBin + " -version", apiBin + " -version", clusterBin + " version",
		clusterBin + " init -check", clusterBin + " status -json",
		"drain set",
		agentBin + " db backup -dir " + drainTestDir + " -keep 3", apiBin + " db backup -dir " + drainTestDir + " -keep 3",
		clusterBin + " db backup -dir " + drainTestDir + " -keep 3",
		"service skep_agent status", "service skep_agent stop",
		"service skep_agent start", "fstat -p 1001", agentBin + " -version",
		"service skep_cluster status", "service skep_cluster stop", "service skep_cluster start",
		"fstat -p 1002", clusterBin + " version", clusterBin + " status -json",
		"service skep_api status", "service skep_api stop", "service skep_api start", "fstat -p 1003", apiBin + " -version",
		apiBin + " admin list --import-state -data-dir /var/db/skep (as 409:409)",
	}
	if strings.Join(h.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("commands:\n%s\nwant:\n%s", strings.Join(h.calls, "\n"), strings.Join(want, "\n"))
	}
	if a.clears != 0 {
		t.Fatal("the drain was cleared before the agent's stop: a task could slip in")
	}
}

// D3: which path.
func TestDrainWhichPath(t *testing.T) {
	for _, c := range []struct {
		name, line string
		err        error
	}{
		{"404", "the running agent has no drain operation (an older build): skep_api is stopped instead while tasks finish", &AgentError{Status: 404, Code: "not_found"}},
		{"no answer", "drain cannot be read (connection refused): skep_api is stopped instead", errors.New("connection refused")},
	} {
		t.Run(c.name, func(t *testing.T) {
			u, h, a := newDrainUpgrade(t)
			a.statusErr = c.err
			var out strings.Builder
			u.Out = &out
			if err := u.Upgrade(context.Background()); err != nil {
				t.Fatal(err)
			}
			api, agent := slices.Index(h.calls, "service skep_api stop"), slices.Index(h.calls, "service skep_agent stop")
			if a.sets != 0 || api < 0 || api > agent || !strings.Contains(out.String(), c.line) {
				t.Fatalf("sets %d, calls %v\n%s", a.sets, h.calls, out.String())
			}
		})
	}
	// An active drain of any reason refuses with nothing changed.
	for _, reason := range []string{"join", "upgrade"} {
		u, h, a := newDrainUpgrade(t)
		a.reason = reason
		err := u.Upgrade(context.Background())
		var r *UpgradeRefusal
		if !errors.As(err, &r) || r.After != "" || !strings.Contains(err.Error(), "a drain (reason "+reason+") is active until") ||
			!strings.Contains(err.Error(), "another upgrade or a join is running on this host; nothing was changed") {
			t.Fatalf("%v", err)
		}
		if stoppedAny(h) || a.sets+a.clears != 0 || a.reason != reason {
			t.Fatalf("changed something: %v", h.calls)
		}
	}
	// A drain set between the read and the set.
	u, h, a := newDrainUpgrade(t)
	a.setErr = func(int) error { return &AgentError{Status: 409, Code: "drain_active", Message: "another reason"} }
	if err := u.Upgrade(context.Background()); err == nil || !strings.Contains(err.Error(), "nothing was changed") || stoppedAny(h) || a.clears != 0 {
		t.Fatalf("%v %v", err, h.calls)
	}
	// A set whose answer was lost: cleared, refused.
	u, h, a = newDrainUpgrade(t)
	a.setErr = func(int) error { return errors.New("connection reset") }
	if err := u.Upgrade(context.Background()); err == nil || !strings.Contains(err.Error(), "could not be set") || stoppedAny(h) || a.clears != 1 {
		t.Fatalf("%v %v", err, h.calls)
	}
}

// drainRefused checks a refusal of the drain path before the agent's stop:
// the drain cleared, no service touched.
func drainRefused(t *testing.T, err error, h *upgradeHost, a *drainAgent, reason, after string, clears int) {
	t.Helper()
	var r *UpgradeRefusal
	if !errors.As(err, &r) || !strings.Contains(r.Reason, reason) || !strings.Contains(r.After, "nothing was restarted: skep_agent and skep_api keep running the old build") ||
		!strings.Contains(r.After, after) {
		t.Fatalf("%T %v", err, err)
	}
	if stoppedAny(h) || a.clears != clears {
		t.Fatalf("clears %d (want %d), calls %v", a.clears, clears, h.calls)
	}
}

// D4: tasks remaining.
func TestDrainTasks(t *testing.T) {
	u, h, a := newDrainUpgrade(t)
	a.unfinished = 2
	drainRefused(t, u.Upgrade(context.Background()), h, a, "2 unfinished task(s) after waiting 3s with the agent drained; wait for them, or use --force", "no backup was made", 1)

	u, h, a = newDrainUpgrade(t)
	a.unfinished, u.Force = 2, true
	var out strings.Builder
	u.Out = &out
	if err := u.Upgrade(context.Background()); err != nil || !strings.Contains(out.String(), "--force: 2 unfinished task(s) are interrupted") {
		t.Fatalf("%v\n%s", err, out.String())
	}

	// They finish within the wait.
	u, h, a = newDrainUpgrade(t)
	a.unfinished = 2
	a.onStatus = func(n int, a *drainAgent) {
		if n == 4 {
			a.unfinished = 0
		}
	}
	if err := u.Upgrade(context.Background()); err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(h.calls, "service skep_api stop"); i < slices.Index(h.calls, "service skep_agent start") {
		t.Fatal("skep_api was stopped before the agent")
	}
}

// D5: each backup failing.
func TestDrainBackupFails(t *testing.T) {
	for _, bin := range []string{agentBin, apiBin} {
		u, h, a := newDrainUpgrade(t)
		h.fail[bin+" db backup"] = errors.New("disk full")
		drainRefused(t, u.Upgrade(context.Background()), h, a, "backup failed: disk full", "the backups made so far are in", 1)
	}
	for _, e := range []error{exitWith(1, "refused"), exitWith(4, "not running"), exitWith(-1, "killed"), errors.New("no such file")} {
		u, h, a := newDrainUpgrade(t)
		h.backupErr = []error{e}
		drainRefused(t, u.Upgrade(context.Background()), h, a, "backup failed: skep-cluster db backup", "the backups made so far are in", 1)
	}
	// A clear that fails says that the drain expires.
	u, h, a := newDrainUpgrade(t)
	h.fail[agentBin+" db backup"] = errors.New("disk full")
	a.clearErr = errors.New("connection refused")
	drainRefused(t, u.Upgrade(context.Background()), h, a, "disk full", "could not be cleared (connection refused): it expires by itself within 60 s", 1)
}

// D6: a failed renewal, a drain that is gone or another command's, a
// status that cannot be read.
func TestDrainLost(t *testing.T) {
	u, h, a := newDrainUpgrade(t)
	u.DrainRenew = time.Millisecond
	failed := make(chan struct{})
	a.setErr = func(n int) error {
		if n == 3 {
			close(failed)
			return errors.New("connection reset")
		}
		return nil
	}
	h.on[agentBin+" db backup"] = func() { <-failed; time.Sleep(20 * time.Millisecond) }
	drainRefused(t, u.Upgrade(context.Background()), h, a, "renewing the agent's drain failed: connection reset", "the backups made so far are in", 1)
	if a.sets != 3 {
		t.Fatalf("%d sets", a.sets)
	}

	for _, c := range []struct {
		name, want string
		clears     int
		f          func(*drainAgent)
	}{
		{"gone", "the agent's drain is gone", 0, func(a *drainAgent) { a.reason = "" }},
		{"another's", "another command's (reason join)", 0, func(a *drainAgent) { a.reason = "join" }},
		{"unreadable", "reading the agent's drain failed", 1, func(a *drainAgent) { a.statusErr = errors.New("timeout") }},
	} {
		for at := 2; at <= 5; at++ { // after the set, and after each of the three backups
			u, h, a := newDrainUpgrade(t)
			a.onStatus = func(n int, a *drainAgent) {
				if n == at {
					c.f(a)
				}
			}
			after := "the backups made so far are in"
			if at == 2 {
				after = "no backup was made"
			}
			drainRefused(t, u.Upgrade(context.Background()), h, a, c.want, after, c.clears)
		}
	}
	// The renewal found another command's drain: not cleared.
	u, h, a = newDrainUpgrade(t)
	u.DrainRenew = time.Millisecond
	taken := make(chan struct{})
	a.setErr = func(n int) error {
		if n == 2 {
			close(taken)
			return &AgentError{Status: 409, Code: "drain_active"}
		}
		return nil
	}
	h.on[agentBin+" db backup"] = func() { <-taken; time.Sleep(20 * time.Millisecond) }
	drainRefused(t, u.Upgrade(context.Background()), h, a, "renewing the agent's drain failed", "the backups made so far are in", 0)
}

// D4: the drain is renewed while the upgrade waits, and no more once the
// agent's stop has begun.
func TestDrainRenewed(t *testing.T) {
	u, h, a := newDrainUpgrade(t)
	u.DrainRenew = time.Millisecond
	renewed := make(chan struct{})
	a.setErr = func(n int) error {
		if n == 4 {
			close(renewed)
		}
		return nil
	}
	h.on[apiBin+" db backup"] = func() { <-renewed }
	var atStop int
	stop := h.on["service skep_agent stop"]
	h.on["service skep_agent stop"] = func() {
		stop()
		a.mu.Lock()
		atStop = a.sets
		a.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	if err := u.Upgrade(context.Background()); err != nil {
		t.Fatal(err)
	}
	if atStop < 4 || a.sets != atStop {
		t.Fatalf("sets %d at the stop, %d at the end", atStop, a.sets)
	}
}

// D7: Ctrl-C before the agent's stop clears the drain.
func TestDrainCancelled(t *testing.T) {
	for _, at := range []string{agentBin + " db backup", apiBin + " db backup", clusterBin + " db backup"} {
		u, h, a := newDrainUpgrade(t)
		ctx, cancel := context.WithCancel(context.Background())
		h.on[at] = cancel
		drainRefused(t, u.Upgrade(ctx), h, a, "interrupted", "the backups made so far are in", 1)
		if a.reason != "" {
			t.Fatal("the drain is still set")
		}
	}
	u, h, a := newDrainUpgrade(t)
	ctx, cancel := context.WithCancel(context.Background())
	a.unfinished = 1
	u.Sleep = func(time.Duration) { cancel() }
	drainRefused(t, u.Upgrade(ctx), h, a, "interrupted", "no backup was made", 1)
	// After the agent's stop it changes nothing (as today).
	u, h, a = newDrainUpgrade(t)
	ctx, cancel = context.WithCancel(context.Background())
	stop := h.on["service skep_agent stop"]
	h.on["service skep_agent stop"] = func() { stop(); cancel() }
	if err := u.Upgrade(ctx); err != nil || a.clears != 0 {
		t.Fatalf("%v, clears %d", err, a.clears)
	}
}

// D9: a failure after the agent's stop restarts skep_api.
func TestDrainFailureAfterTheStopRestartsTheAPI(t *testing.T) {
	restarted := []string{"service skep_api status", "service skep_api stop", "service skep_api start"}
	for _, c := range []struct {
		name string
		f    func(*Upgrader, *upgradeHost)
	}{
		{"agent stop", func(_ *Upgrader, h *upgradeHost) { h.fail["service skep_agent stop"] = errors.New("exit status 1") }},
		{"agent start", func(_ *Upgrader, h *upgradeHost) { h.fail["service skep_agent start"] = errors.New("exit status 1") }},
		{"agent verify", func(_ *Upgrader, h *upgradeHost) { h.textInode["skep_agent"] = "99" }},
		{"cluster start", func(_ *Upgrader, h *upgradeHost) { h.fail["service skep_cluster start"] = errors.New("exit status 1") }},
		{"cluster init", func(_ *Upgrader, h *upgradeHost) {
			h.clusterInit, h.initErr = false, errors.New("init failed")
			os.Remove(hostPath(h.root, clusterPID))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			u, h, _ := newDrainUpgrade(t)
			c.f(u, h)
			if c.name == "cluster init" {
				f := facts()
				f.Running = map[string]bool{"skep_agent": true, "skep_api": true}
				u.Prober = fakeProber{f}
			}
			err := u.Upgrade(context.Background())
			var inc *UpgradeIncomplete
			if !errors.As(err, &inc) || !strings.Contains(err.Error(), "skep_api was restarted") || strings.Contains(err.Error(), "started again") {
				t.Fatalf("%T %v", err, err)
			}
			var api []string
			for _, s := range h.calls {
				if strings.HasPrefix(s, "service skep_api") {
					api = append(api, s)
				}
			}
			if !slices.Equal(api, restarted) {
				t.Fatalf("%v", api)
			}
		})
	}
	// The restart's own stop fails.
	u, h, _ := newDrainUpgrade(t)
	h.fail["service skep_agent start"] = errors.New("exit status 1")
	h.fail["service skep_api stop"] = errors.New("exit status 1")
	if err := u.Upgrade(context.Background()); err == nil || !strings.Contains(err.Error(), "skep_api could not be restarted: stop skep_api") {
		t.Fatalf("%v", err)
	}
	// The final stop fails: incomplete, with a reading and no claim.
	u, h, _ = newDrainUpgrade(t)
	h.fail["service skep_api stop"] = errors.New("exit status 1")
	err := u.Upgrade(context.Background())
	var inc *UpgradeIncomplete
	if !errors.As(err, &inc) || !strings.Contains(err.Error(), "skep_api was running when checked") || !strings.Contains(err.Error(), "backups in") ||
		strings.Contains(err.Error(), "no database was backed up") || slices.Contains(h.calls, "service skep_api start") {
		t.Fatalf("%T %v", err, err)
	}
	// It failed and skep_api is down: it is started.
	u, h, _ = newDrainUpgrade(t)
	h.fail["service skep_api stop"] = errors.New("exit status 1")
	h.on["service skep_api stop"] = func() { os.Remove(hostPath(h.root, apiPID)) }
	if err := u.Upgrade(context.Background()); !errors.As(err, &inc) || !slices.Contains(h.calls, "service skep_api start") {
		t.Fatalf("%T %v", err, err)
	}
}

// D16, D17: the postponed backup, on both paths.
func TestPostponedClusterBackup(t *testing.T) {
	for _, drain := range []bool{true, false} {
		mk := func(t *testing.T) (*Upgrader, *upgradeHost, *strings.Builder) {
			u, h, a := newDrainUpgrade(t)
			if !drain {
				a.statusErr = &AgentError{Status: 404}
			}
			var out strings.Builder
			u.Out = &out
			return u, h, &out
		}
		backup := clusterBin + " db backup -dir " + drainTestDir + " -keep 3"
		check := func(t *testing.T, h *upgradeHost, out string, reason string, n int) {
			t.Helper()
			if !strings.Contains(out, "the running skep-cluster cannot hand out a backup ("+reason+"); it is taken right after skep_cluster restarts as the new build, before skep_api starts") {
				t.Fatal(out)
			}
			got := 0
			for _, c := range h.calls {
				if c == backup {
					got++
				}
			}
			last := len(h.calls) - 1
			for h.calls[last] != backup {
				last--
			}
			start := slices.Index(h.calls, "service skep_api start")
			if got != n || last < slices.Index(h.calls, "service skep_cluster start") || last > start {
				t.Fatalf("%d backups, last at %d: %v", got, last, h.calls)
			}
			if drain && last > slices.Index(h.calls, "service skep_api stop") {
				t.Fatal("after skep_api's stop")
			}
		}
		t.Run("exit 3", func(t *testing.T) {
			u, h, out := mk(t)
			h.backupErr = []error{exitWith(3, "an older\x1b build")}
			if err := u.Upgrade(context.Background()); err != nil {
				t.Fatal(err)
			}
			check(t, h, out.String(), "skep-cluster: an older? build", 2)
		})
		t.Run("not running", func(t *testing.T) {
			u, h, out := mk(t)
			os.Remove(hostPath(h.root, clusterPID))
			f := facts()
			f.Running = map[string]bool{"skep_agent": true, "skep_api": true}
			u.Prober = fakeProber{f}
			if err := u.Upgrade(context.Background()); err != nil {
				t.Fatal(err)
			}
			check(t, h, out.String(), "skep_cluster is not running", 1)
		})
		t.Run("fails", func(t *testing.T) {
			u, h, out := mk(t)
			h.backupErr = []error{exitWith(3, "old"), exitWith(1, "disk full")}
			err := u.Upgrade(context.Background())
			var inc *UpgradeIncomplete
			if !errors.As(err, &inc) || !strings.Contains(err.Error(), "the services run the new build, but the cluster store was not backed up: run skep-cluster db backup as root") ||
				!strings.Contains(err.Error(), "disk full") {
				t.Fatalf("%T %v", err, err)
			}
			check(t, h, out.String(), "skep-cluster: old", 2)
			if !slices.Contains(h.calls, apiBin+" admin list --import-state -data-dir /var/db/skep (as 409:409)") {
				t.Fatal("the remaining steps did not run")
			}
		})
		t.Run("fails with another failure", func(t *testing.T) {
			u, h, _ := mk(t)
			h.backupErr = []error{exitWith(3, "old"), exitWith(1, "disk full")}
			h.fail["service skep_api start"] = errors.New("exit status 1")
			err := u.Upgrade(context.Background())
			if err == nil || !strings.Contains(err.Error(), "skep_api did not come up") || !strings.Contains(err.Error(), "the cluster store was not backed up") {
				t.Fatalf("%v", err)
			}
		})
		t.Run("no cluster", func(t *testing.T) {
			u, h, out := mk(t)
			h.clusterInit = false
			os.Remove(hostPath(h.root, clusterPID))
			f := facts()
			f.Running = map[string]bool{"skep_agent": true, "skep_api": true}
			u.Prober = fakeProber{f}
			if err := u.Upgrade(context.Background()); err != nil {
				t.Fatal(err)
			}
			if slices.Contains(h.calls, backup) || !strings.Contains(out.String(), "this host had no cluster before this upgrade: nothing to back up") {
				t.Fatalf("%v\n%s", h.calls, out.String())
			}
		})
		// A failed backup on the API-stop path starts skep_api again.
		if !drain {
			u, h, _ := mk(t)
			h.backupErr = []error{exitWith(1, "disk full")}
			err := u.Upgrade(context.Background())
			if err == nil || !strings.Contains(err.Error(), "disk full") || !strings.Contains(err.Error(), "skep_api was started again") ||
				slices.Contains(h.calls, "service skep_agent stop") {
				t.Fatalf("%v", err)
			}
		}
	}
}

// F4: the runner's error wraps *exec.ExitError, so that the exit code is
// read with errors.As; a killed command has no code of its own.
func TestRunnerErrorCarriesTheExitCode(t *testing.T) {
	r := HostRunner{}
	_, err := r.Run(context.Background(), Cmd{Name: "/bin/sh", Args: []string{"-c", "echo because >&2; exit 3"}})
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("%T %v", err, err)
	}
	// Through HostCluster, with a stand-in skep-cluster.
	root := t.TempDir()
	bin := hostPath(root, clusterBin)
	os.MkdirAll(filepath.Dir(bin), 0o755)
	for _, c := range []struct {
		script string
		code   int
		out    string
	}{
		{"echo done $*", 0, "done db backup -dir /d -keep 4\n"},
		{"echo 'skep-cluster: old build' >&2; exit 3", 3, "skep-cluster: old build"},
		{"kill -9 $$", -1, "signal: killed"},
		{"exit 1", 1, "exit status 1"},
	} {
		os.WriteFile(bin, []byte("#!/bin/sh\n"+c.script+"\n"), 0o755)
		out, code := HostCluster{Root: root, Runner: r}.Backup(context.Background(), "/d", 4)
		if code != c.code || !strings.Contains(out, c.out) {
			t.Errorf("%s: %d %q", c.script, code, out)
		}
	}
	os.Remove(bin)
	if _, code := (HostCluster{Root: root, Runner: r}).Backup(context.Background(), "/d", 4); code != -1 {
		t.Errorf("missing program: %d", code)
	}
}

// D10: the three drain calls on the agent's socket.
func TestSocketAgentDrain(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "sk")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	status := http.StatusOK
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+body["reason"]+" "+r.Header.Get(agentproto.HeaderActorID))
		w.WriteHeader(status)
		if status == http.StatusOK {
			w.Write([]byte(`{"reason":"upgrade","expires_at":"2026-12-01T12:00:00Z","unfinished_tasks":3}`))
		} else {
			w.Write([]byte(`{"error":{"code":"drain_active","message":"x"}}`))
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	a, ctx := SocketAgent{Path: path}, context.Background()
	if st, err := a.Drain(ctx); err != nil || st.Reason != "upgrade" || st.UnfinishedTasks != 3 || st.ExpiresAt == nil {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := a.SetDrain(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.ClearDrain(ctx); err != nil {
		t.Fatal(err)
	}
	p := agentproto.Prefix + "/drain"
	want := []string{"GET " + p + "  skep-setup", "POST " + p + " upgrade skep-setup", "DELETE " + p + "?reason=upgrade  skep-setup"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	status = http.StatusConflict
	if _, err := a.SetDrain(ctx); !otherDrain(err) {
		t.Fatalf("%v", err)
	}
	status = http.StatusNotFound
	if _, err := a.Drain(ctx); !noDrainOperation(err) {
		t.Fatalf("%v", err)
	}
}
