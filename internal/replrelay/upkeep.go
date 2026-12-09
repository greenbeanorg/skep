package replrelay

import (
	"context"
	"slices"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// UpkeepInterval is how often the target's upkeep loop makes a pass
// besides after each change ha-read reports (D14).
const UpkeepInterval = 30 * time.Second

// RunUpkeep is the target's upkeep loop (D13, D14) until ctx ends: one
// pass every UpkeepInterval and after each change of ha-read's index. A
// pass acts only on a current answer while this node has quorum.
func (s *Service) RunUpkeep(ctx context.Context) {
	var after uint64
	last := time.Time{}
	for ctx.Err() == nil {
		a, err := s.o.HA.Read(ctx, after, haapi.MaxWait)
		if err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		if a.Index != after || time.Since(last) >= s.o.UpkeepEvery {
			s.Upkeep(ctx, a)
			last = time.Now()
		}
		after = a.Index
	}
}

// Upkeep is one pass of the upkeep loop. Every pair of what the cluster
// state says and what the agent holds, for a guest this node does not
// own:
//
//	cluster state                         agent holds              pass does
//	target here, replica_ready absent     no ready replica         nothing
//	target here, replica_ready absent     a ready replica          write ready true (base, missing bridges)
//	target here, ready false              no ready replica         nothing
//	target here, ready false              a ready replica          write ready true
//	target here, ready true, same         a ready replica, same    nothing, whatever the base (never
//	  missing bridges                       bridges, any base        per increment, D13)
//	target here, ready true               a ready replica, other   write ready true with the agent's
//	                                        bridges                  base and bridges
//	target here, ready true               no ready replica         write ready false
//	target elsewhere, off, or the guest   any replica              nothing: a left-over replica, logged
//	  not in the inventory                                           once per guest per start (review fix G1)
//	target elsewhere, off, or no guest    nothing                  nothing
//
// The upkeep never discards a replica (review fix G1): a guest absent
// from the answer may be one whose owner was removed with
// --forget-guests, and its replica the only copy left. A replica is
// discarded only when its owner asks (POST /node/v1/replicas/{id}/discard).
// Nothing is done unless the answer is current and this node has quorum.
func (s *Service) Upkeep(ctx context.Context, a haapi.Answer) {
	if !a.Current || !s.quorum() {
		return
	}
	actx := agentproto.WithCaller(ctx, agentproto.Caller{ActorID: haapi.ActorReplication, ActorName: haapi.ActorReplication})
	list, err := s.o.Agent.Replicas(actx)
	if err != nil {
		s.log.Warn("replication upkeep: the agent's replicas cannot be read", "error", err)
		return
	}
	held := map[string]models.Replica{}
	for _, r := range list.Items {
		held[r.GuestID] = r
	}
	for _, g := range a.Guests {
		if g.Owner == a.NodeID || g.Replication == nil || g.Replication.Target != a.NodeID {
			continue
		}
		r, has := held[g.ID]
		ready := has && r.State == models.ReplicaReady && r.Base != nil
		said, saidAny := g.Ready(a.NodeID)
		switch {
		// The base is not compared: a newer base is an increment, and
		// an increment writes nothing (D13).
		case ready && (!saidAny || !said.Ready || !sameBridges(said.MissingBridges, r.MissingBridges)):
			s.writeReady(actx, haapi.ReadyData{GuestID: g.ID, Ready: true, Base: r.Base.Snapshot, MissingBridges: nonNil(r.MissingBridges)})
		case !ready && saidAny && said.Ready:
			s.writeReady(actx, haapi.ReadyData{GuestID: g.ID, Ready: false, MissingBridges: []string{}})
		}
	}
	for id := range held {
		if g, ok := a.Find(id); ok && g.Replication != nil && g.Replication.Target == a.NodeID {
			continue
		}
		s.mu.Lock()
		seen := s.leftOver[id]
		s.leftOver[id] = true
		s.mu.Unlock()
		if !seen {
			s.log.Info("replication upkeep: a left-over replica is kept: the cluster state does not make this node the guest's target; it stays until its owner asks to discard it, or it is discarded on this node",
				"guest_id", id)
		}
	}
}

func sameBridges(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// writeReady writes guest.replica_ready (D13) as skep:replication.
func (s *Service) writeReady(ctx context.Context, d haapi.ReadyData) {
	_, err := s.o.HA.Write(ctx, haapi.WriteRequest{Type: clusterstate.TypeGuestReplicaReady, OpID: newOpID(),
		Actor: haapi.ActorReplication, Data: mustJSON(d)})
	if err != nil {
		s.log.Warn("replication upkeep: replica_ready not written", "guest_id", d.GuestID, "ready", d.Ready, "error", err)
	}
}
