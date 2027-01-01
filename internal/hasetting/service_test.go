package hasetting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	me     = "0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"
	target = "2d7a5c74-9b2a-4e7a-9f2d-5b3f8b2c1e33"
	third  = "1c6f4b63-8a1f-4d69-8e1c-4a2e7a1b0d22"
	guest  = "aaaaaaaa-1111-4222-8333-444444444444"
)

// world is a cluster and this node's agent, as far as HA goes: they outlive
// a skep-api. cut stops the skep-api at its n-th step: a call that changes
// something, before or after it took effect.
type world struct {
	mu sync.Mutex
	// index moves with a change, applied with every entry.
	index, applied uint64
	on             bool   // the state
	flag           string // the agent's row: "", pending or on
	lag            int    // reads that still show the state before the last write
	old            bool
	g              haapi.Guest
	current        bool
	allow          bool
	tr             models.TargetReplica
	members        int
	unfin          bool
	noLease        bool
	unconfirmed    bool
	late           time.Duration // how long a sent entry may be on its way
	stuckOff       bool          // a task off fails: no confirmed answer
	writes         []haapi.WriteRequest
	forms          []string
	// write answers instead of the state machine.
	write func(n int, req haapi.WriteRequest) error
	tasks map[string]models.TaskDetail
	locks map[string]bool

	steps, cutAt int
	cutAfter     bool
	stop         func()
}

func newWorld() *world {
	return &world{index: 10, applied: 10, current: true, allow: true, members: 3, tasks: map[string]models.TaskDetail{}, locks: map[string]bool{},
		tr: models.TargetReplica{HAAllowed: true},
		g: haapi.Guest{ID: guest, Kind: "vm", Name: "web1", Owner: me, Replication: &clusterstate.Replication{Target: target, IntervalS: 300},
			ReplicaReady: []clusterstate.ReplicaReady{{Target: target, Ready: true, Base: "skep-repl-1"}}}}
}

var errCut = errors.New("skep-api is gone")

// step is one call that changes something; do is its effect.
func (w *world) step(ctx context.Context, do func()) error {
	if ctx.Err() != nil {
		return errCut
	}
	w.steps++
	if w.steps == w.cutAt {
		if w.cutAfter {
			do()
		}
		w.stop()
		return errCut
	}
	do()
	return nil
}

func (w *world) Read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error) {
	if ctx.Err() != nil {
		return haapi.Answer{}, errCut
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	g := w.g
	on, index, applied := w.on, w.index, w.applied
	if w.lag > 0 {
		w.lag--
		on, index, applied = w.old, w.index-1, w.applied-1
	}
	if on {
		g.HA = &clusterstate.HASetting{On: true}
	}
	return haapi.Answer{ClusterID: "c", NodeID: me, Epoch: 1, FeatureLevel: 2, Index: index, Applied: applied, Current: w.current, Confirmed: !w.unconfirmed, Guests: []haapi.Guest{g}}, nil
}

func (w *world) Write(ctx context.Context, req haapi.WriteRequest) (haapi.WriteResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writes = append(w.writes, req)
	if w.write != nil {
		if err := w.write(len(w.writes), req); err != nil {
			return haapi.WriteResult{}, err
		}
	}
	var d haapi.HAData
	if err := json.Unmarshal(req.Data, &d); err != nil {
		return haapi.WriteResult{}, err
	}
	out := haapi.WriteUnchanged
	err := w.step(ctx, func() {
		w.applied++
		if w.on != d.On {
			w.old, w.on, out = w.on, d.On, haapi.WriteApplied
			w.index++
			w.lag = 2
		}
	})
	return haapi.WriteResult{Index: w.applied, ClusterID: "c", Outcome: out}, err
}

func (w *world) HAGuests(ctx context.Context) (models.AgentHA, error) {
	if ctx.Err() != nil {
		return models.AgentHA{}, errCut
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	a := models.AgentHA{AllowWithoutWatchdog: w.allow}
	if w.flag != "" {
		a.Flags = []models.HAFlag{{GuestID: guest, Kind: "vm", ClusterID: "c", State: w.flag}}
	}
	return a, nil
}

// SetHA is the agent's guest.ha.set: off believes only the true state.
func (w *world) SetHA(ctx context.Context, req models.HATask) (models.Task, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.forms = append(w.forms, req.Form)
	d := models.TaskDetail{}
	d.ID, d.Status = fmt.Sprintf("t%d", len(w.forms)), models.TaskSucceeded
	fail := func(code string) { d.Status, d.Error = models.TaskFailed, &models.TaskError{Code: code, Message: code} }
	err := w.step(ctx, func() {
		switch {
		case req.Form == models.HAFormPending && w.noLease:
			fail(models.CodeHARefused)
		case req.Form == models.HAFormPending && w.flag == "":
			w.flag = models.HAFlagPending
		case req.Form == models.HAFormPending:
		case w.stuckOff:
			fail(models.CodeClusterStateUnknown)
		case w.on:
			fail(models.CodeHAOn)
		default:
			w.flag = ""
		}
	})
	w.tasks[d.ID] = d
	return models.Task{ID: d.ID}, err
}

func (w *world) Task(ctx context.Context, id string) (models.TaskDetail, error) {
	if ctx.Err() != nil {
		return models.TaskDetail{}, errCut
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.tasks[id], nil
}

func (w *world) SetAsides(context.Context) (models.SetAsideList, error) {
	l := models.SetAsideList{}
	if w.unfin {
		l.Unfinished = []models.SetAsideCopy{{GuestID: guest}}
	}
	return l, nil
}

func (w *world) TargetReplica(context.Context, string, string) (models.TargetReplica, error) {
	return w.tr, nil
}

func (w *world) TryLockGuest(id string) (func(), bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.locks[id] {
		return nil, false
	}
	w.locks[id] = true
	return func() { w.mu.Lock(); delete(w.locks, id); w.mu.Unlock() }, true
}

func (w *world) LockGuest(ctx context.Context, id string) (func(), error) {
	for {
		if r, ok := w.TryLockGuest(id); ok {
			return r, nil
		}
		select {
		case <-ctx.Done():
			return nil, &models.Error{Code: models.CodeReplicationRefused, Message: "busy"}
		case <-time.After(time.Millisecond):
		}
	}
}

func (w *world) peers() (peerapi.PeersAnswer, bool) {
	a := peerapi.PeersAnswer{ClusterID: "c", NodeID: me, Current: true}
	for i, id := range []string{me, target, third} {
		a.Peers = append(a.Peers, peerapi.Peer{NodeID: id, Name: []string{"smith", "star", "langrishe"}[i], State: "member", RaftServer: i < w.members})
	}
	return a, true
}

// api starts a skep-api on the world.
func (w *world) api(t *testing.T) *Service {
	s := New(Options{Agent: w, HA: w, Relay: w, Peers: w.peers, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	s.repeatFor, s.answerIn, s.taskFor, s.showFor, s.pause = 60*time.Millisecond, 5*time.Second, 200*time.Millisecond, 200*time.Millisecond, time.Millisecond
	s.lateFor, s.quietAt = w.late, time.Now().Add(w.late)
	w.mu.Lock()
	w.stop, w.steps = s.cancel, 0
	w.mu.Unlock()
	t.Cleanup(s.Stop)
	return s
}

// released waits until a change that was answered has given the guest's lock
// back: Set answers first, and a round passes over a guest that is locked.
func (w *world) released(t *testing.T) {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	release, err := w.LockGuest(c, guest)
	if err != nil {
		t.Fatalf("the guest's lock was not given back: %v", err)
	}
	release()
}

func ctx() context.Context {
	return agentproto.WithCaller(context.Background(), agentproto.Caller{ActorID: "u-1", ActorName: "andy", RequestID: "req-1"})
}

func reason(err error) string {
	var me *models.Error
	if !errors.As(err, &me) {
		return fmt.Sprint(err)
	}
	if r, ok := me.Details["reason"].(string); ok {
		return r
	}
	if o, ok := me.Details["outcome"].(string); ok {
		return me.Code + " " + o
	}
	return me.Code
}

// D16: on and off, with the flag before the entry and gone after it, over a
// copy that lags; each answer is what the state says.
func TestOnAndOff(t *testing.T) {
	w := newWorld()
	s := w.api(t)
	v, err := s.Set(ctx(), "vm", guest, true)
	if err != nil || !v.On || !v.Protected || v.Outcome != OutcomeApplied || v.Host == nil {
		t.Fatalf("on: %+v %v", v, err)
	}
	if len(w.writes) != 1 || w.writes[0].Actor != "user:andy" || strings.Join(w.forms, ",") != "pending" {
		t.Fatalf("on: %+v %v", w.writes, w.forms)
	}
	if v, err := s.Set(ctx(), "vm", guest, true); err != nil || v.Outcome != OutcomeUnchanged || len(w.writes) != 1 {
		t.Fatalf("on again: %+v %v", v, err)
	}
	if err := s.Refuse(ctx(), guest, "it is deleted"); reason(err) != models.CodeHAOn {
		t.Fatalf("refuse: %v", err)
	}
	v, err = s.Set(ctx(), "vm", guest, false)
	if err != nil || v.On || v.Host != nil || v.MarkLeft != nil || w.flag != "" {
		t.Fatalf("off: %+v %v, flag %q", v, err, w.flag)
	}
	if v, err := s.Set(ctx(), "vm", guest, false); err != nil || v.Outcome != OutcomeUnchanged || len(w.writes) != 2 {
		t.Fatalf("off again: %+v %v", v, err)
	}
	if err := s.Refuse(ctx(), guest, "it is deleted"); err != nil {
		t.Fatalf("refuse: %v", err)
	}
}

// D16: every condition is asked before the host's flag and the entry.
func TestOnRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(w *world)
		want string
	}{
		"not current":      {func(w *world) { w.current = false }, "no_quorum " + auth.OutcomeNotWritten},
		"another owner":    {func(w *world) { w.g.Owner = target }, models.ReasonNotOwner},
		"moving":           {func(w *world) { w.g.Moving = &clusterstate.Moving{MoveID: "m"} }, models.ReasonMoving},
		"no replication":   {func(w *world) { w.g.Replication = nil }, models.ReasonNoReplication},
		"not ready":        {func(w *world) { w.g.ReplicaReady = nil }, models.ReasonReplicaState},
		"a missing bridge": {func(w *world) { w.g.ReplicaReady[0].MissingBridges = []string{"bridge1"} }, models.ReasonBridges},
		"no member":        {func(w *world) { w.g.Replication.Target = "gone" }, models.ReasonTargetMember},
		"two voters":       {func(w *world) { w.members = 2 }, models.ReasonVoters},
		"a restore":        {func(w *world) { w.unfin = true }, models.ReasonBusy},
		"no exception":     {func(w *world) { w.allow = false }, models.ReasonNoWatchdog},
		"target's":         {func(w *world) { w.tr.HAAllowed = false }, models.ReasonNoWatchdog},
	} {
		w := newWorld()
		c.set(w)
		if _, err := w.api(t).Set(ctx(), "vm", guest, true); reason(err) != c.want || len(w.writes)+len(w.forms) != 0 {
			t.Errorf("%s: %v; %d writes, tasks %v", name, err, len(w.writes), w.forms)
		}
	}
	w := newWorld()
	w.noLease = true
	if _, err := w.api(t).Set(ctx(), "vm", guest, true); err == nil || len(w.writes) != 0 {
		t.Fatalf("without a lease: %v, %d writes", err, len(w.writes))
	}
}

// D5, D16: a refusal takes the flag away; an unknown outcome is repeated
// with one operation ID and leaves the flag, also when the repeat is
// refused: the first attempt may still be on its way to the leader.
func TestOnOutcomes(t *testing.T) {
	refused := &haapi.Error{HTTPStatus: 409, Code: "moving", Message: "moving"}
	invalid := &haapi.Error{HTTPStatus: 400, Code: "invalid_request", Message: "invalid"}
	voters := &haapi.Error{HTTPStatus: 409, Code: haapi.CodeVoters, Message: "voters"}
	unknown := &haapi.Error{HTTPStatus: 503, Code: "outcome_unknown", Message: "?"}
	noLeader := &haapi.Error{HTTPStatus: 503, Code: "no_leader", Message: "?"}
	for name, c := range map[string]struct {
		answers []error // the last repeats
		want    string
		flag    string
	}{
		"refused":                {[]error{refused}, "moving", ""},
		"voters":                 {[]error{voters}, haapi.CodeVoters, ""},
		"unknown, then refused":  {[]error{unknown, refused}, "no_quorum " + auth.OutcomeUnknown, "pending"},
		"unknown, old leader":    {[]error{unknown, invalid}, "no_quorum " + auth.OutcomeUnknown, "pending"},
		"unknown, then voters":   {[]error{unknown, voters}, "no_quorum " + auth.OutcomeUnknown, "pending"},
		"no answer, then voters": {[]error{haapi.ErrNoAnswer, voters}, "no_quorum " + auth.OutcomeUnknown, "pending"},
		"unknown":                {[]error{unknown}, "no_quorum " + auth.OutcomeUnknown, "pending"},
		"no leader":              {[]error{noLeader}, "no_quorum " + auth.OutcomeNotWritten, "pending"},
	} {
		w := newWorld()
		w.write = func(n int, _ haapi.WriteRequest) error { return c.answers[min(n, len(c.answers))-1] }
		_, err := w.api(t).Set(ctx(), "vm", guest, true)
		if reason(err) != c.want || w.flag != c.flag {
			t.Errorf("%s: %v, flag %q", name, err, w.flag)
		}
		for _, r := range w.writes {
			if r.OpID != w.writes[0].OpID {
				t.Errorf("%s: another operation ID", name)
			}
		}
	}
	w := newWorld()
	w.write = func(n int, _ haapi.WriteRequest) error {
		if n < 3 {
			return unknown
		}
		return nil
	}
	if v, err := w.api(t).Set(ctx(), "vm", guest, true); err != nil || !v.On || len(w.writes) != 3 {
		t.Fatalf("applied by a repeat: %+v %v", v, err)
	}
}

// D16: off counts when only the host's mark is left; the round removes it.
func TestOffLeavesTheMark(t *testing.T) {
	w := newWorld()
	w.on, w.flag, w.stuckOff = true, models.HAFlagOn, true
	s := w.api(t)
	v, err := s.Set(ctx(), "vm", guest, false)
	if err != nil || v.On || v.MarkLeft == nil || w.on || w.flag != models.HAFlagOn {
		t.Fatalf("%+v %v flag %q", v, err, w.flag)
	}
	w.released(t)
	s.Settle(context.Background())
	if w.flag != models.HAFlagOn {
		t.Fatal("removed without a confirmed state")
	}
	w.stuckOff = false
	n := len(w.writes)
	s.Settle(context.Background())
	if w.flag != "" || len(w.writes) != n {
		t.Fatalf("flag %q, %d writes", w.flag, len(w.writes)-n)
	}
}

// D16: the round writes an off of its own before a pending flag goes, never
// repeats an on, touches nothing while HA is on, the guest moves, another
// node owns it or a request holds the lock.
func TestSettle(t *testing.T) {
	bg := context.Background()
	w := newWorld()
	w.flag = models.HAFlagPending
	w.api(t).Settle(bg)
	if w.flag != "" || len(w.writes) != 1 || w.writes[0].Actor != haapi.ActorHA || !strings.Contains(string(w.writes[0].Data), `"on":false`) {
		t.Fatalf("flag %q, writes %+v", w.flag, w.writes)
	}
	for name, set := range map[string]func(w *world){
		"HA on":         func(w *world) { w.on = true },
		"moving":        func(w *world) { w.g.Moving = &clusterstate.Moving{MoveID: "m"} },
		"another owner": func(w *world) { w.g.Owner = target },
		"not current":   func(w *world) { w.current = false },
		"not confirmed": func(w *world) { w.unconfirmed = true },
		"locked":        func(w *world) { w.locks[guest] = true },
		"off refused":   func(w *world) { w.write = func(int, haapi.WriteRequest) error { return haapi.ErrNoAnswer } },
	} {
		w := newWorld()
		w.flag = models.HAFlagPending
		set(w)
		w.api(t).Settle(bg)
		if w.flag != models.HAFlagPending || len(w.forms) != 0 {
			t.Errorf("%s: flag %q, tasks %v", name, w.flag, w.forms)
		}
	}
}

// D21: skep-api stopped at each step of on and of off, before and after the
// step took effect, and again at each step of the rounds that follow: once
// it stays up, the state and the flag agree, HA was never on in the state
// without a flag, and an off is never undone.
func TestCutAnywhere(t *testing.T) {
	cases := 0
	for _, on := range []bool{true, false} {
		for cut := 1; cut <= 4; cut++ {
			for again := 0; again <= 3; again++ {
				for _, after := range []bool{true, false} {
					cases++
					name := fmt.Sprintf("on=%v cut=%d again=%d after=%v", on, cut, again, after)
					w := newWorld()
					if !on {
						w.on, w.flag = true, models.HAFlagOn
					}
					w.cutAt, w.cutAfter = cut, after
					s := w.api(t)
					_, _ = s.Set(ctx(), "vm", guest, on)
					s.Stop()
					check := func(when string) {
						t.Helper()
						if w.on && w.flag == "" {
							t.Errorf("%s, %s: HA on and no flag", name, when)
						}
					}
					check("cut")
					wasOff := !w.on
					w.cutAt = again
					s = w.api(t)
					s.Settle(context.Background())
					s.Stop()
					check("cut again")
					w.cutAt = 0
					s = w.api(t)
					for range 4 { // the copy lags by two reads
						s.Settle(context.Background())
						check("settled")
					}
					if w.on != (w.flag != "") {
						t.Errorf("%s: at the end on=%v flag %q", name, w.on, w.flag)
					}
					if wasOff && w.on {
						t.Errorf("%s: HA came on by itself", name)
					}
				}
			}
		}
	}
	t.Logf("%d cases", cases)
}

// D16: the change goes on when the request ends, and the answer says so.
func TestAnswerBeforeTheEnd(t *testing.T) {
	w := newWorld()
	s := w.api(t)
	s.answerIn = 20 * time.Millisecond
	s.repeatFor = 5 * time.Second
	gate := make(chan struct{})
	w.write = func(int, haapi.WriteRequest) error {
		select {
		case <-gate:
			return nil
		default:
			return &haapi.Error{HTTPStatus: 503, Code: "outcome_unknown", Message: "?"}
		}
	}
	if _, err := s.Set(ctx(), "vm", guest, true); reason(err) != "no_quorum "+auth.OutcomeUnknown {
		t.Fatalf("%v", err)
	}
	close(gate)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		on := w.on
		w.mu.Unlock()
		if on {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the change did not go on")
		}
	}
}

// R1: a round does not take a copy that is behind this process's own entry
// for the state: it would undo an HA that was just turned on.
func TestSettleBehindTheEntry(t *testing.T) {
	w := newWorld()
	s := w.api(t)
	if _, err := s.Set(ctx(), "vm", guest, true); err != nil {
		t.Fatal(err)
	}
	w.old, w.lag = false, 1000
	w.released(t)
	s.Settle(context.Background())
	if !w.on || w.flag == "" || len(w.writes) != 1 {
		t.Fatalf("on=%v flag %q, %d writes", w.on, w.flag, len(w.writes))
	}
}

// An off that changes nothing is an entry like any other: the state's own
// index does not move with it, and the copy that holds it is not behind.
func TestUnchangedEntryIsNotBehind(t *testing.T) {
	w := newWorld()
	s := w.api(t)
	w.flag = models.HAFlagPending
	if _, err := s.Set(ctx(), "vm", guest, false); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Get(ctx(), "vm", guest); err != nil || v.On {
		t.Fatalf("after an unchanged off: %+v %v", v, err)
	}
}

// The review's first finding: an "on" that a dead skep-api sent may reach
// the leader after an "off" that was sent later. Neither a round nor a
// user's off takes the mark away before it can no longer come.
func TestEntryOfADeadSkepAPIArrivesLate(t *testing.T) {
	arrives := func(w *world) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.on, w.index, w.applied = true, w.index+1, w.applied+1
	}
	for _, flag := range []string{models.HAFlagPending, models.HAFlagOn} {
		w := newWorld()
		w.flag, w.late = flag, time.Hour
		s := w.api(t)
		s.Settle(context.Background())
		arrives(w)
		s.Settle(context.Background())
		if !w.on || w.flag != flag || len(w.writes)+len(w.forms) != 0 {
			t.Errorf("a round, %s: on=%v flag %q, %d writes, tasks %v", flag, w.on, w.flag, len(w.writes), w.forms)
		}

		w = newWorld()
		w.flag, w.late = flag, 100*time.Millisecond
		s = w.api(t)
		time.AfterFunc(20*time.Millisecond, func() { arrives(w) })
		if v, err := s.Set(ctx(), "vm", guest, false); err != nil || v.On || w.on || w.flag != "" {
			t.Errorf("a user's off, %s: %+v %v, on=%v flag %q", flag, v, err, w.on, w.flag)
		}
	}
	// Another "on" says nothing about the one before it: refused, it leaves
	// the mark; applied, the off after it waits all the same.
	w := newWorld()
	w.flag, w.late = models.HAFlagPending, time.Hour
	w.write = func(int, haapi.WriteRequest) error {
		return &haapi.Error{HTTPStatus: 409, Code: "moving", Message: "moving"}
	}
	if _, err := w.api(t).Set(ctx(), "vm", guest, true); err == nil || w.flag != models.HAFlagPending {
		t.Errorf("a refused on: %v, flag %q", err, w.flag)
	}
	w = newWorld()
	w.on, w.flag, w.late = true, models.HAFlagOn, 100*time.Millisecond
	s := w.api(t)
	time.AfterFunc(20*time.Millisecond, func() { arrives(w) })
	v, err := s.Set(ctx(), "vm", guest, false)
	time.Sleep(40 * time.Millisecond) // had the off not waited, the on comes now
	if err != nil || v.On || w.on || w.flag != "" {
		t.Errorf("an off after a second on: %+v %v, on=%v flag %q", v, err, w.on, w.flag)
	}
	// This process's own entry of unknown outcome is waited for as well.
	w = newWorld()
	w.write = func(int, haapi.WriteRequest) error { return haapi.ErrNoAnswer }
	s = w.api(t)
	s.lateFor = time.Hour
	if _, err := s.Set(ctx(), "vm", guest, true); err == nil {
		t.Fatal("on without an answer")
	}
	w.write = nil
	n := len(w.writes)
	w.released(t)
	s.Settle(context.Background())
	if w.flag != models.HAFlagPending || len(w.writes) != n {
		t.Fatalf("flag %q, %d writes", w.flag, len(w.writes)-n)
	}
	if lateFor < raftnet.PeerTimeout {
		t.Fatalf("lateFor is %s; the leader takes a request for %s after the connection", lateFor, raftnet.PeerTimeout)
	}
}
