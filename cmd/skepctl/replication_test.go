package main

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeReplication is skep-api's replication service in these tests.
type fakeReplication struct {
	mu       sync.Mutex
	sets     []models.ReplicationSetRequest
	discards []string
}

func (f *fakeReplication) Get(_ context.Context, kind, id string) (models.ReplicationView, error) {
	at := time.Now().Add(-90 * time.Second)
	return models.ReplicationView{GuestID: id, Setting: &models.ReplicationSetting{Target: "t-1", TargetName: "star", IntervalS: 900},
		Replica:   &models.TargetReplica{GuestID: id, State: models.ReplicaReady, Base: &models.ReplicaBase{Snapshot: "skep-repl-3"}, ReceivedAt: &at, MissingBridges: []string{}},
		RunTaskID: "task-9"}, nil
}

func (f *fakeReplication) Set(_ context.Context, kind, id string, req models.ReplicationSetRequest) (models.ReplicationSetResult, error) {
	f.mu.Lock()
	f.sets = append(f.sets, req)
	f.mu.Unlock()
	left := &models.ReplicaLeft{Target: "t-0", TargetName: "smith", Reason: "peer_unreachable",
		Message: "the replica on smith was not discarded (down): its copy stays until it is discarded on that node"}
	if req.Target == nil {
		return models.ReplicationSetResult{GuestID: id, Outcome: "applied", ReplicaLeft: left,
			ClearRefused: &models.ErrorBody{Code: "agent_unavailable", Message: "the agent did not answer"}}, nil
	}
	return models.ReplicationSetResult{GuestID: id, Outcome: "applied", TaskID: "task-1", ReplicaLeft: left,
		Setting: &models.ReplicationSetting{Target: "t-1", TargetName: *req.Target, IntervalS: *req.IntervalS}}, nil
}

func (f *fakeReplication) Run(_ context.Context, kind, id string) (models.Task, error) {
	return models.Task{}, models.ReplicationRefused(models.ReasonBusy, "a replication of this guest is going on here", nil)
}

func (f *fakeReplication) Authorize(context.Context, string, string) (string, string) { return "", "" }
func (f *fakeReplication) Replica(context.Context, string, string, string) (models.TargetReplica, error) {
	return models.TargetReplica{}, nil
}
func (f *fakeReplication) ServeReceive(http.ResponseWriter, *http.Request, string, string, string, string) {
}
func (f *fakeReplication) Discard(context.Context, string, string, string) (models.Task, bool, error) {
	return models.Task{}, true, nil
}
func (f *fakeReplication) ReplicationTarget(context.Context, string) (string, error)      { return "", nil }
func (f *fakeReplication) AskDiscard(context.Context, string, string) *models.ReplicaLeft { return nil }
func (f *fakeReplication) NodeReplicas(context.Context, map[string]string) (models.NodeReplicaList, error) {
	return models.NodeReplicaList{NodeID: "n-1", Items: []models.NodeReplica{{GuestID: leftOverID, Kind: "vm", Name: "db1",
		State: models.ReplicaReady, Base: "skep-repl-9", Bytes: 4096, MissingBridges: []string{"bridge7"}, OriginNode: "n-2",
		OriginName: "langrishe", Role: models.ReplicaRoleLeftOver}}}, nil
}
func (f *fakeReplication) DiscardLeftOver(_ context.Context, id string) (models.Task, models.Replica, error) {
	f.mu.Lock()
	f.discards = append(f.discards, id)
	f.mu.Unlock()
	return models.Task{ID: "task-d", Status: models.TaskPending}, models.Replica{GuestID: id}, nil
}

func (f *fakeReplication) taken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.discards)
}

const leftOverID = "dddddddd-1111-4222-8333-444444444444"

// D18 (step 9a-2b): the replication commands, through the public API.
func TestJailReplicationCommands(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	if _, _, err := skepctl(stateDir, nil, `{"name":"jail1","template_id":"`+fakeTemplateID+`"}`, "jail", "create", "-f", "-"); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := skepctl(stateDir, nil, "", "jail", "replication", "show", "jail1")
	if err != nil || !strings.Contains(out, "jail1 is copied to star (t-1) every 15m0s") || !strings.Contains(out, "replica: ready at skep-repl-3, received 1m3") ||
		!strings.Contains(out, "a copy is in progress: task task-9") {
		t.Fatalf("show: %v\n%s%s", err, out, errOut)
	}
	out, errOut, err = skepctl(stateDir, nil, "", "jail", "replication", "set", "jail1", "--target", "star", "--interval", "5m")
	leftLine := "replica left on smith (peer_unreachable): the replica on smith was not discarded (down): its copy stays until it is discarded on that node"
	if err != nil || !strings.Contains(out, "copied to star every 5m0s (applied)") || !strings.Contains(out, "the first copy is task task-1") ||
		!strings.Contains(out, leftLine) {
		t.Fatalf("set: %v\n%s%s", err, out, errOut)
	}
	// Review fixes G1 and G4: off prints the replica left and the clear
	// that was not submitted, each on its own line.
	out, errOut, err = skepctl(stateDir, nil, "", "jail", "replication", "off", "jail1")
	if err != nil || !strings.Contains(out, "jail1 is no longer replicated\n") || !strings.Contains(out, leftLine) ||
		!strings.Contains(out, "its replication snapshots were not cleared: agent_unavailable: the agent did not answer") ||
		strings.Contains(out, "did not start") {
		t.Fatalf("off: %v\n%s%s", err, out, errOut)
	}
	if _, _, err = skepctl(stateDir, nil, "", "jail", "replication", "run", "jail1"); err == nil || !strings.Contains(err.Error(), "replication_refused") && !strings.Contains(err.Error(), "going on here") {
		t.Fatalf("run refused: %v", err)
	}
	for _, args := range [][]string{
		{"jail", "replication", "set", "jail1"},
		{"jail", "replication", "set", "jail1", "--target", "star", "--interval", "30s"},
		{"jail", "replication", "pause", "jail1"},
	} {
		if _, _, err := skepctl(stateDir, nil, "", args...); err == nil {
			t.Fatalf("%v: no error", args)
		}
	}
}

// Review fix H2: show prints the waiting reason, then its message; the
// reason alone when there is no message.
func TestPrintScheduleWaitingMessage(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		sc   models.ReplicationSchedule
		want string
	}{
		{models.ReplicationSchedule{Waiting: "target_unusable", WaitingMessage: "node star cannot be reached now: connection refused; nothing was sent"},
			"next copy: waiting (target_unusable): node star cannot be reached now: connection refused; nothing was sent\n"},
		{models.ReplicationSchedule{Waiting: "busy"}, "next copy: waiting (busy)\n"},
	} {
		var b strings.Builder
		printSchedule(&b, models.ReplicationView{Schedule: &c.sc}, now)
		if b.String() != c.want {
			t.Errorf("printed %q, want %q", b.String(), c.want)
		}
	}
}
