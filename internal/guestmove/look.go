package guestmove

import (
	"context"
	"errors"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The agent's own look at the cluster (ADR 0014 amendment 12, D11). Before
// a replica becomes a guest here, before a guest that was leaving is given
// back, and before a guest becomes a replica, the agent reads from its own
// node's skep-cluster that this is right. What skep-api says is the
// request; it is not the proof.
//
// Only a confirmed answer counts: the node holds a lease, and its state
// holds what was committed when that lease was granted. A state that is
// merely current can be the memory of a node that is cut off or that has
// just started again.

// Cluster reads the cluster's state of this node's guests from its
// skep-cluster, without a wait (*rootapi.Client).
type Cluster interface {
	Read(ctx context.Context) (haapi.Answer, error)
}

// How long a task and a sweep ask.
const (
	lookEvery = time.Second
	lookFor   = 10 * time.Second
	sweepLook = 3 * time.Second
)

// waitingForCluster is a row's problem while the state is not known.
const waitingForCluster = "waiting for the cluster's state"

// usable says why an answer proves nothing, "" when it does. cluster is
// the cluster of a leaving or converting row, "" for a row without one.
func usable(a haapi.Answer, node, cluster string) string {
	switch {
	case a.NodeID != node:
		return "the answer is of another node"
	case a.Removed:
		return "this node was removed from its cluster"
	case a.Joining:
		return "this node is joining a cluster"
	case a.Stalled:
		return "the node's cluster state machine is stopped"
	case !a.Confirmed || !a.Current:
		return "the node's state is not confirmed: it holds no lease, or has not caught up"
	case cluster != "" && a.ClusterID != cluster:
		return "the node is in another cluster than the move's"
	}
	return ""
}

// look asks the cluster until check can judge a confirmed answer, every
// second for lookFor at the most. check answers nil to go on, or the
// refusal; its word is final. Without such an answer nothing is known, and
// the refusal is cluster_state_unknown.
func (s *Service) look(ctx context.Context, cluster string, check func(haapi.Answer) error) error {
	limit, cancel := context.WithTimeout(ctx, s.lookFor)
	defer cancel()
	why := ""
	for {
		a, err := s.o.Cluster.Read(limit)
		if err == nil {
			if w := usable(a, s.o.NodeID, cluster); w == "" {
				return check(a)
			} else {
				why = w
			}
		} else if why == "" || limit.Err() == nil {
			why = err.Error()
		}
		t := time.NewTimer(s.lookEvery)
		select {
		case <-limit.Done():
			t.Stop()
			if err := ctx.Err(); err != nil {
				return err
			}
			return models.ClusterStateUnknown(why)
		case <-t.C:
		}
	}
}

// mayActivate: this node owns the guest and the activation of this move is
// pending. base is the task's; "" for the sweep's row, which was checked
// against it when it was written.
func mayActivate(guestID, moveID, base string) func(haapi.Answer) error {
	return func(a haapi.Answer) error {
		g, ok := a.Find(guestID)
		if ok && g.Owner == a.NodeID && g.Activation != nil && g.Activation.MoveID == moveID && (base == "" || g.Activation.Base == base) {
			return nil
		}
		return models.ActivationRefused(models.ReasonNotPending,
			"the cluster's state shows no activation of this move pending on this node; the replica stays a replica", nil)
	}
}

// mayCancel: this node owns the guest, nothing is pending, and the row's
// move is over.
func mayCancel(guestID, moveID string) func(haapi.Answer) error {
	return func(a haapi.Answer) error {
		g, ok := a.Find(guestID)
		if ok && g.Owner == a.NodeID && g.Activation == nil && (g.Moving == nil || g.Moving.MoveID != moveID) {
			return nil
		}
		return models.MoveRefused(models.ReasonMoveOpen,
			"the cluster's state shows this move under way, or the guest on another node; its leave cannot be cancelled", nil)
	}
}

// mayConvert: this node does not own the guest.
func mayConvert(guestID string) func(haapi.Answer) error {
	return func(a haapi.Answer) error {
		if g, ok := a.Find(guestID); !ok || g.Owner != a.NodeID {
			return nil
		}
		return models.MoveRefused(models.ReasonStillOwner,
			"the cluster's state says that this node owns the guest; its copy stays the guest", nil)
	}
}

// mayFinish is the sweep's rule for a row.
func mayFinish(r database.MoveRow) func(haapi.Answer) error {
	if r.State == models.MoveActivating {
		return mayActivate(r.GuestID, r.MoveID, "")
	}
	return mayConvert(r.GuestID)
}

// unknown says that an error is only the cluster's state not being known.
func unknown(err error) bool {
	var me *models.Error
	return errors.As(err, &me) && me.Code == models.CodeClusterStateUnknown
}
