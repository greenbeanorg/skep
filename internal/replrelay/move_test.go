package replrelay

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/pkg/models"
)

// D31 (amendment 9): when skep-cluster does not answer, a run's check
// answers no_quorum (503), not an internal error. Written before the fix.
func TestCheckWithoutSkepCluster(t *testing.T) {
	r := newRig(t, smith, smith, lang)
	r.ha.err = errors.New("dial unix /var/run/skep/cluster.sock: connect: connection refused")
	_, err := r.svc.Run(context.Background(), "container", guestA)
	var me *models.Error
	if !errors.As(err, &me) || me.Code != auth.CodeNoQuorum {
		t.Fatalf("err = %v, want %s", err, auth.CodeNoQuorum)
	}
}

const moveID = "e1f2a3b4-0000-4000-8000-0000000000a1"

func moving(r *rig, from, to string) {
	r.ha.set(func(a *haapi.Answer) {
		a.Guests[0].Moving = &clusterstate.Moving{MoveID: moveID, From: from, To: to, WasRunning: true, Index: 5}
	})
}

// D28: while the guest moves a user's run, a scheduled run and a change of
// the setting are refused moving; the scheduler waits, counting no failure.
func TestNoCopyWhileMoving(t *testing.T) {
	ctx := asUser(context.Background())
	r := ownerRig(t)
	moving(r, smith, star)
	if _, err := r.svc.Run(ctx, "container", guestA); reasonOf(err) != models.ReasonMoving {
		t.Fatalf("run: %v", err)
	}
	target := "star"
	if _, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{Target: &target}); reasonOf(err) != models.ReasonMoving {
		t.Fatalf("set: %v", err)
	}
	if out, why := classify(refused(models.ReasonMoving, "x")); out != outWait60 || why != models.ReasonMoving {
		t.Fatalf("classify moving: %d %s", out, why)
	}
	if out, why := classify(models.MoveBusy("container", guestA, models.MoveLeaving, moveID)); out != outWait60 || why != models.ReasonMoving {
		t.Fatalf("classify the gate: %d %s", out, why)
	}
	if out, why := classify(refused(models.ReasonConverting, "x")); out != outWait60 || why != models.ReasonConverting {
		t.Fatalf("classify converting: %d %s", out, why)
	}
	if calls := r.agent.take(); slices.Contains(calls, "Replicate") {
		t.Fatalf("submitted a copy: %v", calls)
	}
}

// D28: a target that answers converting gets no copy at all, and above
// all no full copy.
func TestNoFullCopyOntoConverting(t *testing.T) {
	ctx := asUser(context.Background())
	r := ownerRig(t)
	r.nodes.forward = func(forward.NodeRequest) forward.Result {
		return answer(200, models.TargetReplica{GuestID: guestA, State: models.ReplicaConverting, MissingBridges: []string{}})
	}
	if _, err := r.svc.Run(ctx, "container", guestA); reasonOf(err) != models.ReasonConverting {
		t.Fatalf("run: %v", err)
	}
	if calls := r.agent.take(); slices.Contains(calls, "Replicate") {
		t.Fatalf("submitted a copy: %v", calls)
	}
}

// D23 steps 4 and 6: the move's copy carries the move ID and must be an
// increment; another move ID or no ready replica is refused.
func TestMoveCopy(t *testing.T) {
	ctx := asUser(context.Background())
	r := ownerRig(t)
	moving(r, smith, star)
	if _, err := r.svc.RunMove(ctx, "container", guestA, moveID, true); reasonOf(err) != models.ReasonFullCopyNeeded {
		t.Fatalf("onto no replica: %v", err)
	}
	if _, err := r.svc.RunMove(ctx, "container", guestA, "e1f2a3b4-0000-4000-8000-0000000000a2", false); reasonOf(err) != models.ReasonMoving {
		t.Fatalf("another move: %v", err)
	}
	base := &models.ReplicaBase{Snapshot: "skep-repl-4", GUIDs: map[string]string{"": "1"}}
	r.nodes.forward = func(forward.NodeRequest) forward.Result {
		return answer(200, models.TargetReplica{GuestID: guestA, State: models.ReplicaReady, Base: base, MissingBridges: []string{}})
	}
	r.agent.status = models.TaskSucceeded
	r.agent.dial = func(context.Context) (*websocket.Conn, error) { return nil, errors.New("no stream in this test") }
	if _, err := r.svc.RunMove(ctx, "container", guestA, moveID, true); err != nil {
		t.Fatal(err)
	}
	r.agent.mu.Lock()
	req := r.agent.lastReq
	r.agent.mu.Unlock()
	if req.MoveID != moveID || !req.LastCopy || req.Base == nil || req.Base.Snapshot != "skep-repl-4" {
		t.Fatalf("request %+v", req)
	}
}
