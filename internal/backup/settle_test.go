package backup

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// logBuffer is a log the service writes from its goroutines.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.b.String(), s)
}

// failKeep makes the set_aside transaction fail its first n times, as a
// database error would.
func (o *overRig) failKeep(n int32) *atomic.Int32 {
	var calls atomic.Int32
	o.host.mu.Lock()
	o.host.hooks["keep row"] = func(context.Context) error {
		if calls.Add(1) <= n {
			return errors.New("fake: database is locked")
		}
		return nil
	}
	o.host.mu.Unlock()
	return &calls
}

func (o *overRig) clearCalls() {
	o.host.mu.Lock()
	o.host.calls = nil
	o.host.mu.Unlock()
}

// failedOver runs a restore over that fails, and returns its task.
func (o *overRig) failedOver() tasks.Task {
	o.t.Helper()
	started, err := o.over()
	if err != nil {
		o.t.Fatal(err)
	}
	task := o.wait(started.Task.ID)
	if task.Status != models.TaskFailed {
		o.t.Fatalf("task %s", task.Status)
	}
	return task
}

// Review fix F1: a pending row whose settle failed in the task is settled
// again by the backup service's timer, without a restart; a pass after
// that does nothing.
func TestSettleAgainWithoutRestart(t *testing.T) {
	o := newOverRig(t)
	ctx := context.Background()
	logs := &logBuffer{}
	o.svc.log = slog.New(slog.NewTextHandler(logs, nil))
	o.failKeep(2)
	o.failedOver()
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending || o.copies() != 1 {
		t.Fatalf("rows %+v copies %d", r, o.copies())
	}
	if string(o.present()["disk0"]) != "disk0 of web" {
		t.Fatalf("guest %q", o.present()["disk0"])
	}
	if vm, _ := o.vms.Get(ctx, vmA); vm.Disks[0].ID != "d0" {
		t.Fatal("the rows changed")
	}
	if p := o.svc.SetAsideProbe(ctx); !strings.Contains(p, "an unfinished restore over the original was left as it is") || !strings.Contains(p, "web") {
		t.Fatalf("probe %q", p)
	}

	o.svc.o.SettleEvery = 10 * time.Millisecond
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		o.svc.CheckLoop(lctx)
		close(done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if r := o.rows(); len(r) == 1 && r[0].State == models.SetAsideKept {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("not settled: rows %+v", o.rows())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	vm, err := o.vms.Get(ctx, vmA)
	if err != nil || vm.Disks[0].ID == "d0" || vm.NICs[0].MACAddress != "02:00:00:00:00:01" {
		t.Errorf("rows %+v %v", vm, err)
	}
	if snaps, _ := o.snaps.List(ctx, "vm", vmA); len(snaps) != 0 {
		t.Error("the snapshot rows stayed")
	}
	if p := o.svc.SetAsideProbe(ctx); !strings.HasPrefix(p, "1 set-aside copy waits to be discarded") || strings.Contains(p, "unfinished") {
		t.Errorf("probe %q", p)
	}
	if n := logs.count("an unfinished restore over the original was settled"); n != 1 {
		t.Errorf("settled logged %d times", n)
	}
	o.clearCalls()
	o.svc.SweepSetAside(ctx)
	if c := o.host.took(); len(c) != 0 {
		t.Errorf("a pass after the settle called %v", c)
	}
	o.noDestroy()
}

// F1: an outcome is logged once per change, not once per pass.
func TestSettleLogsOncePerChange(t *testing.T) {
	o := newOverRig(t)
	ctx := context.Background()
	logs := &logBuffer{}
	o.svc.log = slog.New(slog.NewTextHandler(logs, nil))
	o.failKeep(1000)
	o.failedOver()
	for range 3 {
		o.svc.SweepSetAside(ctx)
	}
	if n := logs.count("an unfinished restore over the original was left as it is"); n != 1 {
		t.Errorf("left logged %d times", n)
	}
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending {
		t.Fatalf("rows %+v", r)
	}
	o.failKeep(0)
	for range 2 {
		o.svc.SweepSetAside(ctx)
	}
	if n := logs.count("an unfinished restore over the original was settled"); n != 1 {
		t.Errorf("settled logged %d times", n)
	}
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsideKept {
		t.Errorf("rows %+v", r)
	}
	o.noDestroy()
}

// V2 (F1): the settle never runs for a row whose task is running, nor
// while a restore of the guest runs; it takes the guest's guard.
func TestSettleSkipsARunningRestore(t *testing.T) {
	t.Run("the row's own task", func(t *testing.T) {
		o := newOverRig(t)
		ctx := context.Background()
		held, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		o.host.mu.Lock()
		o.host.hooks["keep row"] = func(context.Context) error {
			once.Do(func() {
				close(held)
				<-release
			})
			return nil
		}
		o.host.mu.Unlock()
		started, err := o.over()
		if err != nil {
			t.Fatal(err)
		}
		<-held
		if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending {
			t.Fatalf("rows %+v", r)
		}
		o.clearCalls()
		o.svc.SweepSetAside(ctx)
		if c := o.host.took(); len(c) != 0 {
			t.Errorf("the pass called %v while the row's task ran", c)
		}
		close(release)
		if task := o.wait(started.Task.ID); task.Status != models.TaskSucceeded {
			t.Fatal(task.ErrorMessage)
		}
		if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsideKept {
			t.Errorf("rows %+v", r)
		}
	})
	t.Run("another restore of the guest", func(t *testing.T) {
		block := make(chan struct{})
		o := newOverRig(t, tasks.Definition{Type: "test.block", Timeout: time.Minute,
			Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) { <-block; return nil, nil }})
		ctx := context.Background()
		o.failKeep(2)
		o.failedOver()
		tk, _, err := o.engine.Submit(ctx, tasks.Request{Type: "test.block", ResourceType: "test", ResourceID: "b", Actor: who.Actor})
		if err != nil {
			t.Fatal(err)
		}
		o.svc.mu.Lock()
		o.svc.restores[vmA] = tk.ID
		o.svc.mu.Unlock()
		o.clearCalls()
		o.svc.SweepSetAside(ctx)
		if c := o.host.took(); len(c) != 0 {
			t.Errorf("the pass called %v while a restore of the guest ran", c)
		}
		close(block)
		o.wait(tk.ID)
		o.gmu.Lock()
		guarded := o.guarded
		o.gmu.Unlock()
		o.svc.SweepSetAside(ctx)
		if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsideKept {
			t.Errorf("rows %+v", r)
		}
		o.gmu.Lock()
		defer o.gmu.Unlock()
		if o.guarded != guarded+1 || o.released != o.guarded {
			t.Errorf("guards taken %d (before %d), released %d", o.guarded, guarded, o.released)
		}
	})
}
