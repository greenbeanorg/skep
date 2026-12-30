package hasetting

import (
	"context"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Run settles what an earlier change left, at once and every SettleEvery,
// until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(SettleEvery)
	defer t.Stop()
	for {
		s.Settle(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Settle is one settling round: each flag of this node's agent whose guest
// no request is changing.
func (s *Service) Settle(ctx context.Context) {
	id := newOpID()
	ctx = agentproto.WithCaller(httpkit.WithRequestIDValue(ctx, id), agentproto.Caller{ActorID: haapi.ActorHA, ActorName: haapi.ActorHA, RequestID: id})
	h, err := s.o.Agent.HAGuests(ctx)
	if err != nil {
		return // the agent does not answer, or is of another build
	}
	for _, f := range h.Flags {
		release, ok := s.o.Relay.TryLockGuest(f.GuestID)
		if !ok {
			continue
		}
		s.settle(ctx, f.GuestID)
		release()
	}
}

// settle brings one guest's flag and the state together. HA on: nothing.
// HA off: the flag goes, once no "on" sent earlier can come any more; one
// that is pending first has an off entry of its own written. An "on" is
// never repeated: an off may have come since. The state must be confirmed:
// a copy that is behind may not show an "on" that was answered, and the
// agent's task would wait for a confirmed one, with the guest's other tasks
// refused meanwhile.
func (s *Service) settle(ctx context.Context, guestID string) {
	// Both are read under the lock: the list may be older than a change.
	h, err := s.o.Agent.HAGuests(ctx)
	f := h.Flag(guestID)
	if err != nil || f == nil {
		return
	}
	a, g, err := s.read(ctx, f.Kind, guestID)
	if err != nil || !a.Confirmed || a.ClusterID != f.ClusterID || a.FeatureLevel < 2 || g.Busy() || g.HighlyAvailable() || s.quiet(guestID) > 0 {
		return
	}
	if f.State == models.HAFlagPending {
		if !s.quorum() {
			return
		}
		if _, _, err := s.write(ctx, newOpID(), haapi.ActorHA, guestID, false); err != nil {
			s.log.Warn("ha: a change that was cut off is not settled yet", "guest_id", guestID, "error", err)
			return
		}
		s.shown(ctx, guestID, false)
	}
	if err := s.task(ctx, models.HATask{Kind: f.Kind, GuestID: guestID, Form: models.HAFormOff}); err != nil {
		s.log.Warn("ha: the host's mark of a guest without HA is still there", "guest_id", guestID, "error", err)
		return
	}
	s.log.Info("ha: the host's mark of a guest without HA was removed", "guest_id", guestID)
}
