package guestmove

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// ADR 0014 amendment 10: a guest counts as stopped only in state stopped,
// so a move never leaves it running on two nodes; and a start owed after an
// abort waits for a stop that is still going on.

// vmScenario is scenario with a running VM.
func vmScenario(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, 40, "", dbs{a: newNode(t, "smith").db, b: newNode(t, "langrishe").db})
	w.faults, w.after, w.lateStarts = false, "", 0
	w.startPlan = map[string][]string{}
	if w.kind != hostops.OwnerVM || !w.runs(w.nodes[0]) || w.deaf || w.slow {
		t.Fatal("seed 40 is not a running VM")
	}
	return w
}

func scenarioOf(t *testing.T, kind string) *world {
	if kind == hostops.OwnerVM {
		return vmScenario(t)
	}
	return scenario(t)
}

// movedToB is the end of a move that completed: the guest runs on B only.
func (w *world) movedToB(t *testing.T) {
	t.Helper()
	w.settle(t)
	w.end(true, true)
	if f := w.failure(); f != "" {
		t.Fatal(f)
	}
	if owner, l := w.last(); owner != w.nodes[1].n.id || l.Result != clusterstate.MoveCompleted || w.runs(w.nodes[0]) || !w.runs(w.nodes[1]) {
		t.Fatalf("owner %s, last move %+v, runs on A %v, on B %v", owner, l, w.runs(w.nodes[0]), w.runs(w.nodes[1]))
	}
}

// A VM whose guest system ignores the power button: an earlier stop timed
// out and left it stopping, alive. The move forces it off.
func TestMoveOfAVMWhoseStopTimedOut(t *testing.T) {
	w := vmScenario(t)
	w.deaf = true
	w.nodes[0].n.guests.set(w.guest, true, models.VMStopping, models.VMStopped)
	w.startMovers(t)
	w.move(t)
	w.movedToB(t)
}

// An operator's stop begun while the move copies the guest: the move waits
// for it, and a VM that outlives it is forced off.
func TestMoveWithAnOperatorsStopDuringTheCopy(t *testing.T) {
	for _, c := range []struct {
		name, kind string
		deaf       bool
	}{{"vm", hostops.OwnerVM, false}, {"vm that ignores it", hostops.OwnerVM, true}, {"jail", hostops.OwnerContainer, false}} {
		t.Run(c.name, func(t *testing.T) {
			w := scenarioOf(t, c.kind)
			w.deaf, w.stopTakes, w.stopLimit = c.deaf, 60*time.Millisecond, 100*time.Millisecond
			w.onCopy = func(last bool) {
				if !last {
					if _, err := (modelAgent{w.nodes[0]}).Stop(context.Background(), w.kind, w.guest, false); err != nil {
						t.Errorf("the operator's stop: %v", err)
					}
				}
			}
			w.startMovers(t)
			w.move(t)
			w.movedToB(t)
		})
	}
}

// An operator's stop already under way when the move begins: the agent
// refuses to mark the guest leaving while its task runs, the move aborts,
// and the guest is left stopped, as the operator asked (F5's rule).
func TestMoveDuringAnOperatorsStop(t *testing.T) {
	for _, kind := range []string{hostops.OwnerVM, hostops.OwnerContainer} {
		t.Run(kind, func(t *testing.T) {
			w := scenarioOf(t, kind)
			w.stopTakes, w.stopLimit = 100*time.Millisecond, time.Second
			a := w.nodes[0]
			w.startMovers(t)
			if _, err := (modelAgent{a}).Stop(context.Background(), w.kind, w.guest, false); err != nil {
				t.Fatal(err)
			}
			w.move(t)
			w.settle(t)
			w.stops.Wait()
			time.Sleep(50 * time.Millisecond)
			if owner, l := w.last(); owner != a.n.id || l.Detail != "leave_refused" || w.runs(a) || w.runs(w.nodes[1]) {
				t.Fatalf("owner %s, last move %+v, runs on A %v, on B %v", owner, l, w.runs(a), w.runs(w.nodes[1]))
			}
			if f := w.failure(); f != "" {
				t.Fatal(f)
			}
		})
	}
}

// Every other state in which the guest is alive.
func TestMoveOfAGuestInAnotherState(t *testing.T) {
	for _, c := range []struct {
		kind, state string
		later       bool // it gets there during the copy: refused before
	}{
		{hostops.OwnerVM, models.VMStarting, false},
		{hostops.OwnerVM, models.VMUnknown, false},
		{hostops.OwnerVM, models.VMFailed, true},
		{hostops.OwnerVM, "a state of a later version", false},
		{hostops.OwnerContainer, models.ContainerUnknown, false},
	} {
		t.Run(c.kind+"/"+c.state, func(t *testing.T) {
			w := scenarioOf(t, c.kind)
			set := func() { w.nodes[0].n.guests.set(w.guest, true, c.state, models.VMRunning) }
			if c.later {
				w.deaf = true // no runner is left to ask
				w.onCopy = func(last bool) {
					if !last {
						set()
					}
				}
			} else {
				set()
			}
			w.startMovers(t)
			w.move(t)
			w.movedToB(t)
		})
	}
}

// The host shows the guest down and the agent's record does not yet: a VM
// that powered off just now, whose state the agent reads every few seconds,
// and a jail whose stop task still clears up after it. A stop is refused as
// not running. The move waits for the record instead of aborting.
func TestMoveOfAGuestThatHasJustStopped(t *testing.T) {
	for _, kind := range []string{hostops.OwnerVM, hostops.OwnerContainer} {
		t.Run(kind, func(t *testing.T) {
			w := scenarioOf(t, kind)
			a := w.nodes[0]
			w.onCopy = func(last bool) {
				if last {
					return
				}
				a.lock.Lock()
				defer a.lock.Unlock()
				a.life++
				a.n.guests.set(w.guest, false, models.VMStopping, models.VMStopped)
				if kind == hostops.OwnerContainer {
					a.busy = modelAgent{a}.add(models.TaskContainerStop, models.TaskRunning, nil).ID
					w.endLater(a, a.busy, 60*time.Millisecond, func() { a.n.guests.set(w.guest, false, "", "") })
					return
				}
				w.stops.Add(1)
				go func() {
					defer w.stops.Done()
					time.Sleep(60 * time.Millisecond)
					a.lock.Lock()
					defer a.lock.Unlock()
					a.n.guests.set(w.guest, false, "", "")
				}()
			}
			w.startMovers(t)
			w.move(t)
			w.movedToB(t)
		})
	}
}

// A cancel that the agent's death interrupted, of a guest that runs and that
// nobody stopped: no start is due, so a guest that its own user shuts down
// later is left down.
func TestInterruptedCancelOfARunningGuest(t *testing.T) {
	w := vmScenario(t)
	a := w.nodes[0]
	copying := make(chan struct{})
	go func() {
		<-copying
		if _, err := a.mover.Abort(moveCtx(context.Background()), w.kind, w.guest, w.moveID()); err != nil {
			t.Error(err)
		}
	}()
	w.onCopy = func(bool) { close(copying); time.Sleep(30 * time.Millisecond) }
	cancels := 0
	w.afterCancel = func(m modelAgent) {
		if cancels++; cancels == 1 {
			id := a.order[len(a.order)-1]
			d := a.tasks[id]
			d.Status, d.Result = models.TaskInterrupted, nil
			a.tasks[id] = d
		}
	}
	w.startMovers(t)
	w.move(t)
	within(t, "the second cancel", func() bool { a.lock.Lock(); defer a.lock.Unlock(); return cancels > 1 })
	time.Sleep(50 * time.Millisecond)
	a.lock.Lock()
	a.life++
	a.n.guests.set(w.guest, false, "", "")
	a.lock.Unlock()
	time.Sleep(100 * time.Millisecond)
	if w.runs(a) {
		t.Fatal("a guest its own user shut down was started")
	}
}

// moveID is the move under way.
func (w *world) moveID() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, _ := w.m.GuestSettings(w.guest)
	return s.Moving.MoveID
}

// The agent's own look at the host, state by state.
func TestCheckStopped(t *testing.T) {
	ctx := context.Background()
	a := newNode(t, "smith")
	a.addVM(nil)
	for _, state := range []string{models.VMRunning, models.VMStarting, models.VMStopping, models.VMFailed, models.VMUnknown} {
		a.guests.set(vmID, true, state, "")
		wantRefusal(t, a.svc.CheckStopped(ctx, hostops.OwnerVM, vmID), models.CodeMoveRefused, models.ReasonRunning)
	}
	a.guests.set(vmID, false, "", "")
	if err := a.svc.CheckStopped(ctx, hostops.OwnerVM, vmID); err != nil {
		t.Fatal(err)
	}
}

// A mover that takes a stopping VM for stopped, as before amendment 10: the
// agent refuses the last copy by itself, and the move aborts.
func TestAgentRefusesTheLastCopyByItself(t *testing.T) {
	w := vmScenario(t)
	w.breaks, w.deaf = breakMover, true
	w.nodes[0].n.guests.set(w.guest, true, models.VMStopping, models.VMStopped)
	w.startMovers(t)
	w.move(t)
	w.settle(t)
	if owner, l := w.last(); owner != w.nodes[0].n.id || l.Result != clusterstate.MoveAborted || l.Detail != "copy_failed" ||
		!w.runs(w.nodes[0]) || w.runs(w.nodes[1]) {
		t.Fatalf("owner %s, last move %+v, runs on A %v, on B %v", owner, l, w.runs(w.nodes[0]), w.runs(w.nodes[1]))
	}
}

// guest.leave.cancel's start_due.
func TestStartDueWhileStopping(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{hostops.OwnerVM, hostops.OwnerContainer} {
		for _, c := range []struct {
			name           string
			before, active bool
			state, desired string
			want           any // the field is left out when false
		}{
			{"stopped by the move", true, false, "", models.VMStopped, true},
			{"a stop begun and not over", true, true, models.VMStopping, models.VMStopped, true},
			{"no stop begun", true, true, models.VMRunning, models.VMRunning, nil},
			{"did not run before", false, false, "", models.VMStopped, nil},
		} {
			t.Run(kind+"/"+c.name, func(t *testing.T) {
				a, id := newNode(t, "smith"), vmID
				if kind == hostops.OwnerVM {
					a.addVM(nil)
				} else {
					id = jailID
					a.addJail()
				}
				a.guests.set(id, c.before, "", models.VMRunning)
				if _, err := a.svc.runLeave(ctx, task(req(kind, id)), nil); err != nil {
					t.Fatal(err)
				}
				a.guests.set(id, c.active, c.state, c.desired)
				res, err := a.svc.runCancel(ctx, task(req(kind, id)), nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := field(t, res, "start_due"); got != c.want {
					t.Fatalf("start_due %v, want %v", got, c.want)
				}
			})
		}
	}
}

// abortWhileStopping begins a move, aborts it while its stop runs and kills
// the agent, whose stop task ends interrupted. A VM's shutdown goes on for
// takes; a jail's stop is finished at the agent's start.
func (w *world) abortWhileStopping(t *testing.T, takes time.Duration) {
	t.Helper()
	w.stopTakes, w.stopLimit = takes, time.Minute
	w.startMovers(t)
	st := w.move(t)
	a := w.nodes[0]
	within(t, "the stop is under way", func() bool {
		a.lock.Lock()
		defer a.lock.Unlock()
		return a.busy != ""
	})
	if _, err := a.mover.Abort(moveCtx(context.Background()), w.kind, w.guest, st.MoveID); err != nil {
		t.Fatal(err)
	}
	a.lock.Lock()
	if a.busy == "" {
		t.Error("the stop has ended already")
	}
	a.restartAgent()
	a.lock.Unlock()
	within(t, "the cancel succeeded", func() bool {
		a.lock.Lock()
		defer a.lock.Unlock()
		n, ok := a.newest()
		return ok && (n.Type == models.TaskGuestLeaveCancel || n.Type == models.TaskContainerStart) && n.Status == models.TaskSucceeded
	})
}

// R1: the agent dies during the move's stop, and the move aborts. The VM's
// shutdown outlives both: the VM is started again once it is down. A jail's
// stop is over before the agent answers, so its path did not change.
func TestAbortOutlivedByAStop(t *testing.T) {
	stoppedOnce := func(w *world) bool { a := w.nodes[0]; a.lock.Lock(); defer a.lock.Unlock(); return a.life >= 2 }
	t.Run("vm", func(t *testing.T) {
		w := vmScenario(t)
		w.abortWhileStopping(t, 150*time.Millisecond)
		within(t, "the VM went down and runs again", func() bool { return stoppedOnce(w) && w.runs(w.nodes[0]) })
		w.settle(t)
		w.onA(t, "operator")
	})
	t.Run("jail", func(t *testing.T) {
		w := scenario(t)
		w.abortWhileStopping(t, 150*time.Millisecond)
		within(t, "the jail went down and runs again", func() bool { return stoppedOnce(w) && w.runs(w.nodes[0]) })
		w.settle(t)
		w.onA(t, "operator")
	})
	t.Run("skep-api starts again during the wait", func(t *testing.T) {
		w := vmScenario(t)
		w.abortWhileStopping(t, 300*time.Millisecond)
		a := w.nodes[0]
		a.stopMover()
		if stoppedOnce(w) {
			t.Fatal("the VM is down already")
		}
		a.startMover()
		within(t, "the VM went down and runs again", func() bool { return stoppedOnce(w) && w.runs(a) })
		w.settle(t)
		w.onA(t, "operator")
	})
	// An operator's own stop during the wait is the newest task: the guest
	// is left as they asked.
	t.Run("a later task ends the wait", func(t *testing.T) {
		w := vmScenario(t)
		w.abortWhileStopping(t, time.Hour)
		a := w.nodes[0]
		if _, err := (modelAgent{a}).Stop(context.Background(), w.kind, w.guest, true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		if w.runs(a) {
			t.Fatal("a VM an operator forced off was started")
		}
	})
	// The same before the mover has looked once: the guest is down at its
	// first look, by the operator's task.
	t.Run("a later task before the first look", func(t *testing.T) {
		w := vmScenario(t)
		forced := make(chan struct{})
		var once sync.Once
		w.afterCancel = func(a modelAgent) {
			// A second cancel is possible: the mover's look at the agent's
			// rows can have read the row just before the first deleted it.
			// It finds no row; the operator stops the VM once.
			once.Do(func() {
				defer close(forced)
				if _, err := a.act(context.Background(), w.kind, w.guest, models.TaskVMForceStop, false); err != nil {
					t.Errorf("the operator's force-stop: %v", err)
				}
			})
		}
		w.stopTakes, w.stopLimit = time.Hour, time.Minute
		w.startMovers(t)
		st := w.move(t)
		a := w.nodes[0]
		within(t, "the stop is under way", func() bool {
			a.lock.Lock()
			defer a.lock.Unlock()
			return a.busy != ""
		})
		if _, err := a.mover.Abort(moveCtx(context.Background()), w.kind, w.guest, st.MoveID); err != nil {
			t.Fatal(err)
		}
		a.lock.Lock()
		a.restartAgent()
		a.lock.Unlock()
		<-forced
		time.Sleep(200 * time.Millisecond)
		if w.runs(a) {
			t.Fatal("a VM an operator forced off was started")
		}
	})
	t.Run("the wait ends", func(t *testing.T) {
		w := vmScenario(t)
		w.stall = 100 * time.Millisecond
		w.abortWhileStopping(t, time.Hour)
		a := w.nodes[0]
		within(t, "the mover is free again", func() bool {
			v, err := a.mover.Show(context.Background(), w.kind, w.guest)
			return err == nil && v.Step == ""
		})
		if h := a.mover.Health(context.Background()); !w.runs(a) || h != "" {
			t.Fatalf("runs %v, health %q", w.runs(a), h)
		}
	})
}

// stopTasks counts A's stop tasks on the guest: the graceful ones and the
// force-stops.
func (w *world) stopTasks() (graceful, force int) {
	a := w.nodes[0]
	a.lock.Lock()
	defer a.lock.Unlock()
	for _, t := range a.tasks {
		switch t.Type {
		case models.TaskVMStop:
			graceful++
		case models.TaskVMForceStop:
			force++
		}
	}
	return graceful, force
}

// killDuringStop restarts A's agent while the move's n-th graceful stop runs.
func (w *world) killDuringStop(t *testing.T, n int) {
	t.Helper()
	a := w.nodes[0]
	within(t, fmt.Sprintf("graceful stop %d is under way", n), func() bool {
		a.lock.Lock()
		defer a.lock.Unlock()
		if len(a.moverStops) != n || a.busy != a.moverStops[n-1] {
			return false
		}
		a.restartAgent()
		return true
	})
}

// The agent restarts while a VM shuts down for a move (amendment 10, section
// 5): the guest is asked again with the full time, not forced off.
func TestStopInterruptedByAnAgentRestart(t *testing.T) {
	wantStops := func(t *testing.T, w *world, graceful, force int) {
		t.Helper()
		if g, f := w.stopTasks(); g != graceful || f != force {
			t.Fatalf("%d graceful stops and %d force-stops, want %d and %d", g, f, graceful, force)
		}
	}
	t.Run("the shutdown outlives it", func(t *testing.T) {
		w := vmScenario(t)
		w.stopTakes, w.stopLimit = 100*time.Millisecond, time.Minute
		w.startMovers(t)
		w.move(t)
		w.killDuringStop(t, 1)
		w.movedToB(t)
		wantStops(t, w, 2, 0)
	})
	t.Run("a VM that ignores every request", func(t *testing.T) {
		w := vmScenario(t)
		w.deaf, w.stopLimit = true, 30*time.Millisecond
		w.startMovers(t)
		w.move(t)
		w.killDuringStop(t, 1)
		w.movedToB(t)
		wantStops(t, w, 2, 1)
	})
	t.Run("the agent restarts every time", func(t *testing.T) {
		w := vmScenario(t)
		w.deaf, w.stopLimit = true, time.Minute
		w.startMovers(t)
		w.move(t)
		for n := 1; n <= 4; n++ {
			w.killDuringStop(t, n)
		}
		w.movedToB(t)
		wantStops(t, w, 4, 1)
	})
	t.Run("the step's time is over", func(t *testing.T) {
		w := vmScenario(t)
		w.deaf, w.stopLimit, w.stall = true, time.Minute, 200*time.Millisecond
		w.startMovers(t)
		w.move(t)
		a := w.nodes[0]
		within(t, "the stop is under way", func() bool { g, _ := w.stopTasks(); return g == 1 })
		time.Sleep(250 * time.Millisecond)
		a.lock.Lock()
		a.restartAgent()
		a.lock.Unlock()
		w.movedToB(t)
		wantStops(t, w, 1, 1)
	})
	t.Run("an abort during the second try", func(t *testing.T) {
		w := vmScenario(t)
		w.stopTakes, w.stopLimit = 200*time.Millisecond, time.Minute
		w.startMovers(t)
		st := w.move(t)
		a := w.nodes[0]
		w.killDuringStop(t, 1)
		within(t, "the second try is under way", func() bool { g, _ := w.stopTasks(); return g == 2 })
		if v, err := a.mover.Show(context.Background(), w.kind, w.guest); err != nil || !strings.Contains(v.Message, "the agent restarted") {
			t.Errorf("the move's message is %q (%v)", v.Message, err)
		}
		if _, err := a.mover.Abort(moveCtx(context.Background()), w.kind, w.guest, st.MoveID); err != nil {
			t.Fatal(err)
		}
		within(t, "the VM went down and runs again", func() bool {
			a.lock.Lock()
			defer a.lock.Unlock()
			return a.life >= 2 && w.runs(a)
		})
		w.settle(t)
		w.onA(t, "operator")
		wantStops(t, w, 2, 0)
	})
}

// Either half of the fix alone keeps the guest off two nodes; with neither,
// as before amendment 10, the model finds it running on both.
func TestMoveModelWithoutTheFix(t *testing.T) {
	const seeds = 240
	twoNodes := func(failed map[int64]string) int {
		n := 0
		for _, f := range failed {
			if strings.Contains(f, "run it") || strings.Contains(f, "active on its old owner") {
				n++
			}
		}
		return n
	}
	if failed := runModel(t, 1, seeds, breakAgent); len(failed) > 0 {
		t.Errorf("without the agent's refusal the mover alone does not hold: %v", failed)
	}
	if n := twoNodes(runModel(t, 1, seeds, breakMover)); n > 0 {
		t.Errorf("with a mover that asks wrongly, the agent let %d seeds through", n)
	}
	n := twoNodes(runModel(t, 1, seeds, breakBoth))
	t.Logf("without both: %d of %d seeds", n, seeds)
	if n == 0 {
		t.Error("without the fix no seed fails: the model does not see the fault")
	}
}
