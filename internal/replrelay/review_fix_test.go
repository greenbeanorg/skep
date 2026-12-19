package replrelay

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/pkg/models"
)

func refusal(status int, reason string) forward.Result {
	return answer(status, models.ErrorResponse{Error: models.ErrorBody{Code: auth.CodeForbidden, Message: "refused " + reason,
		Details: map[string]any{"reason": reason}}})
}

// discardRig is ownerRig whose node requests are recorded with the number
// of ha-writes made when each was sent; discard answers the discard asks.
func discardRig(t *testing.T, discard func() forward.Result) (*rig, *[]string) {
	r := ownerRig(t)
	r.agent.check = models.ReplicationCheck{Replicable: true}
	r.agent.dial = func(context.Context) (*websocket.Conn, error) { return nil, errors.New("no stream in this test") }
	var mu sync.Mutex
	var order []string
	r.nodes.forward = func(req forward.NodeRequest) forward.Result {
		r.ha.mu.Lock()
		n := len(r.ha.writes)
		r.ha.mu.Unlock()
		mu.Lock()
		order = append(order, fmt.Sprintf("%s %s after %d writes", req.Method, strings.TrimPrefix(req.URI, forward.NodePrefix), n))
		mu.Unlock()
		if strings.HasSuffix(req.URI, "/discard") {
			return discard()
		}
		return answer(200, models.TargetReplica{GuestID: guestA, State: StateNone, MissingBridges: []string{}})
	}
	return r, &order
}

// V3 (review fix G1 c, d): off asks the target to discard before the off
// entry, then clears; a change of target asks the old target before the
// new setting; a target that cannot be asked or refuses gives
// replica_left and the change still happens.
func TestSetAsksTheTargetToDiscard(t *testing.T) {
	ctx := asUser(context.Background())
	str := func(s string) *string { return &s }
	accepted := func() forward.Result { return answer(202, models.Task{ID: "discard-1"}) }

	// Off, the target takes it.
	r, order := discardRig(t, accepted)
	res, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{})
	if err != nil || res.Outcome != OutcomeApplied || res.ReplicaLeft != nil || res.TaskID != "clear-1" || res.ClearRefused != nil {
		t.Fatalf("off: %+v %v", res, err)
	}
	if !slices.Equal(*order, []string{"POST replicas/" + guestA + "/discard after 0 writes"}) || !slices.Equal(r.nodes.asked, []string{star}) {
		t.Fatalf("off: asked %v of %v", *order, r.nodes.asked)
	}
	if w := r.ha.takeWrites(); len(w) != 1 || !strings.Contains(string(w[0].Data), `"target":""`) {
		t.Fatalf("off: writes %+v", w)
	}
	if calls := r.agent.take(); !slices.Contains(calls, "ClearReplication") || slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, "DiscardReplica") }) {
		t.Fatalf("off: agent calls %v", calls)
	}

	// Off, no replica held there: 200 none is taken too.
	r, _ = discardRig(t, func() forward.Result { return answer(200, models.ReplicaDiscard{GuestID: guestA, State: StateNone}) })
	if res, err = r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{}); err != nil || res.ReplicaLeft != nil {
		t.Fatalf("off, none held: %+v %v", res, err)
	}

	// Off, the target cannot be asked, or refuses: replica_left, the
	// setting is off all the same and the clear submitted.
	for _, c := range []struct {
		name, reason string
		set          func(r *rig)
		discard      func() forward.Result
	}{
		{"unreachable", models.CodeNodeUnreachable, nil, func() forward.Result {
			return forward.Result{Err: forward.Unreachable(peer(star, "star"), "connection refused")}
		}},
		{"refused", ReasonNotTarget, nil, func() forward.Result { return refusal(403, ReasonNotTarget) }},
		{"not a usable peer", models.CodeNodeUnreachable, func(r *rig) { r.nodes.ans.Peers[2].APIPin = "" }, accepted},
	} {
		r, _ := discardRig(t, c.discard)
		if c.set != nil {
			c.set(r)
		}
		res, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{})
		l := res.ReplicaLeft
		if err != nil || res.Outcome != OutcomeApplied || l == nil || l.Target != star || l.TargetName != "star" || l.Reason != c.reason ||
			!strings.Contains(l.Message, "its copy stays until it is discarded on that node") || res.TaskID != "clear-1" {
			t.Fatalf("off, %s: %+v %+v %v", c.name, res, l, err)
		}
		if w := r.ha.takeWrites(); len(w) != 1 {
			t.Fatalf("off, %s: writes %d", c.name, len(w))
		}
	}

	// A change of target: the old target (star) is asked before the new
	// setting is written; then the first copy goes to the new target.
	r, order = discardRig(t, accepted)
	go func() { // the new setting shows in this node's copy
		for len(r.ha.takeWritesPeek()) == 0 {
			time.Sleep(time.Millisecond)
		}
		r.ha.set(func(a *haapi.Answer) { // a new slice: answers already read share the old one
			g := a.Guests[0]
			g.Replication = &clusterstate.Replication{Target: lang, IntervalS: 900}
			a.Guests = []haapi.Guest{g}
		})
	}()
	res, err = r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{Target: str("langrishe")})
	if err != nil || res.Outcome != OutcomeApplied || res.ReplicaLeft != nil {
		t.Fatalf("change: %+v %v", res, err)
	}
	if len(*order) < 2 || (*order)[0] != "POST replicas/"+guestA+"/discard after 0 writes" || r.nodes.asked[0] != star ||
		(*order)[1] != "GET replicas/"+guestA+" after 1 writes" || r.nodes.asked[1] != lang {
		t.Fatalf("change: asked %v of %v", *order, r.nodes.asked)
	}
	// A change of target the old target refuses: replica_left, the new
	// setting written.
	r, _ = discardRig(t, func() forward.Result { return refusal(403, ReasonNotOwner) })
	res, err = r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{Target: str("langrishe")})
	if err != nil || res.ReplicaLeft == nil || res.ReplicaLeft.Reason != ReasonNotOwner || len(r.ha.takeWrites()) != 1 {
		t.Fatalf("change, refused: %+v %v", res, err)
	}
	// Only the interval changed: nobody is asked.
	r, order = discardRig(t, accepted)
	iv := int64(120)
	if _, err = r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{Target: str("star"), IntervalS: &iv}); err != nil || len(*order) != 0 {
		t.Fatalf("interval: asked %v, %v", *order, err)
	}
}

// V3 (review fix G4): a clear that could not be submitted is clear_refused,
// never first_run_refused.
func TestSetClearRefused(t *testing.T) {
	r, _ := discardRig(t, func() forward.Result { return answer(202, models.Task{ID: "discard-1"}) })
	r.agent.clearErr = &models.Error{Code: models.CodeAgentUnavailable, Message: "the agent did not answer"}
	res, err := r.svc.Set(asUser(context.Background()), "container", guestA, models.ReplicationSetRequest{})
	if err != nil || res.Outcome != OutcomeApplied || res.FirstRunRefused != nil || res.ClearRefused == nil ||
		res.ClearRefused.Code != models.CodeAgentUnavailable || res.TaskID != "" {
		t.Fatalf("%+v %v", res, err)
	}
}

// V2 (review fix G1 b), the service's half: no replica held answers none
// and discards nothing; a replica held is discarded once, as
// skep:replication with the origin and its envelope.
func TestDiscard(t *testing.T) {
	r := newRig(t, star, smith, star)
	task, none, err := r.svc.Discard(context.Background(), smith, "env-1", guestA)
	if err != nil || !none || task.ID != "" {
		t.Fatalf("none held: %+v %v %v", task, none, err)
	}
	if calls := r.agent.take(); !slices.Equal(calls, []string{"Replica"}) {
		t.Fatalf("none held: %v", calls)
	}
	r.agent.replica = &models.Replica{GuestID: guestA, State: models.ReplicaReady}
	task, none, err = r.svc.Discard(context.Background(), smith, "env-1", guestA)
	if err != nil || none || task.ID != "discard-1" {
		t.Fatalf("held: %+v %v %v", task, none, err)
	}
	r.agent.mu.Lock()
	calls, callers := slices.Clone(r.agent.calls), slices.Clone(r.agent.callers)
	r.agent.mu.Unlock()
	if !slices.Equal(calls, []string{"Replica", "DiscardReplica " + guestA}) {
		t.Fatalf("held: %v", calls)
	}
	for _, c := range callers {
		if c.ActorName != haapi.ActorReplication || c.OriginNode != smith || c.Envelope != "env-1" {
			t.Fatalf("held: caller %+v", c)
		}
	}
}

// Review fix G1 c: the delete routes' read of the target.
func TestReplicationTarget(t *testing.T) {
	r := ownerRig(t)
	if got, err := r.svc.ReplicationTarget(context.Background(), guestA); err != nil || got != star {
		t.Fatalf("%q %v", got, err)
	}
	r.ha.set(func(a *haapi.Answer) { a.Guests[0].Replication = nil })
	if got, err := r.svc.ReplicationTarget(context.Background(), guestA); err != nil || got != "" {
		t.Fatalf("no setting: %q %v", got, err)
	}
	r.ha.set(func(a *haapi.Answer) { a.Current = false })
	if _, err := r.svc.ReplicationTarget(context.Background(), guestA); err == nil {
		t.Fatal("not current: no error")
	}
}

// V4 (review fix G2): the owner asks again for the target's base while it
// answers not_target or not_current, for at most baseFor; no other answer
// is asked again.
func TestRunAsksAgainForTheBase(t *testing.T) {
	if s := New(Options{}); s.baseEvery != 500*time.Millisecond || s.baseFor != 10*time.Second {
		t.Fatalf("defaults %v, %v; want 500ms, 10s", s.baseEvery, s.baseFor)
	}
	ctx := asUser(context.Background())
	run := func(answers func(n int) forward.Result) (*rig, int, error) {
		r := ownerRig(t)
		r.agent.dial = func(context.Context) (*websocket.Conn, error) { return nil, errors.New("no stream in this test") }
		n := 0
		var mu sync.Mutex
		r.nodes.forward = func(forward.NodeRequest) forward.Result {
			mu.Lock()
			n++
			k := n
			mu.Unlock()
			return answers(k)
		}
		_, err := r.svc.Run(ctx, "container", guestA)
		mu.Lock()
		defer mu.Unlock()
		return r, n, err
	}
	ok := answer(200, models.TargetReplica{GuestID: guestA, State: StateNone, MissingBridges: []string{}})
	for _, why := range []string{ReasonNotTarget, ReasonNotCurrent} {
		r, n, err := run(func(k int) forward.Result {
			if k <= 2 {
				return refusal(403, why)
			}
			return ok
		})
		if err != nil || n != 3 || !slices.Contains(r.agent.take(), "Replicate") {
			t.Fatalf("%s twice, then an answer: %d asks, %v", why, n, err)
		}
	}
	r, n, err := run(func(int) forward.Result { return refusal(403, ReasonNotTarget) })
	if reasonOf(err) != ReasonNotTarget || n < 10 || slices.Contains(r.agent.take(), "Replicate") {
		t.Fatalf("not_target throughout: %d asks, %v", n, err)
	}
	for _, other := range []forward.Result{refusal(403, ReasonNotOwner), refusal(409, models.ReasonBusy),
		{Err: forward.Unreachable(peer(star, "star"), "down")}} {
		r, n, err := run(func(int) forward.Result { return other })
		if err == nil || n != 1 || slices.Contains(r.agent.take(), "Replicate") {
			t.Fatalf("another refusal %+v: %d asks, %v", other, n, err)
		}
	}
}

// V5 (review fix G3): runs started while Stop runs, 200 times: no panic,
// and none left running once Stop has returned.
func TestStopWhileRunsStart(t *testing.T) {
	ids := []string{guestA, "bbbbbbbb-1111-4222-8333-444444444444", "cccccccc-1111-4222-8333-444444444444",
		"dddddddd-1111-4222-8333-444444444444"}
	for i := range 200 {
		r := ownerRig(t)
		r.agent.dial = func(context.Context) (*websocket.Conn, error) { return nil, errors.New("no stream in this test") }
		r.ha.set(func(a *haapi.Answer) {
			for _, id := range ids[1:] {
				a.Guests = append(a.Guests, haapi.Guest{ID: id, Kind: "container", Name: id[:4], Owner: smith,
					Replication: &clusterstate.Replication{Target: star, IntervalS: 900}})
			}
		})
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = r.svc.Run(asUser(context.Background()), "container", id)
			}()
		}
		r.svc.Stop()
		wg.Wait()
		r.svc.mu.Lock()
		left := len(r.svc.runs)
		r.svc.mu.Unlock()
		if left != 0 {
			t.Fatalf("round %d: %d runs left after Stop", i, left)
		}
		if _, err := r.svc.Run(asUser(context.Background()), "container", guestA); reasonOf(err) != models.ReasonBusy {
			t.Fatalf("round %d: a run after Stop: %v", i, err)
		}
	}
}

// Review fix F3 (step 9a-4): skep-cluster that does not answer is
// 503 no_quorum, not_written, for GET and PUT …/replication, as the
// backup job answers it; nothing is written.
func TestSettingWithoutSkepCluster(t *testing.T) {
	ctx := asUser(context.Background())
	target := star
	for _, c := range []struct {
		name string
		call func(r *rig) error
	}{
		{"GET", func(r *rig) error { _, err := r.svc.Get(ctx, "container", guestA); return err }},
		{"PUT", func(r *rig) error {
			_, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{Target: &target})
			return err
		}},
		{"PUT off", func(r *rig) error {
			_, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{})
			return err
		}},
	} {
		r := ownerRig(t)
		r.ha.mu.Lock()
		r.ha.err = errors.New("dial unix /var/run/skep/cluster.sock: connection refused")
		r.ha.mu.Unlock()
		err := c.call(r)
		var me *models.Error
		if !errors.As(err, &me) || me.Code != auth.CodeNoQuorum || me.Details["outcome"] != auth.OutcomeNotWritten ||
			me.Message != "skep-cluster did not answer: the replication setting cannot be read or written now" {
			t.Fatalf("%s: %v", c.name, err)
		}
		if w := r.ha.takeWritesPeek(); len(w) != 0 {
			t.Fatalf("%s: wrote %+v", c.name, w)
		}
	}
}
