package guestmove

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// ADR 0014 amendment 11, D1: a stop the agent does not take now is asked
// again, and a start waits for a guest that is starting already.

func (w *world) refuseStops(hold bool, how ...string) {
	w.mu.Lock()
	w.stopPlan, w.stopHold = how, hold
	w.mu.Unlock()
}

// waitsToStop is true once the move says why it has not stopped the guest.
func (w *world) waitsToStop(t *testing.T) {
	t.Helper()
	within(t, "the step says why it waits", func() bool {
		v, err := w.nodes[0].mover.Show(context.Background(), w.kind, w.guest)
		return err == nil && v.Step == models.MoveStepStopping && strings.Contains(v.Message, "waiting to stop the guest: the agent does not answer")
	})
}

func (w *world) forced() int { _, f := w.stopTasks(); return f }

func TestStopRefusedForNow(t *testing.T) {
	for _, kind := range []string{hostops.OwnerVM, hostops.OwnerContainer} {
		for _, how := range passingStops {
			t.Run(kind+"/"+how+", then accepted", func(t *testing.T) {
				w := scenarioOf(t, kind)
				// More refusals than amendment 10's three repeats: they do not count.
				w.refuseStops(false, how, how, how, how, how)
				w.startMovers(t)
				w.move(t)
				w.movedToB(t)
				if w.forced() != 0 {
					t.Fatal("the VM was forced off")
				}
			})
		}
		t.Run(kind+"/for the step's whole time", func(t *testing.T) {
			w := scenarioOf(t, kind)
			w.stall = 300 * time.Millisecond
			w.refuseStops(true, "unavailable")
			w.startMovers(t)
			w.move(t)
			w.waitsToStop(t)
			w.settle(t)
			w.onA(t, "stalled")
			if a := w.nodes[0]; w.forced() != 0 || a.life != 0 {
				t.Fatalf("%d force-stops, the guest went down %d times", w.forced(), a.life)
			}
		})
		t.Run(kind+"/an abort during the wait", func(t *testing.T) {
			w := scenarioOf(t, kind)
			w.refuseStops(true, "unavailable")
			w.startMovers(t)
			st := w.move(t)
			w.waitsToStop(t)
			if _, err := w.nodes[0].mover.Abort(moveCtx(context.Background()), w.kind, w.guest, st.MoveID); err != nil {
				t.Fatal(err)
			}
			w.settle(t)
			w.onA(t, "operator")
			if a := w.nodes[0]; w.forced() != 0 || a.life != 0 {
				t.Fatalf("%d force-stops, the guest went down %d times", w.forced(), a.life)
			}
		})
	}
	// A refusal that does not pass ends the move; the VM was never asked to
	// shut down, so it is not forced off.
	t.Run("vm/maintenance", func(t *testing.T) {
		w := vmScenario(t)
		w.refuseStops(true, "maintenance")
		w.startMovers(t)
		w.move(t)
		w.settle(t)
		w.onA(t, "stop_failed")
		if w.forced() != 0 {
			t.Fatal("the VM was forced off")
		}
	})
}

// The start that ends a move finds the guest starting already: it waits. It
// asks for a start only when the guest has stopped.
func TestStartOfAGuestThatStarts(t *testing.T) {
	for _, c := range []struct {
		name  string
		comes bool // it comes up; otherwise it goes down again
	}{{"then running", true}, {"then stopped", false}} {
		t.Run(c.name, func(t *testing.T) {
			w := vmScenario(t)
			b := w.nodes[1]
			w.hook = func(typ string, _ json.RawMessage) {
				if typ != clusterstate.TypeGuestActivated {
					return
				}
				b.lock.Lock()
				defer b.lock.Unlock()
				b.life++
				b.n.guests.set(w.guest, true, models.VMStarting, models.VMRunning)
				w.stops.Add(1)
				go func() {
					defer w.stops.Done()
					time.Sleep(60 * time.Millisecond)
					b.lock.Lock()
					defer b.lock.Unlock()
					b.n.guests.set(w.guest, c.comes, "", models.VMRunning)
				}()
			}
			w.startMovers(t)
			w.move(t)
			w.movedToB(t)
			if _, l := w.last(); l.Detail != "" {
				t.Fatalf("the move ended with %q", l.Detail)
			}
			starts := 0
			b.lock.Lock()
			for _, d := range b.tasks {
				if d.Type == models.TaskVMStart {
					starts++
				}
			}
			b.lock.Unlock()
			if want := map[bool]int{true: 0, false: 1}[c.comes]; starts != want {
				t.Fatalf("%d starts were asked, want %d", starts, want)
			}
		})
	}
}

// D3: a leave row written in another cluster is left alone, and the health
// check names it.
func TestRowOfAnotherCluster(t *testing.T) {
	ctx := context.Background()
	w := scenario(t)
	a := w.nodes[0]
	r := req(w.kind, w.guest)
	r.ClusterID = "0dd00000-0000-4000-8000-000000000000"
	if _, err := a.n.svc.runLeave(ctx, task(r), nil); err != nil {
		t.Fatal(err)
	}
	before, _, err := a.n.moves.Get(ctx, w.guest)
	if err != nil {
		t.Fatal(err)
	}
	w.startMovers(t)
	within(t, "the health check names the row", func() bool {
		h := a.mover.Health(ctx)
		return strings.Contains(h, "a leave row of the guest "+w.guest+" written in another cluster ("+r.ClusterID+"); nothing is done with it")
	})
	time.Sleep(100 * time.Millisecond)
	after, ok, err := a.n.moves.Get(ctx, w.guest)
	if err != nil || !ok || !reflect.DeepEqual(after, before) {
		t.Fatalf("the row was %+v and is %+v (%v, %v)", before, after, ok, err)
	}
	a.lock.Lock()
	defer a.lock.Unlock()
	if len(a.order) != 0 || !w.runs(a) {
		t.Fatalf("%d tasks were submitted, the guest runs: %v", len(a.order), w.runs(a))
	}
}
