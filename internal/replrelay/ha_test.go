package replrelay

import (
	"context"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/pkg/models"
)

// D3, D17, D21: with HA on, turning replication off or giving it another
// target is refused before the target is asked to discard its replica; a
// new interval goes through, and so do both when the target is no member
// any more. A mark on the host that is not settled counts as HA on.
func TestSetWhileHAIsOn(t *testing.T) {
	ctx := asUser(context.Background())
	lang, starName, iv := "langrishe", "star", int64(120)
	accepted := func() forward.Result { return answer(202, models.Task{ID: "discard-1"}) }
	for name, mark := range map[string]func(r *rig){
		"HA on": func(r *rig) {
			r.ha.set(func(a *haapi.Answer) {
				g := a.Guests[0]
				g.HA = &clusterstate.HASetting{On: true}
				a.Guests = []haapi.Guest{g}
			})
		},
		"a mark on the host": func(r *rig) {
			r.agent.haState = models.AgentHA{Flags: []models.HAFlag{{GuestID: guestA, State: models.HAFlagPending}}}
		},
	} {
		for what, req := range map[string]models.ReplicationSetRequest{"off": {}, "another target": {Target: &lang}} {
			r, order := discardRig(t, accepted)
			mark(r)
			_, err := r.svc.Set(ctx, "container", guestA, req)
			if me := asModel(err); me == nil || me.Code != models.CodeHAOn || len(*order) != 0 || len(r.ha.takeWrites()) != 0 {
				t.Errorf("%s, %s: %v, asked %v", name, what, err, *order)
			}
		}
		r, order := discardRig(t, accepted)
		mark(r)
		if _, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{Target: &starName, IntervalS: &iv}); err != nil || len(*order) != 0 ||
			len(r.ha.takeWrites()) != 1 {
			t.Errorf("%s, a new interval: %v, asked %v", name, err, *order)
		}
		r, _ = discardRig(t, accepted)
		mark(r)
		r.nodes.ans.Peers[2].State = "removed"
		if _, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{}); err != nil || len(r.ha.takeWrites()) != 1 {
			t.Errorf("%s, the target is no member: %v", name, err)
		}
		r, order = discardRig(t, accepted)
		mark(r)
		r.nodes.fresh = false
		if _, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{}); err == nil || len(*order) != 0 {
			t.Errorf("%s, no peer list: %v, asked %v", name, err, *order)
		}
	}
}

// Without the agent's word the change is refused before the target is asked:
// this node's copy may not show an HA that was just turned on.
func TestSetWithoutTheAgentsWord(t *testing.T) {
	lang := "langrishe"
	for what, req := range map[string]models.ReplicationSetRequest{"off": {}, "another target": {Target: &lang}} {
		r, order := discardRig(t, func() forward.Result { return answer(202, models.Task{ID: "discard-1"}) })
		r.agent.haErr = &models.Error{Code: models.CodeAgentUnavailable, Message: "restarting"}
		_, err := r.svc.Set(asUser(context.Background()), "container", guestA, req)
		if me := asModel(err); me == nil || me.Code != models.CodeAgentUnavailable || len(*order) != 0 || len(r.ha.takeWrites()) != 0 {
			t.Errorf("%s: %v, asked %v", what, err, *order)
		}
	}
}

func asModel(err error) *models.Error {
	me, _ := err.(*models.Error)
	return me
}

// D16: a guest's HA and replication settings change one at a time.
func TestGuestLock(t *testing.T) {
	r := newRig(t, smith, smith, star)
	release, ok := r.svc.TryLockGuest(guestA)
	if !ok {
		t.Fatal("not free")
	}
	if _, ok := r.svc.TryLockGuest(guestA); ok {
		t.Fatal("taken twice")
	}
	ctx, cancel := context.WithTimeout(asUser(context.Background()), 20*time.Millisecond)
	defer cancel()
	if _, err := r.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{}); err == nil || len(r.ha.takeWrites()) != 0 {
		t.Fatalf("a replication setting changed under the lock: %v", err)
	}
	if other, ok := r.svc.TryLockGuest("another"); !ok {
		t.Fatal("another guest is held")
	} else {
		other()
	}
	got := make(chan error, 1)
	go func() {
		next, err := r.svc.LockGuest(context.Background(), guestA)
		if err == nil {
			next()
		}
		got <- err
	}()
	release()
	if err := <-got; err != nil {
		t.Fatal(err)
	}
}
