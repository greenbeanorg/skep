package replrelay

import (
	"context"
	"slices"
	"testing"

	"github.com/greenbeanorg/skep/pkg/models"
)

// R1 (review of step 9a-2b; review fix G1): a guest gone from the
// cluster's inventory (its owner removed with --forget-guests, or a db
// restore of an older backup) is absent from a current answer with
// quorum. The upkeep must not discard the replica it holds: it may be the
// only copy left.
func TestUpkeepKeepsTheReplicaOfAGuestGoneFromTheInventory(t *testing.T) {
	r := newRig(t, star, lang, star)
	r.ha.ans.Guests = nil // the guest is not in the inventory at all
	r.agent.replicas = []models.Replica{{GuestID: guestA, State: models.ReplicaReady,
		Base: &models.ReplicaBase{Snapshot: "skep-repl-3", GUIDs: map[string]string{"": "7"}}}}
	if !r.ha.ans.Current || !r.svc.quorum() {
		t.Fatal("the answer must be current, with quorum")
	}
	r.svc.Upkeep(context.Background(), r.ha.ans)
	if calls := r.agent.take(); slices.Contains(calls, "DiscardReplica "+guestA) {
		t.Fatalf("the upkeep discarded the replica of a guest gone from the inventory: %v", calls)
	}
}
