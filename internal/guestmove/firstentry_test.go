package guestmove

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// ADR 0014 amendment 11, section 2: whose move a refusal speaks of, and a
// move whose first entry cannot be written.

var (
	noLeader = &haapi.Error{HTTPStatus: 503, Code: "no_leader", Message: "the cluster has no leader now; nothing was written"}
	unknownW = &haapi.Error{HTTPStatus: 503, Code: "outcome_unknown", Message: "no answer came"}
)

// anotherGuest gives A a second replicated guest, a stopped VM.
func (w *world) anotherGuest(t *testing.T) {
	t.Helper()
	a, b := w.nodes[0].n, w.nodes[1].n
	a.addVM([]byte("vars"))
	b.replicaOf(a, hostops.OwnerVM, vmID, baseOf([]string{"", "disk0"}, "skep-repl-5", "5"))
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range []struct {
		typ, actor, origin string
		data               any
	}{
		{clusterstate.TypeGuestAdd, clusterstate.ActorSystem, a.id, clusterstate.GuestAdd{ID: vmID, Kind: clusterstate.KindVM, Name: "db1",
			TaskID: "a0000000-0000-4000-8000-000000000002", Owner: a.id, At: 1900000200}},
		{clusterstate.TypeGuestReplication, "user:andy", a.id, clusterstate.GuestReplication{GuestID: vmID, Target: b.id, IntervalS: 900}},
		{clusterstate.TypeGuestReplicaReady, haapi.ActorReplication, b.id,
			clusterstate.GuestReplicaReady{GuestID: vmID, Target: b.id, Ready: true, Base: "skep-repl-5"}},
	} {
		if _, err := w.apply(s.typ, "second-"+s.typ, s.actor, s.origin, s.data); err != nil {
			t.Fatalf("%s: %v", s.typ, err)
		}
	}
}

// ask asks A for a move, for 3 s at the most, and says how long it took.
func (w *world) ask(kind, id string) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(moveCtx(context.Background()), 3*time.Second)
	defer cancel()
	begin := time.Now()
	_, err := w.nodes[0].mover.Start(ctx, kind, id, models.MoveRequest{To: w.nodes[1].n.id})
	return time.Since(begin), err
}

func (w *world) set(fn func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	fn()
}

func (w *world) index() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.idx
}

// gaveUp is the answer 503 no_quorum with its outcome, inside the limit.
func gaveUp(t *testing.T, took time.Duration, err error, outcome string) {
	t.Helper()
	var me *models.Error
	if !errors.As(err, &me) || me.Code != auth.CodeNoQuorum || me.Details["outcome"] != outcome {
		t.Errorf("answer %v %+v, want no_quorum %s", err, me, outcome)
	} else if says := strings.Contains(me.Message, "may still appear"); says != (outcome == auth.OutcomeUnknown) {
		t.Errorf("outcome %s, message %q", outcome, me.Message)
	}
	if took > time.Second {
		t.Errorf("answered after %v", took)
	}
}

func TestSecondRequestSaysWhoseMove(t *testing.T) {
	t.Run("the node's copy is behind the entry", func(t *testing.T) {
		w := scenario(t)
		w.anotherGuest(t)
		before := modelHA{w.nodes[0]}.answer()
		w.behind = map[string]*haapi.Answer{"a": &before}
		w.startMovers(t)
		w.move(t)
		_, err := w.ask(w.kind, w.guest)
		wantRefusal(t, err, models.CodeMoveRefused, models.ReasonMoving)
		_, err = w.ask(hostops.OwnerVM, vmID)
		wantRefusal(t, err, models.CodeMoveRefused, models.ReasonBusy)
		w.set(func() { w.behind = nil })
		w.movedToB(t)
	})
	t.Run("the end of its last move is being finished", func(t *testing.T) {
		w := scenario(t)
		a := w.nodes[0]
		w.refuseTask = map[string]int{models.TaskGuestLeaveCancel: 1 << 30}
		w.startMovers(t)
		// A move of a skep-api that is gone: this one takes it up and aborts it.
		if err := w.lateEntry(); err != nil {
			t.Fatal(err)
		}
		within(t, "the state says aborted", func() bool { _, l := w.last(); return l.Result == clusterstate.MoveAborted })
		within(t, "A's copy says so", func() bool {
			v, err := a.mover.Show(context.Background(), w.kind, w.guest)
			return err == nil && !v.Moving
		})
		_, err := w.ask(w.kind, w.guest)
		wantRefusal(t, err, models.CodeMoveRefused, models.ReasonMoving)
		if !strings.Contains(err.Error(), "still being finished") {
			t.Errorf("message %q", err)
		}
		w.set(func() { w.refuseTask = nil })
		w.settle(t)
		w.onA(t, "restarted")
	})
}

// lateEntry applies the first entry of a move of the guest that no Start
// waits for.
func (w *world) lateEntry() error {
	a := w.nodes[0]
	return w.applyFirst(haapi.MovingData{GuestID: w.guest, MoveID: "c0000000-0000-4000-8000-0000000000c1",
		Phase: clusterstate.MovePhaseStarted, To: w.nodes[1].n.id, WasRunning: true}, a)
}

func (w *world) applyFirst(d haapi.MovingData, a *mnode) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := w.apply(clusterstate.TypeGuestMoving, "ha:"+a.n.id+":move:"+d.MoveID+":started", "user:andy", a.n.id,
		clusterstate.GuestMoving{GuestID: d.GuestID, MoveID: d.MoveID, Phase: d.Phase, To: d.To, WasRunning: d.WasRunning})
	return err
}

func TestFirstEntryNotWritten(t *testing.T) {
	t.Run("no leader from the start", func(t *testing.T) {
		w := scenario(t)
		w.anotherGuest(t)
		w.startFor = 200 * time.Millisecond
		w.onWrite = func(context.Context, haapi.WriteRequest) error { return noLeader }
		idx := w.idx
		w.startMovers(t)
		took, err := w.ask(w.kind, w.guest)
		gaveUp(t, took, err, auth.OutcomeNotWritten)
		if w.index() != idx {
			t.Error("an entry is in the log")
		}
		// The slot is free: another guest's move starts.
		w.set(func() { w.onWrite = nil })
		if _, err := w.ask(hostops.OwnerVM, vmID); err != nil {
			t.Errorf("a move of another guest: %v", err)
		}
		w.onA(t, "")
	})
	t.Run("the quorum check turns to no", func(t *testing.T) {
		w := scenario(t)
		writes := 0
		w.onWrite = func(context.Context, haapi.WriteRequest) error {
			w.set(func() { writes++; w.noQuorum = true })
			return noLeader
		}
		w.startMovers(t)
		took, err := w.ask(w.kind, w.guest)
		gaveUp(t, took, err, auth.OutcomeNotWritten)
		w.set(func() {
			if writes != 1 {
				t.Errorf("%d writes, want one", writes)
			}
		})
	})
	t.Run("a leader is back within the limit", func(t *testing.T) {
		w := scenario(t)
		w.startFor = 2 * time.Second
		writes := map[string]int{}
		w.onWrite = func(_ context.Context, req haapi.WriteRequest) (err error) {
			w.set(func() {
				if writes[req.OpID]++; strings.HasSuffix(req.OpID, ":started") && writes[req.OpID] < 4 {
					err = noLeader
				}
			})
			return err
		}
		w.startMovers(t)
		w.move(t)
		w.movedToB(t)
		w.set(func() {
			first := 0
			for op := range writes {
				if strings.HasSuffix(op, ":started") {
					first++
				}
			}
			if first != 1 {
				t.Errorf("%d moves were begun: %v", first, writes)
			}
		})
	})
}

func TestFirstEntryUnknown(t *testing.T) {
	t.Run("an answer lost, then no leader", func(t *testing.T) {
		w := scenario(t)
		w.startFor = 200 * time.Millisecond
		var once sync.Once
		w.onWrite = func(context.Context, haapi.WriteRequest) (err error) {
			err = noLeader
			once.Do(func() { err = unknownW })
			return err
		}
		w.startMovers(t)
		took, err := w.ask(w.kind, w.guest)
		gaveUp(t, took, err, auth.OutcomeUnknown)
	})
	t.Run("a write that never answers", func(t *testing.T) {
		w := scenario(t)
		w.startFor = 200 * time.Millisecond
		w.onWrite = func(ctx context.Context, _ haapi.WriteRequest) error {
			<-ctx.Done()
			return haapi.ErrNoAnswer
		}
		w.startMovers(t)
		took, err := w.ask(w.kind, w.guest)
		gaveUp(t, took, err, auth.OutcomeUnknown)
	})
}

// The entry was in the leader's log and applies after Start gave up: no one
// runs the move, so it aborts, and the guest is never stopped.
func TestFirstEntryAppliesLate(t *testing.T) {
	for _, when := range []string{"after the answer", "before the answer", "while another guest moves"} {
		t.Run(when, func(t *testing.T) {
			w := scenario(t)
			w.anotherGuest(t)
			w.startFor = 200 * time.Millisecond
			a := w.nodes[0]
			var sent haapi.MovingData
			w.onWrite = func(_ context.Context, req haapi.WriteRequest) error {
				if !strings.HasSuffix(req.OpID, ":started") {
					return nil
				}
				var d haapi.MovingData
				_ = json.Unmarshal(req.Data, &d)
				if d.GuestID != w.guest {
					return nil
				}
				first := false
				w.set(func() { first, sent = sent.MoveID == "", d })
				if !first {
					return noLeader
				}
				if when == "before the answer" {
					if err := w.applyFirst(d, a); err != nil {
						t.Error(err)
					}
				}
				return unknownW
			}
			release := make(chan struct{})
			if when == "while another guest moves" {
				w.onCopy = func(bool) { <-release }
			}
			w.startMovers(t)
			took, err := w.ask(w.kind, w.guest)
			gaveUp(t, took, err, auth.OutcomeUnknown)
			if when == "while another guest moves" {
				if _, err := w.ask(hostops.OwnerVM, vmID); err != nil {
					t.Error(err)
				}
			}
			if when != "before the answer" {
				if err := w.applyFirst(sent, a); err != nil {
					t.Fatal(err)
				}
			}
			within(t, "the move is over", func() bool { _, l := w.last(); return l.Result != "" })
			w.settle(t)
			w.onA(t, "restarted")
			close(release)
			a.lock.Lock()
			defer a.lock.Unlock()
			if a.life != 0 {
				t.Errorf("the guest went down %d times", a.life)
			}
			for _, d := range a.tasks {
				if d.Type == models.TaskContainerStop || d.Type == models.TaskContainerStart {
					t.Errorf("a task %s was submitted", d.Type)
				}
			}
		})
	}
}
