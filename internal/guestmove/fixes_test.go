package guestmove

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The review's fixes of step 9b-1a (ADR 0014 amendment 9, "The review's
// fixes"), each named by its number.

// field reads one field of a task's result by its JSON name.
func field(t *testing.T, res any, name string) any {
	t.Helper()
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m[name]
}

// F1: a node that never held a guest of the kind has no dataset to rename
// the replica under. That is no refusal, and the activation makes it; one
// that exists and cannot be used is refused before the owner changes.
func TestFixParentDataset(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{hostops.OwnerContainer, hostops.OwnerVM} {
		t.Run(kind, func(t *testing.T) {
			a, b := newNode(t, "smith"), newNode(t, "langrishe")
			id, base := jailID, baseOf([]string{""}, "skep-repl-3", "3")
			if kind == hostops.OwnerVM {
				id, base = vmID, baseOf([]string{"", "disk0"}, "skep-repl-5", "5")
				a.addVM([]byte("vars"))
			} else {
				a.addJail()
			}
			b.replicaOf(a, kind, id, base)
			r := req(kind, id)
			r.Base = base.Snapshot
			b.disk.parents = map[string]bool{}
			if _, err := b.svc.CheckActivation(ctx, id, base.Snapshot); err != nil {
				t.Errorf("a missing parent was refused: %v", err)
			}
			if _, err := b.svc.runActivate(ctx, task(r), nil); err != nil {
				t.Errorf("the activation without the parent dataset: %v", err)
			} else if tr := b.disk.trees[id]; tr.place != "guest" || !b.disk.parents[kind] {
				t.Errorf("after the activation: %+v, parents %v", tr, b.disk.parents)
			}

			c := newNode(t, "star")
			c.replicaOf(a, kind, id, base)
			c.disk.parentBad = kind
			_, err := c.svc.CheckActivation(ctx, id, base.Snapshot)
			wantRefusal(t, err, models.CodeActivationRefused, "parent_unusable")
		})
	}
}

// F2: a quota below what the copy uses is refused by the check, and never
// stops an activation.
func TestFixQuota(t *testing.T) {
	ctx := context.Background()
	a := newNode(t, "smith")
	a.addJail()
	base := baseOf([]string{""}, "skep-repl-3", "3")
	r := req(hostops.OwnerContainer, jailID)
	r.Base = base.Snapshot
	t.Run("activation", func(t *testing.T) {
		b := newNode(t, "langrishe")
		b.replicaOf(a, hostops.OwnerContainer, jailID, base)
		b.disk.trees[jailID].used = 3<<30 + 1
		res, err := b.svc.runActivate(ctx, task(r), nil)
		if err != nil {
			t.Fatalf("the quota stopped the activation: %v", err)
		}
		if field(t, res, "quota_not_set") != true || b.disk.trees[jailID].quota != 0 {
			t.Fatalf("result %+v, quota %d", res, b.disk.trees[jailID].quota)
		}
		if d := res.(result).AuditDetails(); d["quota_not_set"] != true {
			t.Fatalf("audit %v", d)
		}
	})
	t.Run("check", func(t *testing.T) {
		b := newNode(t, "langrishe")
		b.replicaOf(a, hostops.OwnerContainer, jailID, base)
		b.disk.trees[jailID].used = 3 << 30 // ZFS takes a quota equal to it
		if _, err := b.svc.CheckActivation(ctx, jailID, base.Snapshot); err != nil {
			t.Fatalf("a quota equal to the use was refused: %v", err)
		}
		b.disk.trees[jailID].used++
		_, err := b.svc.CheckActivation(ctx, jailID, base.Snapshot)
		wantRefusal(t, err, models.CodeActivationRefused, "quota_below_usage")
	})
}

// F3: no check can be left out.
func TestFixChecksRequired(t *testing.T) {
	n := newNode(t, "smith")
	for name, leave := range map[string]func(*Options){
		"running":  func(o *Options) { o.Running = nil },
		"busy":     func(o *Options) { o.Busy = nil },
		"firmware": func(o *Options) { o.Firmware = nil },
		"bhyve":    func(o *Options) { o.Bhyve = nil },
	} {
		o := n.opts
		leave(&o)
		if _, err := tryNew(o); err == nil {
			t.Errorf("a service without %s was made", name)
		}
	}
	if _, err := tryNew(n.opts); err != nil {
		t.Errorf("with every check: %v", err)
	}
}

// startMovers starts both skep-apis; they stop with the test.
func (w *world) startMovers(t *testing.T) {
	for _, mn := range w.nodes {
		mn.startMover()
	}
	t.Cleanup(w.stopMovers)
}

func (w *world) move(t *testing.T) models.MoveStarted {
	t.Helper()
	st, err := w.nodes[0].mover.Start(moveCtx(context.Background()), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// clashOnStart makes the move abort after it has stopped nothing yet: B
// refuses the guest once guest.moving is written, so the last check fails
// with the guest stopped, and A has to start it again.
func (w *world) clashOnStart() {
	w.hook = func(typ string, data json.RawMessage) {
		if typ == clusterstate.TypeGuestMoving && strings.Contains(string(data), `"started"`) {
			w.nameClash()
		}
	}
}

func (w *world) last() (owner string, l clusterstate.LastMove) {
	w.mu.Lock()
	defer w.mu.Unlock()
	g, _ := w.m.GuestByID(w.guest)
	if s, _ := w.m.GuestSettings(w.guest); s.LastMove != nil {
		l = *s.LastMove
	}
	return g.Owner, l
}

func (w *world) runs(mn *mnode) bool {
	mn.n.guests.mu.Lock()
	defer mn.n.guests.mu.Unlock()
	return mn.n.guests.running[w.guest]
}

func (w *world) plan(node string, how ...string) {
	w.mu.Lock()
	w.startPlan[node] = how
	w.mu.Unlock()
}

// within polls for up to 5 s.
func within(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within 5 s: %s", what)
		}
	}
}

// F4: a start waits for what passes by itself, on the new owner after the
// activation and on the old one after an abort; anything else ends it.
func TestFixStartWaits(t *testing.T) {
	for _, how := range passingStarts {
		t.Run("b/"+how, func(t *testing.T) {
			t.Parallel()
			w := scenario(t)
			w.plan("b", how, how)
			w.startMovers(t)
			w.move(t)
			w.settle(t)
			b := w.nodes[1]
			if owner, l := w.last(); owner != b.n.id || l.Result != clusterstate.MoveCompleted || l.Detail != "" || !w.runs(b) {
				t.Fatalf("owner %s, last move %+v, runs on B %v", owner, l, w.runs(b))
			}
		})
		t.Run("a/"+how, func(t *testing.T) {
			t.Parallel()
			w := scenario(t)
			w.clashOnStart()
			w.plan("a", how, how)
			w.startMovers(t)
			w.move(t)
			w.settle(t)
			within(t, "the guest runs on A again", func() bool { return w.runs(w.nodes[0]) })
			w.onA(t, "activation_refused")
		})
	}
	for _, how := range []string{"failed", "maintenance"} {
		t.Run("b/"+how, func(t *testing.T) {
			t.Parallel()
			w := scenario(t)
			w.plan("b", how)
			w.startMovers(t)
			w.move(t)
			w.settle(t)
			if _, l := w.last(); l.Detail != models.MoveDetailStartFailed || w.runs(w.nodes[1]) {
				t.Fatalf("last move %+v, runs %v", l, w.runs(w.nodes[1]))
			}
		})
		t.Run("a/"+how, func(t *testing.T) { t.Parallel(); w := scenario(t); w.plan("a", how); w.downOnA(t) })
	}
	// What passes is waited for StallAfter at the most, saying why.
	t.Run("b/stalled", func(t *testing.T) {
		w := scenario(t)
		w.stall = time.Second
		w.plan("b", "hold")
		w.startMovers(t)
		w.move(t)
		within(t, "the step says why it waits", func() bool {
			v, err := w.nodes[1].mover.Show(context.Background(), w.kind, w.guest)
			return err == nil && v.Step == models.MoveStepStarting && strings.Contains(v.Message, "the agent does not answer")
		})
		w.settle(t)
		if _, l := w.last(); l.Detail != models.MoveDetailStartFailed {
			t.Fatalf("last move %+v", l)
		}
	})
	t.Run("a/stalled", func(t *testing.T) { w := scenario(t); w.stall = time.Second; w.plan("a", "hold"); w.downOnA(t) })
}

// downOnA is a move whose abort leaves the guest down on A: the health
// check says so until the guest runs.
func (w *world) downOnA(t *testing.T) {
	t.Helper()
	w.clashOnStart()
	w.startMovers(t)
	w.move(t)
	w.settle(t)
	a := w.nodes[0]
	text := "the move of " + w.guest + " was aborted and " + w.guest + " did not start again: "
	within(t, "the health check names the guest", func() bool { return strings.Contains(a.mover.Health(context.Background()), text) })
	if w.runs(a) {
		t.Fatal("the guest runs")
	}
	w.plan("a")
	if _, err := (modelAgent{a}).Start(context.Background(), w.kind, w.guest); err != nil {
		t.Fatal(err)
	}
	within(t, "the health check is quiet again", func() bool { return a.mover.Health(context.Background()) == "" })
}

// F5: skep-api stops between the cancel and the start. The new one starts
// the guest, unless a later task touched it.
func TestFixStartOwed(t *testing.T) {
	for _, later := range []bool{false, true} {
		t.Run(fmt.Sprintf("later task %v", later), func(t *testing.T) {
			w := scenario(t)
			w.clashOnStart()
			w.plan("a", "hold")
			w.startMovers(t)
			w.move(t)
			a := w.nodes[0]
			within(t, "the cancel succeeded", func() bool {
				a.lock.Lock()
				defer a.lock.Unlock()
				n, ok := a.newest()
				return ok && n.Type == models.TaskGuestLeaveCancel && n.Status == models.TaskSucceeded
			})
			a.stopMover()
			w.plan("a")
			if later {
				a.lock.Lock()
				(modelAgent{a}).finish(models.TaskContainerUpdate, nil, nil)
				a.lock.Unlock()
			}
			a.startMover()
			if later {
				time.Sleep(300 * time.Millisecond)
				if w.runs(a) {
					t.Fatal("a guest with a later task was started")
				}
				return
			}
			within(t, "the guest runs on A", func() bool { return w.runs(a) })
			w.onA(t, "activation_refused")
		})
	}
}

// F6: an abort while the guest is being stopped waits for the stop's end,
// not for the next retry.
func TestFixCancelWaitsForTheStop(t *testing.T) {
	w := scenario(t)
	w.retry, w.stopTakes = 4*time.Second, 200*time.Millisecond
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
	w.stops.Wait()
	from := time.Now()
	within(t, "the stop has ended and the guest runs again", func() bool { return w.runs(a) })
	if took := time.Since(from); took > 2*time.Second {
		t.Fatalf("the guest came back %v after its stop ended", took)
	}
	w.settle(t)
	w.onA(t, "operator")
}

// F7: an abort accepted after the last check and before guest.owner is
// written is kept.
func TestFixAcceptedAbortIsKept(t *testing.T) {
	w := scenario(t)
	a := w.nodes[0]
	accepted := false
	w.onCheck = func() {
		_, l := w.last()
		v, err := a.mover.Show(context.Background(), w.kind, w.guest)
		if err != nil || !v.Moving || l.MoveID != "" {
			return
		}
		if _, err := a.mover.Abort(moveCtx(context.Background()), w.kind, w.guest, v.MoveID); err == nil {
			accepted = true
		}
	}
	w.startMovers(t)
	w.move(t)
	w.settle(t)
	if !accepted {
		t.Fatal("the abort was not accepted at that point")
	}
	w.onA(t, "operator")
}

// F8: another cluster's index is another number: after a change of cluster
// its lower index is current.
func TestFixSeenBelongsToACluster(t *testing.T) {
	w := scenario(t)
	w.oldCluster = true
	w.startMovers(t)
	time.Sleep(100 * time.Millisecond) // both have read the old cluster
	w.mu.Lock()
	w.oldCluster = false
	w.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	w.move(t)
	w.settle(t)
	if owner, l := w.last(); owner != w.nodes[1].n.id || l.Result != clusterstate.MoveCompleted {
		t.Fatalf("owner %s, last move %+v", owner, l)
	}
}

// F9: right after the move B replicates the guest elsewhere, or deletes it:
// this node's state no longer lists it, and neither loop may wait for it.
func TestFixNotListed(t *testing.T) {
	for _, after := range []string{"target", "delete"} {
		t.Run("changeOwner/"+after, func(t *testing.T) {
			w := scenario(t)
			w.after = after
			a := w.nodes[0]
			w.hook = func(typ string, _ json.RawMessage) {
				if typ != clusterstate.TypeGuestOwner {
					return
				}
				w.mu.Lock()
				w.notCurrentOn, w.hook = "a", nil
				w.mu.Unlock()
				go func() {
					for !w.isAfter() {
						time.Sleep(time.Millisecond)
					}
					w.mu.Lock()
					w.notCurrentOn = ""
					w.mu.Unlock()
				}()
			}
			w.startMovers(t)
			w.move(t)
			w.settle(t)
			within(t, "A's run has ended", func() bool {
				v, err := a.mover.Show(context.Background(), w.kind, w.guest)
				return err == nil && v.Step == ""
			})
			w.end(true, true)
			if f := w.failure(); f != "" {
				t.Fatal(f)
			}
		})
	}
	// A new skep-api on A takes the move up from an answer of its middle;
	// by then B has completed it and deleted the guest.
	t.Run("abort", func(t *testing.T) {
		w := scenario(t)
		w.after = "delete"
		a := w.nodes[0]
		var middle haapi.Answer
		stopped := make(chan struct{})
		w.stale = map[string]*haapi.Answer{}
		w.hook = func(typ string, data json.RawMessage) {
			switch {
			case typ == clusterstate.TypeGuestMoving && strings.Contains(string(data), `"started"`):
				w.mu.Lock()
				middle = modelHA{a}.answer()
				w.mu.Unlock()
			case typ == clusterstate.TypeGuestOwner:
				w.mu.Lock()
				w.notCurrentOn, w.hook = "a", nil
				w.mu.Unlock()
				go func() { a.stopMover(); close(stopped) }()
			}
		}
		w.startMovers(t)
		w.move(t)
		<-stopped
		within(t, "B has deleted the guest", w.isAfter)
		w.mu.Lock()
		w.notCurrentOn = ""
		w.stale["a"] = &middle
		w.mu.Unlock()
		a.startMover()
		w.settle(t)
		w.end(true, true)
		if f := w.failure(); f != "" {
			t.Fatal(f)
		}
	})
}

// F11: a guest that did not run is never "starting".
func TestFixStartingOnlyWhenItRan(t *testing.T) {
	w := scenario(t)
	w.nodes[0].n.guests.running[w.guest] = false
	b := w.nodes[1]
	// The state shows the end of the move, and settle returns, before the
	// hook has run: its answer is waited for.
	ended := make(chan models.MoveView, 1)
	w.hook = func(typ string, data json.RawMessage) {
		if typ == clusterstate.TypeGuestMoving && strings.Contains(string(data), `"ended"`) {
			v, err := b.mover.Show(context.Background(), w.kind, w.guest)
			if err != nil {
				t.Errorf("the move's status while it ended: %v", err)
			}
			select {
			case ended <- v:
			default: // the first answer counts
			}
		}
	}
	w.startMovers(t)
	w.move(t)
	w.settle(t)
	var at models.MoveView
	select {
	case at = <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("no hook ran at the end of the move")
	}
	if at.Step != models.MoveStepActivating || at.Message != "ending the move" {
		// An empty step would be a move that this node did not end: the last
		// move and the trace say what it came to.
		owner, l := w.last()
		w.mu.Lock()
		trace := strings.Join(w.trace, "\n\t")
		w.mu.Unlock()
		t.Fatalf("while the move ended: step %q, message %q; owner %s, last move %+v\n\t%s", at.Step, at.Message, owner, l, trace)
	}
	if w.runs(b) {
		t.Fatal("it was started")
	}
}
