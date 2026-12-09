package replrelay

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/coder/websocket"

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
	s.agent.take()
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
