package replrelay

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

const guestB = "bbbbbbbb-1111-4222-8333-444444444444"

// holderRig is star holding replicas of guestA (star its target) and
// guestB (left over: its replication is off), both from langrishe.
func holderRig(t *testing.T) *rig {
	r := newRig(t, star, lang, star)
	r.ha.ans.Guests = append(r.ha.ans.Guests, haapi.Guest{ID: guestB, Kind: "vm", Name: "db1", Owner: lang})
	at := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	def, _ := json.Marshal(map[string]any{"kind": "vm", "vm": map[string]any{"name": "db1-old"}})
	r.agent.replicas = []models.Replica{
		{GuestID: guestA, Kind: "container", State: models.ReplicaReady, Base: &models.ReplicaBase{Snapshot: "skep-repl-3"},
			OriginNode: lang, ReceivedAt: &at, Bytes: 100, MissingBridges: []string{"bridge1"}},
		{GuestID: guestB, Kind: "vm", State: models.ReplicaReady, Base: &models.ReplicaBase{Snapshot: "skep-repl-9"},
			OriginNode: lang, Bytes: 200, Definition: def},
	}
	return r
}

// V8 (step 9a-2c, D15): the three roles; the inventory's name, or the
// stored definition's; the origin's name; never the definition itself.
func TestNodeReplicasRoles(t *testing.T) {
	r := holderRig(t)
	ctx := asUser(context.Background())
	l, err := r.svc.NodeReplicas(ctx, map[string]string{guestA: "web1"})
	if err != nil || len(l.Items) != 2 || l.NodeID != star {
		t.Fatalf("list: %+v %v", l, err)
	}
	a, b := l.Items[0], l.Items[1]
	if a.Role != models.ReplicaRoleTarget || a.Name != "web1" || a.Base != "skep-repl-3" || a.OriginName != "langrishe" ||
		!slices.Equal(a.MissingBridges, []string{"bridge1"}) || a.Bytes != 100 {
		t.Errorf("target: %+v", a)
	}
	if b.Role != models.ReplicaRoleLeftOver || b.Name != "db1-old" || b.Kind != "vm" {
		t.Errorf("left over: %+v", b)
	}
	if raw, _ := json.Marshal(l); strings.Contains(string(raw), "definition") || strings.Contains(string(raw), "db1-old\"}") {
		t.Error("the definition is in the answer")
	}
	r.ha.set(func(x *haapi.Answer) { x.Current = false })
	l, _ = r.svc.NodeReplicas(ctx, nil)
	for _, it := range l.Items {
		if it.Role != models.ReplicaRoleUnknown {
			t.Errorf("not current: %+v", it)
		}
	}
}

// V8 (D16): in_use and not_current refusals submit nothing; no replica is
// not found; an accepted discard submits one task with the user as actor.
func TestDiscardLeftOver(t *testing.T) {
	ctx := asUser(context.Background())
	r := holderRig(t)
	r.agent.replica = &r.agent.replicas[0]
	if _, _, err := r.svc.DiscardLeftOver(ctx, guestA); reasonOf(err) != models.ReasonInUse {
		t.Fatalf("in use: %v", err)
	}
	r.ha.set(func(x *haapi.Answer) { x.Current = false })
	if _, _, err := r.svc.DiscardLeftOver(ctx, guestB); reasonOf(err) != ReasonNotCurrent {
		t.Fatalf("not current: %v", err)
	}
	r.ha.set(func(x *haapi.Answer) { x.Current = true })
	for _, c := range r.agent.take() {
		if len(c) > 14 && c[:14] == "DiscardReplica" {
			t.Fatalf("a refusal submitted a discard: %s", c)
		}
	}
	r.agent.replica = nil
	if _, _, err := r.svc.DiscardLeftOver(ctx, guestB); !isNotFound(err) {
		t.Fatalf("no replica: %v", err)
	}
	r.agent.replica = &r.agent.replicas[1]
	r.agent.take()
	r.agent.mu.Lock()
	r.agent.callers = nil
	r.agent.mu.Unlock()
	task, rep, err := r.svc.DiscardLeftOver(ctx, guestB)
	if err != nil || task.ID != "discard-1" || rep.GuestID != guestB {
		t.Fatalf("discard: %+v %+v %v", task, rep, err)
	}
	calls := r.agent.take()
	r.agent.mu.Lock()
	callers := r.agent.callers
	r.agent.mu.Unlock()
	if !slices.Equal(calls, []string{"Replica", "DiscardReplica " + guestB}) || callers[1].ActorName != "andy" {
		t.Fatalf("calls %v, callers %+v", calls, callers)
	}
	// A guest whose setting names this node again is in use again.
	r.ha.set(func(x *haapi.Answer) {
		x.Guests[1].Replication = &clusterstate.Replication{Target: star, IntervalS: 60}
	})
	if _, _, err := r.svc.DiscardLeftOver(ctx, guestB); reasonOf(err) != models.ReasonInUse {
		t.Fatalf("in use again: %v", err)
	}
}

func isNotFound(err error) bool {
	return err != nil && (err == models.ErrNotFound || reasonOf(err) == "not_found")
}
