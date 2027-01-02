package guestmover

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

const haGuest = "aaaaaaaa-1111-4222-8333-444444444444"

// scripted is an agent whose guest is stopped, whose starts end with the
// codes given ("" succeeds), and whose newest tasks are given.
type scripted struct {
	Agent
	ends   []string
	starts int
	list   []models.Task
	result map[string]any
	target models.TargetReplica
	// checking is called while the agent checks a move, when set.
	checking func()
	Relay
}

func (a *scripted) Guest(context.Context, string, string) (bool, string, error) {
	return true, stateStopped, nil
}

func (a *scripted) Start(context.Context, string, string) (models.Task, error) {
	a.starts++
	return models.Task{ID: fmt.Sprintf("s%d", a.starts)}, nil
}

func (a *scripted) Task(_ context.Context, id string) (models.TaskDetail, error) {
	d := models.TaskDetail{Task: models.Task{ID: id, Status: models.TaskSucceeded}}
	d.Result = a.result
	if strings.HasPrefix(id, "s") {
		if c := a.ends[a.starts-1]; c != "" {
			d.Status, d.Error = models.TaskFailed, &models.TaskError{Code: c, Message: c}
		}
	}
	return d, nil
}

func (a *scripted) Tasks(context.Context, models.TaskListOptions) (models.TaskList, error) {
	return models.TaskList{Items: a.list}, nil
}

func (a *scripted) CheckMove(context.Context, models.GuestMoveRequest) (models.MoveCheck, error) {
	if a.checking != nil {
		a.checking()
	}
	return models.MoveCheck{}, nil
}
func (a *scripted) Peers(string, string) (bool, error) { return false, nil }
func (a *scripted) ActivationCheck(context.Context, string, string, string) (models.MoveCheck, error) {
	return models.MoveCheck{}, nil
}
func (a *scripted) TargetReplica(context.Context, string, string) (models.TargetReplica, error) {
	return a.target, nil
}

func (a *scripted) Read(context.Context, uint64, time.Duration) (haapi.Answer, error) {
	return haapi.Answer{ClusterID: "c", NodeID: "me", FeatureLevel: 2, Current: true, Index: 5, Guests: []haapi.Guest{{ID: haGuest, Kind: "vm", Owner: "me",
		Replication: &clusterstate.Replication{Target: "star"}, HA: &clusterstate.HASetting{On: true},
		ReplicaReady: []clusterstate.ReplicaReady{{Target: "star", Ready: true, Base: "b"}}}}}, nil
}

func (a *scripted) Write(context.Context, haapi.WriteRequest) (haapi.WriteResult, error) {
	return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 409, Code: "stop_here", Message: "x"}
}

func scriptedMover(a *scripted) *Mover {
	return New(Options{HA: a, Agent: a, Relay: a, RetryEvery: time.Millisecond, StallAfter: time.Second, Poll: time.Millisecond})
}

// D9: a start whose task fails for want of a lease, or of a confirmed state,
// is asked again and says why; another code of a failed task is the end.
func TestStartWaitsForTheLease(t *testing.T) {
	a := &scripted{ends: []string{models.CodeHANoLease, models.CodeClusterStateUnknown, ""}}
	m := scriptedMover(a)
	defer m.Stop()
	var said []string
	if err := m.startGuest(context.Background(), "vm", haGuest, func(s string) { said = append(said, s) }); err != nil || a.starts != 3 {
		t.Fatalf("%v after %d starts", err, a.starts)
	}
	if len(said) != 2 || !strings.Contains(said[0], "waiting for this node's lease") || !strings.Contains(said[1], waitingForCluster) {
		t.Fatalf("said %q", said)
	}
	for _, c := range []string{models.CodeHANotOwner, models.CodeGuestElsewhere, "task_failed"} {
		a := &scripted{ends: []string{c}}
		m := scriptedMover(a)
		if err := m.startGuest(context.Background(), "vm", haGuest, func(string) {}); err == nil || a.starts != 1 {
			t.Errorf("%s: %v after %d starts", c, err, a.starts)
		}
		m.Stop()
	}
	if why, _, ok := passing(&models.Error{Code: models.CodeHANoLease}); !ok || why != waitingForLease {
		t.Errorf("a refused submit: %q %v", why, ok)
	}
}

// D17, R3: a start owed after an abort is not lost behind a change of HA;
// any other task on the guest still ends it.
func TestOwedPassesOverHA(t *testing.T) {
	task := func(typ string) models.Task {
		return models.Task{ID: typ, Type: typ, Status: models.TaskSucceeded, ResourceType: "vm", ResourceID: haGuest}
	}
	for _, c := range []struct {
		newer []string
		want  bool
	}{
		{nil, true}, {[]string{models.TaskGuestHASet}, true}, {[]string{models.TaskGuestHAClear, models.TaskGuestHASet}, true}, {[]string{models.TaskVMStop}, false},
	} {
		a := &scripted{result: map[string]any{"move_id": "m1", "changed": true, "start_due": true}}
		for _, n := range c.newer {
			a.list = append(a.list, task(n))
		}
		a.list = append(a.list, task(models.TaskGuestLeaveCancel))
		m := scriptedMover(a)
		if due, _, err := m.owed(context.Background(), "vm", haGuest, "m1", false); err != nil || due != c.want {
			t.Errorf("%v: due %v, %v", c.newer, due, err)
		}
		m.Stop()
	}
	// Nor behind a start that failed only for want of a lease.
	for code, want := range map[string]bool{models.CodeHANoLease: true, models.CodeClusterStateUnknown: true, "vm_start_failed": false} {
		failed := task(models.TaskVMStart)
		failed.Status, failed.Error = models.TaskFailed, &models.TaskError{Code: code}
		a := &scripted{result: map[string]any{"move_id": "m1", "changed": true, "start_due": true}, list: []models.Task{failed, task(models.TaskGuestLeaveCancel)}}
		m := scriptedMover(a)
		if due, _, err := m.owed(context.Background(), "vm", haGuest, "m1", false); err != nil || due != want {
			t.Errorf("a start that failed with %s: due %v, %v", code, due, err)
		}
		m.Stop()
	}
}

// D17: an HA guest moves only to a node whose agent accepts HA.
func TestMoveOfAnHAGuestNeedsTheTargetsException(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		a := &scripted{target: models.TargetReplica{State: models.ReplicaReady, HAAllowed: allowed}}
		m := scriptedMover(a)
		_, err := m.Start(context.Background(), "vm", haGuest, models.MoveRequest{To: "star"})
		reason := ""
		if me, ok := err.(*models.Error); ok {
			reason, _ = me.Details["reason"].(string)
		}
		// With the exception the start goes on to the next check.
		if want := map[bool]string{true: models.ReasonFullCopyNeeded, false: models.ReasonNoWatchdog}[allowed]; reason != want {
			t.Errorf("allowed %v: %v", allowed, err)
		}
		m.Stop()
	}
}

// F2 of step 9c-1b1's fixes: a move that has no step yet has stood since it
// took its place, not since the year 1.
func TestHealthAtTheStartOfAMove(t *testing.T) {
	a := &scripted{target: models.TargetReplica{State: models.ReplicaReady, HAAllowed: true}}
	m := scriptedMover(a)
	defer m.Stop()
	var mu sync.Mutex
	now := time.Unix(1900000000, 0)
	m.o.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	asked := 0
	a.checking = func() {
		asked++
		if p := m.Health(context.Background()); p != "" {
			t.Errorf("at the start: %q", p)
		}
		mu.Lock()
		now = now.Add(m.o.StallAfter)
		mu.Unlock()
		if p := m.Health(context.Background()); !strings.Contains(p, haGuest) || !strings.Contains(p, "its first checks since 2030-03-17T17:46:40Z") {
			t.Errorf("after it has stood for long: %q", p)
		}
	}
	_, _ = m.Start(context.Background(), "vm", haGuest, models.MoveRequest{To: "star"})
	if asked != 1 {
		t.Fatalf("asked %d times", asked)
	}
}
