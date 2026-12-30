package guestha

import (
	"context"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The start rule (amendment 13): the agent starts an HA guest only while
// the node's lease has more than NeedLease left and a confirmed state of the
// cluster shows this node as the guest's owner. A guest with a finding is
// not started at all. A guest with neither row starts as ever: nothing is
// asked of the cluster.

// AtSubmit is the part of the rule that is looked at when a start or a
// restart is asked for: from memory and agent.db only.
func (s *Service) AtSubmit(ctx context.Context, guestID string) error {
	if err := s.elsewhere(ctx, guestID); err != nil {
		return err
	}
	if _, flagged, err := s.o.Store.Flag(ctx, guestID); err != nil || !flagged {
		return err
	}
	return s.lease()
}

// BeforeStart is the whole rule, in the task, before anything is written or
// changed; a restart asks it before its stop and again before its start.
func (s *Service) BeforeStart(ctx context.Context, guestID string) error {
	if err := s.elsewhere(ctx, guestID); err != nil {
		return err
	}
	f, flagged, err := s.o.Store.Flag(ctx, guestID)
	if err != nil || !flagged {
		return err
	}
	if err := s.lease(); err != nil {
		return err
	}
	owner := false
	why, known, err := s.ask(ctx, func(a haapi.Answer) (bool, string) {
		if w := a.Unusable(s.o.NodeID, f.ClusterID); w != "" {
			return false, w
		}
		g, ok := a.Find(guestID)
		owner = ok && g.Owner == a.NodeID
		return true, ""
	})
	switch {
	case err != nil:
		return err
	case !known:
		return models.ClusterStateUnknown(why)
	case !owner:
		return &models.Error{Code: models.CodeHANotOwner,
			Message: "HA is on for the guest, and the cluster's state does not show this node as its owner; it is not started here",
			Details: map[string]any{"guest_id": guestID}}
	}
	return s.lease()
}

// NotOn refuses what is not possible while the guest has a flag; what
// completes "turn HA off before ...".
func (s *Service) NotOn(ctx context.Context, guestID, what string) error {
	_, flagged, err := s.o.Store.Flag(ctx, guestID)
	if err != nil || !flagged {
		return err
	}
	return models.HAOn(guestID, what)
}

func (s *Service) lease() error {
	st := s.o.Lease.State()
	if enough(st) {
		return nil
	}
	why := st.Reason
	if st.Held {
		why = "the lease ends within " + NeedLease.String()
	}
	return &models.Error{Code: models.CodeHANoLease,
		Message: "HA is on for the guest, and it is started only while this node holds a lease of its cluster with more than " +
			NeedLease.String() + " left; it holds none now (" + why + ")",
		Details: map[string]any{"reason": why}}
}

// elsewhere refuses a guest with a finding, unless the finding says nothing
// now (stands).
func (s *Service) elsewhere(ctx context.Context, guestID string) error {
	e, found, err := s.o.Store.Elsewhere(ctx, guestID)
	if err != nil || !found {
		return err
	}
	if _, refuses := s.stands(e); !refuses {
		return nil
	}
	return &models.Error{Code: models.CodeGuestElsewhere,
		Message: "the cluster's state gave the guest to another node (" + e.Owner + "); it is not started here",
		Details: map[string]any{"guest_id": guestID, "owner": e.Owner}}
}

// stands says whether a finding is named, and whether it refuses a start.
// It is not named when this node is in another cluster now. In a cluster
// that was recovered or restored the state may be older than the guests:
// there it is only named.
func (s *Service) stands(e models.GuestElsewhere) (named, refuses bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cluster != "" && s.cluster != e.ClusterID {
		return false, false
	}
	return true, s.epoch <= 1
}
