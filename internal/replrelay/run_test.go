package replrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/pkg/models"
)

func answer(status int, v any) forward.Result {
	b, _ := json.Marshal(v)
	return forward.Result{Status: status, Body: b}
}

// ownerRig is smith owning guestA, replicated to star.
func ownerRig(t *testing.T) *rig {
	r := newRig(t, smith, smith, star)
	r.nodes.forward = func(forward.NodeRequest) forward.Result {
		return answer(200, models.TargetReplica{GuestID: guestA, State: StateNone, MissingBridges: []string{}})
	}
	return r
}

func reasonOf(err error) string {
	var me *models.Error
	if errors.As(err, &me) {
		if r, ok := me.Details["reason"].(string); ok {
			return r
		}
		return me.Code
	}
	return ""
}

// V8 (step 9a-2b, D11): each refusal before anything changes, and a
// refused run submits no task.
func TestRunRefusals(t *testing.T) {
	ctx := asUser(context.Background())
	for _, c := range []struct {
		name string
		set  func(r *rig)
		want string
	}{
		{"level", func(r *rig) { r.ha.set(func(a *haapi.Answer) { a.FeatureLevel = 1 }) }, models.ReasonLevel},
		{"not configured", func(r *rig) { r.ha.set(func(a *haapi.Answer) { a.Guests[0].Replication = nil }) }, models.ReasonNotConfigured},
		{"not owner", func(r *rig) { r.ha.set(func(a *haapi.Answer) { a.Guests[0].Owner = lang }) }, models.ReasonNotOwner},
		{"another kind", func(r *rig) { r.ha.set(func(a *haapi.Answer) { a.Guests[0].Kind = "vm" }) }, models.ReasonNotOwner},
		{"no quorum", func(r *rig) { r.setQuorum(false) }, auth.CodeNoQuorum},
		{"maintenance here", func(r *rig) { r.nodes.ans.Peers[0].Maintenance = true }, models.ReasonMaintenance},
		{"maintenance there", func(r *rig) { r.nodes.ans.Peers[2].Maintenance = true }, models.ReasonMaintenance},
		{"target without a key", func(r *rig) { r.nodes.ans.Peers[2].APIPin = "" }, models.ReasonTargetUnusable},
		{"stale peer list", func(r *rig) { r.nodes.fresh = false }, models.ReasonTargetUnusable},
		{"target's clock", func(r *rig) { r.nodes.ans.Peers[2].Clock.Known, r.nodes.ans.Peers[2].Clock.OffsetMillis = true, 60000 }, models.ReasonTargetUnusable},
		{"the target refuses", func(r *rig) {
			r.nodes.forward = func(forward.NodeRequest) forward.Result {
				return answer(403, models.ErrorResponse{Error: models.ErrorBody{Code: auth.CodeForbidden, Message: "no",
					Details: map[string]any{"reason": ReasonNotTarget}}})
			}
		}, ReasonNotTarget},
		{"the agent refuses", func(r *rig) {
			r.agent.err = models.ReplicationRefused(models.ReasonEncrypted, "encrypted", nil)
		}, models.ReasonEncrypted},
	} {
		r := ownerRig(t)
		c.set(r)
		_, err := r.svc.Run(ctx, "container", guestA)
		if got := reasonOf(err); got != c.want {
			t.Fatalf("%s: %v", c.name, err)
		}
		if calls := r.agent.take(); c.name != "the agent refuses" && slices.Contains(calls, "Replicate") {
			t.Fatalf("%s: a task was submitted", c.name)
		}
		if r.svc.Running(guestA) != "" {
			t.Fatalf("%s: the slot was kept", c.name)
		}
	}
}

// D11, D12: a run asks the target for its base, submits guest.replicate
// with it as the requesting user, relays the stream and holds the guest's
// slot until the task ends; a second run meanwhile is busy.
func TestRunRelaysUntilTheTaskEnds(t *testing.T) {
	r := ownerRig(t)
	base := &models.ReplicaBase{Snapshot: "skep-repl-4", GUIDs: map[string]string{"": "11"}}
	r.nodes.forward = func(forward.NodeRequest) forward.Result {
		return answer(200, models.TargetReplica{GuestID: guestA, State: models.ReplicaReady, Base: base, MissingBridges: []string{}})
	}
	agentURL := wsServer(t, func(c *websocket.Conn) {
		_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"header"}`))
		_, _, _ = c.Read(context.Background())
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	nodeGot := make(chan []byte, 4)
	nodeURL := wsServer(t, func(c *websocket.Conn) {
		_, data, err := c.Read(context.Background())
		if err == nil {
			nodeGot <- data
			_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"verdict"}`))
		}
		_, _, _ = c.Read(context.Background())
	})
	r.agent.dial = func(ctx context.Context) (*websocket.Conn, error) { return dial(ctx, agentURL) }
	r.nodes.open = func(ctx context.Context, req forward.NodeRequest) (*websocket.Conn, forward.Result) {
		c, err := dial(ctx, nodeURL)
		if err != nil {
			return nil, forward.Result{Err: forward.Unreachable(peer(star, "star"), err.Error())}
		}
		return c, forward.Result{Status: http.StatusSwitchingProtocols}
	}
	ctx := asUser(context.Background())
	task, err := r.svc.Run(ctx, "container", guestA)
	if err != nil || task.ID != "task-1" {
		t.Fatalf("run: %+v %v", task, err)
	}
	r.agent.mu.Lock()
	req, caller := r.agent.lastReq, r.agent.callers[0]
	r.agent.mu.Unlock()
	if req.Base == nil || !req.Base.Same(*base) || req.GuestID != guestA || caller.ActorName != "andy" {
		t.Fatalf("the submitted request: %+v by %+v", req, caller)
	}
	if _, err := r.svc.Run(ctx, "container", guestA); reasonOf(err) != models.ReasonBusy {
		t.Fatalf("a second run: %v", err)
	}
	select {
	case got := <-nodeGot:
		if string(got) != `{"type":"header"}` {
			t.Fatalf("the target got %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing reached the target")
	}
	r.nodes.mu.Lock()
	sent := slices.Clone(r.nodes.sent)
	r.nodes.mu.Unlock()
	if len(sent) != 2 || sent[0].URI != forward.NodePrefix+"replicas/"+guestA || sent[1].URI != forward.NodePrefix+"replicas/"+guestA+"/receive" {
		t.Fatalf("node requests: %+v", sent)
	}
	if r.svc.Running(guestA) != "task-1" {
		t.Fatal("the slot was released before the task ended")
	}
	r.agent.mu.Lock()
	r.agent.status = models.TaskSucceeded
	r.agent.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for r.svc.Running(guestA) != "" {
		if time.Now().After(deadline) {
			t.Fatal("the slot was kept after the task ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// D11: a target whose receive cannot be opened cancels the task.
func TestRunCancelsWhenTheTargetRefusesTheStream(t *testing.T) {
	r := ownerRig(t)
	agentURL := wsServer(t, func(c *websocket.Conn) { _, _, _ = c.Read(context.Background()) })
	r.agent.dial = func(ctx context.Context) (*websocket.Conn, error) { return dial(ctx, agentURL) }
	r.nodes.open = func(context.Context, forward.NodeRequest) (*websocket.Conn, forward.Result) {
		return nil, answer(409, models.ErrorResponse{Error: models.ErrorBody{Code: models.CodeReplicationRefused, Message: "busy",
			Details: map[string]any{"reason": models.ReasonBusy}}})
	}
	if _, err := r.svc.Run(asUser(context.Background()), "container", guestA); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(r.agent.take(), "CancelTask") {
		if time.Now().After(deadline) {
			t.Fatal("the task was not cancelled")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// V6, V7 (step 9a-2b, D13, D14) and V1 of the review run (review fix G1):
// every row of Upkeep's table. The upkeep never discards: a replica held
// for a guest that is not replicated here (another target, off, or the
// guest gone from the inventory) is a left-over replica, logged once.
func TestUpkeepTable(t *testing.T) {
	ctx := context.Background()
	ready := func(base string, bridges ...string) models.Replica {
		return models.Replica{GuestID: guestA, State: models.ReplicaReady, Base: &models.ReplicaBase{Snapshot: base}, MissingBridges: bridges}
	}
	said := func(ok bool, base string, bridges ...string) []clusterstate.ReplicaReady {
		return []clusterstate.ReplicaReady{{Target: star, Ready: ok, Base: base, MissingBridges: bridges}}
	}
	for _, c := range []struct {
		name   string
		said   []clusterstate.ReplicaReady
		target string
		owner  string
		gone   bool // the guest is not in the answer at all
		held   []models.Replica
		write  string // "", "true <base>", "false"
		left   bool   // logged as a left-over replica
	}{
		{"absent, none held", nil, star, lang, false, nil, "", false},
		{"absent, receiving", nil, star, lang, false, []models.Replica{{GuestID: guestA, State: models.ReplicaReceiving}}, "", false},
		{"absent, ready held", nil, star, lang, false, []models.Replica{ready("skep-repl-1")}, "true skep-repl-1", false},
		{"false, none held", said(false, ""), star, lang, false, nil, "", false},
		{"false, ready held", said(false, ""), star, lang, false, []models.Replica{ready("skep-repl-2")}, "true skep-repl-2", false},
		{"true, same", said(true, "skep-repl-2", "br1"), star, lang, false, []models.Replica{ready("skep-repl-2", "br1")}, "", false},
		{"true, newer base (an increment)", said(true, "skep-repl-2"), star, lang, false, []models.Replica{ready("skep-repl-3")}, "", false},
		{"true, newer base and other bridges", said(true, "skep-repl-2"), star, lang, false, []models.Replica{ready("skep-repl-3", "br9")}, "true skep-repl-3", false},
		{"true, other bridges", said(true, "skep-repl-2"), star, lang, false, []models.Replica{ready("skep-repl-2", "br9")}, "true skep-repl-2", false},
		{"true, none held", said(true, "skep-repl-2"), star, lang, false, nil, "false", false},
		{"target elsewhere, held", nil, smith, lang, false, []models.Replica{ready("skep-repl-2")}, "", true},
		{"off, held", nil, "", lang, false, []models.Replica{ready("skep-repl-2")}, "", true},
		{"gone from the inventory, held", nil, "", lang, true, []models.Replica{ready("skep-repl-2")}, "", true},
		{"gone from the inventory, receiving", nil, "", lang, true, []models.Replica{{GuestID: guestA, State: models.ReplicaReceiving}}, "", true},
		{"target elsewhere, nothing", nil, smith, lang, false, nil, "", false},
		{"gone, nothing", nil, "", lang, true, nil, "", false},
		{"owned here, held", nil, "", star, false, []models.Replica{ready("skep-repl-2")}, "", true},
	} {
		r := newRig(t, star, c.owner, c.target)
		var logged bytes.Buffer
		r.svc.log = slog.New(slog.NewTextHandler(&logged, nil))
		r.ha.ans.Guests[0].ReplicaReady = c.said
		if c.gone {
			r.ha.ans.Guests = nil
		}
		r.agent.replicas = c.held
		r.svc.Upkeep(ctx, r.ha.ans)
		r.svc.Upkeep(ctx, r.ha.ans) // a second pass: nothing more is logged
		w := r.ha.takeWrites()
		var got string
		if len(w) >= 1 {
			var d haapi.ReadyData
			_ = json.Unmarshal(w[0].Data, &d)
			got = "false"
			if d.Ready {
				got = "true " + d.Base
			}
			if w[0].Type != clusterstate.TypeGuestReplicaReady || w[0].Actor != haapi.ActorReplication || d.GuestID != guestA {
				t.Fatalf("%s: write %+v", c.name, w[0])
			}
		}
		// The fake's answer does not change between the passes, so a
		// write is made by each.
		if (got == "" && len(w) != 0) || (got != "" && len(w) != 2) || got != c.write {
			t.Fatalf("%s: writes %q (%d)", c.name, got, len(w))
		}
		for _, call := range r.agent.take() {
			if strings.HasPrefix(call, "DiscardReplica") {
				t.Fatalf("%s: the upkeep discarded: %s", c.name, call)
			}
		}
		if n := strings.Count(logged.String(), "left-over replica"); n != map[bool]int{true: 1}[c.left] || (c.left && !strings.Contains(logged.String(), guestA)) {
			t.Fatalf("%s: logged %d times: %s", c.name, n, logged.String())
		}
		r.audit.mu.Lock()
		n := len(r.audit.entries)
		r.audit.mu.Unlock()
		if n != 0 {
			t.Fatalf("%s: audited %+v", c.name, r.audit.entries)
		}
	}
	// Nothing at all on an answer that is not current, or without quorum.
	r := newRig(t, star, lang, smith)
	r.ha.ans.Guests = nil
	r.agent.replicas = []models.Replica{ready("skep-repl-2")}
	r.ha.ans.Current = false
	r.svc.Upkeep(ctx, r.ha.ans)
	r.ha.ans.Current = true
	r.setQuorum(false)
	r.svc.Upkeep(ctx, r.ha.ans)
	if calls := r.agent.take(); len(calls) != 0 || len(r.ha.takeWrites()) != 0 {
		t.Fatalf("acted on a stale answer or without quorum: %v", calls)
	}
}

// D14: the loop makes a pass after each change of ha-read's index.
func TestUpkeepLoopFollowsChanges(t *testing.T) {
	r := newRig(t, star, lang, star)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.svc.RunUpkeep(ctx) }()
	defer func() { cancel(); <-done }()
	waitCalls := func(n int) {
		deadline := time.Now().Add(5 * time.Second)
		for {
			r.agent.mu.Lock()
			got := len(r.agent.calls)
			r.agent.mu.Unlock()
			if got >= n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d passes, want %d", got, n)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitCalls(1)
	r.agent.mu.Lock()
	r.agent.replicas = []models.Replica{{GuestID: guestA, State: models.ReplicaReady, Base: &models.ReplicaBase{Snapshot: "skep-repl-1"}}}
	r.agent.mu.Unlock()
	r.ha.set(func(a *haapi.Answer) {})
	waitCalls(2)
	deadline := time.Now().Add(5 * time.Second)
	for len(r.ha.takeWrites()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no replica_ready after the change")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// D17: the setting's refusals, an unchanged setting writes nothing, a new
// target writes the setting as the user and starts the first copy, and
// off writes off and clears.
func TestSet(t *testing.T) {
	ctx := asUser(context.Background())
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		name string
		set  func(r *rig)
		req  models.ReplicationSetRequest
		want string
	}{
		{"level", func(r *rig) { r.ha.set(func(a *haapi.Answer) { a.FeatureLevel = 1 }) }, models.ReplicationSetRequest{Target: str("star")}, models.ReasonLevel},
		{"not a member", nil, models.ReplicationSetRequest{Target: str("wu")}, models.ReasonTargetNotMember},
		{"the owner", nil, models.ReplicationSetRequest{Target: str("smith")}, models.ReasonTargetIsOwner},
		{"not replicable", func(r *rig) {
			r.agent.check = models.ReplicationCheck{Reason: models.ReasonDirectoryPool, Message: "dir"}
		},
			models.ReplicationSetRequest{Target: str("langrishe")}, models.ReasonDirectoryPool},
	} {
		r := ownerRig(t)
		r.agent.check = models.ReplicationCheck{Replicable: true}
		if c.set != nil {
			c.set(r)
		}
		if _, err := r.svc.Set(ctx, "container", guestA, c.req); reasonOf(err) != c.want {
			t.Fatalf("%s: %v", c.name, err)
		}
		if w := r.ha.takeWrites(); len(w) != 0 {
			t.Fatalf("%s: written", c.name)
		}
	}
	r := ownerRig(t)
	r.agent.check = models.ReplicationCheck{Replicable: true}
	res, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{Target: str(star)})
	if err != nil || res.Outcome != OutcomeUnchanged || res.Setting.TargetName != "star" || len(r.ha.takeWrites()) != 0 {
		t.Fatalf("unchanged: %+v %v", res, err)
	}
	// A changed interval writes, starts nothing.
	iv := int64(120)
	res, err = r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{Target: str("star"), IntervalS: &iv})
	w := r.ha.takeWrites()
	if err != nil || res.Outcome != OutcomeApplied || res.TaskID != "" || len(w) != 1 || w[0].Actor != "user:andy" ||
		!strings.Contains(string(w[0].Data), `"interval_s":120`) {
		t.Fatalf("interval: %+v %v %+v", res, err, w)
	}
	// A new target: written, then the first copy is tried (refused here:
	// this node's copy does not show it, so first_run_refused).
	res, err = r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{Target: str("langrishe")})
	if err != nil || res.Outcome != OutcomeApplied || res.FirstRunRefused == nil || len(r.ha.takeWrites()) != 1 {
		t.Fatalf("new target: %+v %v", res, err)
	}
	// Off: written, then the clear.
	res, err = r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{})
	w = r.ha.takeWrites()
	if err != nil || res.Outcome != OutcomeApplied || res.TaskID != "clear-1" || len(w) != 1 || !strings.Contains(string(w[0].Data), `"target":""`) {
		t.Fatalf("off: %+v %v %+v", res, err, w)
	}
}
