package api

import (
	"context"
	"errors"
	"fmt"
	"github.com/greenbeanorg/skep/internal/agentproto"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/internal/auth"

	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeRepl is a replication service that records its calls.
type fakeRepl struct {
	mu    sync.Mutex
	calls []string
	// authorize is Authorize's reason; "" allows.
	authorize string
	err       error
	// Review fix G1: Discard's answer, the delete's read of the target
	// and AskDiscard's answer; agentCalls, when set, counts the agent's
	// calls so that the order of the ask can be checked.
	none       bool
	target     string
	targetErr  error
	left       *models.ReplicaLeft
	agentCalls func() int
	// callers are the replica routes' calls with their callers.
	callers []replCall
}

type replCall struct {
	op     string
	caller agentproto.Caller
}

func (f *fakeRepl) recCaller(ctx context.Context, op string) {
	c, _ := agentproto.CallerFrom(ctx)
	f.mu.Lock()
	f.callers = append(f.callers, replCall{op, c})
	f.mu.Unlock()
}

func (f *fakeRepl) takeCallers() []replCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.callers
	f.callers = nil
	return c
}

func (f *fakeRepl) rec(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeRepl) Get(_ context.Context, kind, id string) (models.ReplicationView, error) {
	f.rec("Get " + kind)
	return models.ReplicationView{GuestID: id}, f.err
}

func (f *fakeRepl) Set(_ context.Context, kind, id string, req models.ReplicationSetRequest) (models.ReplicationSetResult, error) {
	f.rec("Set " + kind)
	return models.ReplicationSetResult{GuestID: id, Outcome: "applied"}, f.err
}

func (f *fakeRepl) Run(_ context.Context, kind, id string) (models.Task, error) {
	f.rec("Run " + kind)
	return models.Task{ID: "t-1", Status: models.TaskPending}, f.err
}

func (f *fakeRepl) Authorize(_ context.Context, origin, id string) (string, string) {
	f.rec("Authorize " + origin)
	return f.authorize, "refused: " + f.authorize
}

func (f *fakeRepl) Replica(_ context.Context, origin, envelope, id string) (models.TargetReplica, error) {
	f.rec("Replica " + origin)
	return models.TargetReplica{GuestID: id, State: "none", MissingBridges: []string{}}, f.err
}

func (f *fakeRepl) ServeReceive(w http.ResponseWriter, r *http.Request, origin, pin, envelope, id string) {
	f.rec("ServeReceive " + origin)
	httpkit.WriteJSON(w, r, http.StatusOK, map[string]string{"ok": "yes"})
}

func (f *fakeRepl) Discard(_ context.Context, origin, envelope, id string) (models.Task, bool, error) {
	f.rec("Discard " + origin)
	if f.none {
		return models.Task{}, true, f.err
	}
	return models.Task{ID: "discard-1", Status: models.TaskPending}, false, f.err
}

func (f *fakeRepl) ReplicationTarget(_ context.Context, id string) (string, error) {
	f.rec(fmt.Sprintf("ReplicationTarget %s after %d agent calls", id, f.count()))
	return f.target, f.targetErr
}

func (f *fakeRepl) AskDiscard(_ context.Context, target, id string) *models.ReplicaLeft {
	f.rec(fmt.Sprintf("AskDiscard %s %s after %d agent calls", target, id, f.count()))
	return f.left
}

func (f *fakeRepl) NodeReplicas(ctx context.Context, names map[string]string) (models.NodeReplicaList, error) {
	f.rec("NodeReplicas")
	f.recCaller(ctx, "NodeReplicas")
	return models.NodeReplicaList{Items: []models.NodeReplica{}}, f.err
}
func (f *fakeRepl) DiscardLeftOver(ctx context.Context, id string) (models.Task, models.Replica, error) {
	f.rec("DiscardLeftOver " + id)
	f.recCaller(ctx, "DiscardLeftOver")
	if f.err != nil {
		return models.Task{}, models.Replica{}, f.err
	}
	return models.Task{ID: "discard-1"}, models.Replica{GuestID: id, Kind: "container", OriginNode: "n-1", Bytes: 7}, nil
}
func (f *fakeRepl) count() int {
	if f.agentCalls == nil {
		return -1
	}
	return f.agentCalls()
}

func (f *fakeRepl) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func (f *fakeRepl) setAuthorize(reason string) {
	f.mu.Lock()
	f.authorize = reason
	f.mu.Unlock()
}

// refusingDeletes is an agent that refuses every delete.
type refusingDeletes struct{ *recAgent }

func (a refusingDeletes) DeleteVM(ctx context.Context, id string) (models.Task, error) {
	a.rec(ctx, "DeleteVM", id)
	return models.Task{}, &models.Error{Code: models.CodeResourceBusy, Message: "the virtual machine is running"}
}

func (a refusingDeletes) DeleteContainer(ctx context.Context, id string) (models.Task, error) {
	a.rec(ctx, "DeleteContainer", id)
	return models.Task{}, &models.Error{Code: models.CodeResourceBusy, Message: "the jail is running"}
}

// V3 (review fix G1 c, d): a delete of a guest with a replication setting
// reads its target before the delete is submitted and asks it to discard
// once the agent has accepted the delete; a target that could not be asked
// is named in the delete's access audit (replica_left), the delete goes on;
// a delete the agent refuses asks nobody.
func TestDeleteAsksTheTargetToDiscard(t *testing.T) {
	e := shared(t)
	for i, kind := range []string{"vm", "container"} {
		for j, c := range []struct {
			name      string
			target    string
			targetErr error
			left      *models.ReplicaLeft
			refuse    bool
			code      int
			asks      bool
			audit     string // a LIKE pattern of the delete's details
		}{
			{"taken", "T-star", nil, nil, false, 202, true, "%\"task_id\"%"},
			{"left", "T-star", nil, &models.ReplicaLeft{Target: "T-star", TargetName: "star", Reason: models.CodeNodeUnreachable,
				Message: "its copy stays until it is discarded on that node"}, false, 202, true, "%\"replica_left\":{%\"target_name\":\"star\"%"},
			{"no setting", "", nil, nil, false, 202, false, "%\"task_id\"%"},
			{"setting unread", "", errors.New("skep-cluster did not answer"), nil, false, 202, false, "%\"replication_unread\"%"},
			{"refused by the agent", "T-star", nil, nil, true, 409, false, "%\"error_code\":\"resource_busy\"%"},
		} {
			id := fmt.Sprintf("eeeeeeee-0000-4000-8000-%012d", i*10+j)
			agent := newRecAgent(fwSelf)
			var backend Backend = agent
			if c.refuse {
				backend = refusingDeletes{agent}
			}
			repl := &fakeRepl{target: c.target, targetErr: c.targetErr, left: c.left}
			repl.agentCalls = func() int { agent.mu.Lock(); defer agent.mu.Unlock(); return len(agent.got) }
			h := NewHandler(Options{Backend: backend, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access,
				Logger: quietLog(), Replication: repl})
			path := Prefix + "/vms/" + id
			action := models.TaskVMDelete
			if kind == "container" {
				path, action = Prefix+"/containers/"+id, models.TaskContainerDelete
			}
			rec := e.serve(h, request{method: http.MethodDelete, path: path, role: auth.RoleAdmin})
			if rec.Code != c.code {
				t.Fatalf("%s, %s: %d %s", kind, c.name, rec.Code, rec.Body)
			}
			want := []string{"ReplicationTarget " + id + " after 0 agent calls"}
			if c.asks {
				want = append(want, "AskDiscard T-star "+id+" after 1 agent calls")
			}
			if got := repl.take(); !slices.Equal(got, want) {
				t.Fatalf("%s, %s: calls %v, want %v", kind, c.name, got, want)
			}
			if e.auditCount(t, "resource_id = ? AND action = ? AND details LIKE ?", id, action, c.audit) != 1 {
				t.Fatalf("%s, %s: the delete's audit entry has no %s", kind, c.name, c.audit)
			}
		}
	}
}
