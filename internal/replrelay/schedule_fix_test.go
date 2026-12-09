package replrelay

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Review fix H1 (R1): a guest whose setting this skep-api sees for the
// first time, with no finished run and none going, is not due in that same
// pass: its first scheduled copy waits FirstAfter, so that the request
// that set replication starts the first copy and answers with its task.
func TestScheduleFirstCopyWaits(t *testing.T) {
	s := newSchedRig(t, 60, true)
	s.at(0)
	s.want("the pass that first sees the setting starts nothing")
	s.at(14)
	s.want("not before 15 s")
	s.at(15)
	s.want("15 s after the setting was first seen", "a@15 skep:replication")
	s.finish(guestA, 16, models.TaskSucceeded, "")
}

// H1 (R1): the scheduler's pass that sees a new setting before the user's
// request goes on does not take the guest's slot: the user's run (what Set
// calls once awaitSetting has seen the setting) starts, as the user.
func TestFirstCopyIsTheUsers(t *testing.T) {
	s := newSchedRig(t, 60, false)
	s.agent.dial = func(context.Context) (*websocket.Conn, error) { return nil, errors.New("no stream in this test") }
	s.at(0)
	s.at(1)
	s.agent.mu.Lock()
	s.agent.calls, s.agent.callers = nil, nil
	s.agent.mu.Unlock()
	task, err := s.svc.Run(asUser(context.Background()), "container", guestA)
	s.drained()
	if err != nil || task.ID == "" {
		t.Fatalf("the user's first copy: %+v %v", task, err)
	}
	s.agent.mu.Lock()
	var actors []string
	for i, op := range s.agent.calls {
		if op == "Replicate" {
			actors = append(actors, s.agent.callers[i].ActorName)
		}
	}
	s.agent.mu.Unlock()
	if len(actors) != 1 || actors[0] != "andy" {
		t.Fatalf("Replicate callers %v, want [andy]", actors)
	}
}

// drained waits until no run holds a slot here: a real run's relay gives
// its slot back itself once its stream fails.
func (s *schedRig) drained() {
	s.t.Helper()
	for range 500 {
		s.svc.mu.Lock()
		n := len(s.svc.runs)
		s.svc.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	s.t.Fatal("a run still holds its slot")
}

// V1 (H1): a guest that had a finished run before this skep-api started is
// due by D4, not FirstAfter late: its last run started 70 s before the
// first pass, with an interval of 60 s, so it is due in that first pass.
func TestScheduleAfterRestartNotLate(t *testing.T) {
	s := newSchedRig(t, 60, true)
	s.accepted(-70)
	s.at(0)
	s.want("due by D4 in the first pass", "a@0 skep:replication")
	s.finish(guestA, 1, models.TaskSucceeded, "")
}

// logBuf is a log handler's buffer the tests read.
type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *logBuf) lines(sub string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, ln := range strings.Split(l.b.String(), "\n") {
		if strings.Contains(ln, sub) {
			out = append(out, ln)
		}
	}
	return out
}

func (s *schedRig) logTo() *logBuf {
	l := &logBuf{}
	s.svc.log = slog.New(slog.NewTextHandler(l, nil))
	return l
}

// view is GET …/replication's schedule of guestA at t0 + sec.
func (s *schedRig) view(sec int) *models.ReplicationSchedule {
	s.t.Helper()
	s.clk.set(t0.Add(time.Duration(sec) * time.Second))
	v, err := s.svc.Get(asUser(context.Background()), "container", guestA)
	if err != nil || v.Schedule == nil {
		s.t.Fatalf("view: %+v %v", v, err)
	}
	return v.Schedule
}

// V2 (H2): a waiting guest's message is in the view and in the one log
// line written when the reason changes; it is empty again once a copy
// starts.
func TestScheduleWaitingMessage(t *testing.T) {
	s := newSchedRig(t, 60, false)
	s.agent.dial = func(context.Context) (*websocket.Conn, error) { return nil, errors.New("no stream in this test") }
	logs := s.logTo()
	s.accepted(-60)
	down := true
	s.nodes.forward = func(forward.NodeRequest) forward.Result {
		if down {
			return forward.Result{Err: forward.Unreachable(peer(star, "star"), "connection refused")}
		}
		return answer(200, models.TargetReplica{GuestID: guestA, State: StateNone, MissingBridges: []string{}})
	}
	s.at(0)
	s.at(15)
	sc := s.view(16)
	if sc.Waiting != WaitTargetUnusable || !strings.Contains(sc.WaitingMessage, "star cannot be reached") {
		t.Fatalf("waiting %q, message %q", sc.Waiting, sc.WaitingMessage)
	}
	l := logs.lines("a due copy waits")
	if len(l) != 1 || !strings.Contains(l[0], "reason=target_unusable") || !strings.Contains(l[0], "star cannot be reached") {
		t.Fatalf("log lines %q", l)
	}
	down = false
	s.at(30)
	s.drained()
	if sc := s.view(31); sc.Waiting != "" || sc.WaitingMessage != "" {
		t.Fatalf("after the copy started: waiting %q, message %q", sc.Waiting, sc.WaitingMessage)
	}
	if l := logs.lines("no longer waits"); len(l) != 1 {
		t.Fatalf("log lines %q", l)
	}

	// A pass that does nothing (D2) says why in words too.
	q := newSchedRig(t, 60, false)
	q.setQuorum(false)
	q.at(0)
	if sc := q.view(1); sc.Waiting != WaitNoQuorum || sc.WaitingMessage != "this node has no quorum" {
		t.Fatalf("no quorum here: %q %q", sc.Waiting, sc.WaitingMessage)
	}
}

// V3 (H3): the target's no_quorum and not_current wait target_unusable
// with the target's own text and count no failure, looked at again every
// 15 s; not_target still fails.
func TestScheduleTargetWaits(t *testing.T) {
	for _, c := range []struct {
		name   string
		res    forward.Result
		wait   string
		fails  int
		inText string
	}{
		{"no quorum", answer(503, models.ErrorResponse{Error: models.ErrorBody{Code: auth.CodeNoQuorum,
			Message: "this node has no quorum; nothing was done", Details: map[string]any{"outcome": auth.OutcomeNotWritten}}}),
			WaitTargetUnusable, 0, "no quorum"},
		{"not current", answer(403, models.ErrorResponse{Error: models.ErrorBody{Code: auth.CodeForbidden,
			Message: "this node's copy of the cluster state is not current", Details: map[string]any{"reason": ReasonNotCurrent}}}),
			WaitTargetUnusable, 0, "not current"},
		{"not target", answer(403, models.ErrorResponse{Error: models.ErrorBody{Code: auth.CodeForbidden,
			Message: "this node is not the guest's replication target", Details: map[string]any{"reason": ReasonNotTarget}}}),
			"", 1, ""},
	} {
		s := newSchedRig(t, 60, false)
		s.accepted(-60)
		s.nodes.forward = func(forward.NodeRequest) forward.Result { return c.res }
		why, fails, tried, submitted := s.waits(0)
		if why != c.wait || fails != c.fails || !tried || submitted {
			t.Errorf("%s: waiting %q, failures %d, tried %v, submitted %v", c.name, why, fails, tried, submitted)
			continue
		}
		if c.wait == "" {
			continue
		}
		if sc := s.view(1); !strings.Contains(sc.WaitingMessage, "the target refused") || !strings.Contains(sc.WaitingMessage, c.inText) {
			t.Errorf("%s: message %q", c.name, sc.WaitingMessage)
		}
		if _, _, tried, _ := s.waits(14); tried {
			t.Errorf("%s: tried again before 15 s", c.name)
		}
		if why, fails, tried, _ := s.waits(15); why != c.wait || fails != 0 || !tried {
			t.Errorf("%s: at 15 s: %q, failures %d, tried %v", c.name, why, fails, tried)
		}
	}
}

// V4 (H4): a scheduled run's request to the target and a scheduled clear
// each carry a well-formed request ID and the skep:replication caller; the
// fakes refuse what the node envelope and the agent refuse.
func TestScheduledCallsCarryRequestID(t *testing.T) {
	s := newSchedRig(t, 60, false)
	s.agent.dial = func(context.Context) (*websocket.Conn, error) { return nil, errors.New("no stream in this test") }
	s.accepted(-60)
	s.at(0)
	s.drained()
	s.nodes.mu.Lock()
	sent := slices.Clone(s.nodes.sent)
	s.nodes.mu.Unlock()
	if len(sent) != 1 || !httpkit.ValidRequestID(sent[0].RequestID) {
		t.Fatalf("the request to the target: %+v", sent)
	}
	rep := s.agent.callerOf("Replicate")
	if len(rep) != 1 || rep[0].ActorID != haapi.ActorReplication || rep[0].RequestID != sent[0].RequestID || rep[0].Validate() != nil {
		t.Fatalf("the scheduled run's caller: %+v", rep)
	}

	c := newSchedRig(t, 60, true)
	c.ha.ans.Guests[0].Replication = nil
	c.svc.RememberClear("container", guestA)
	c.at(61)
	clr := c.agent.callerOf("ClearReplication")
	if len(clr) != 1 || clr[0].ActorID != haapi.ActorReplication || !httpkit.ValidRequestID(clr[0].RequestID) || clr[0].Validate() != nil {
		t.Fatalf("the scheduled clear's caller: %+v", clr)
	}
	if _, ok := c.svc.clears[guestA]; ok {
		t.Fatal("the clear was refused")
	}
}
