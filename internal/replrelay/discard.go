package replrelay

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// A replica is discarded only on an explicit request of its guest's owner,
// never because something is absent (review fix G1, ADR 0014 amendment 3).

// AskDiscard asks the node target, on the owner, to discard its replica of
// guestID with POST /node/v1/replicas/{guest_id}/discard. It returns nil
// when the target took the request (a discard task, or no replica held),
// or the replica left there, with the reason, when it could not be asked
// or refused: the caller's change goes on all the same.
func (s *Service) AskDiscard(ctx context.Context, target, guestID string) *models.ReplicaLeft {
	left := func(reason, why string) *models.ReplicaLeft {
		name := s.setting(&clusterstate.Replication{Target: target}).TargetName
		s.log.Warn("replication: the target was not asked to discard its replica, or refused", "guest_id", guestID,
			"target", target, "reason", reason, "error", why)
		return &models.ReplicaLeft{Target: target, TargetName: name, Reason: reason,
			Message: "the replica on " + name + " was not discarded (" + why + "): its copy stays until it is discarded on that node"}
	}
	p, perr := s.peer(target)
	if perr != nil {
		return left(perr.Code, perr.Message)
	}
	res := s.o.Nodes.ForwardNode(ctx, p, forward.NodeRequest{Method: http.MethodPost,
		URI: forward.NodePrefix + "replicas/" + url.PathEscape(guestID) + "/discard", RequestID: httpkit.RequestID(ctx)})
	switch {
	case res.Err != nil:
		return left(res.Err.Code, res.Err.Message)
	case res.Status == http.StatusOK || res.Status == http.StatusAccepted:
		return nil
	}
	var me *models.Error
	_ = errors.As(receiverRefusal(res), &me)
	return left(refusalReason(me), me.Message)
}

// ReplicationTarget is the guest's replication target in a fresh read of
// this node's copy of the cluster state, "" when it has none: the delete
// routes read it before they submit the delete (review fix G1).
func (s *Service) ReplicationTarget(ctx context.Context, guestID string) (string, error) {
	a, err := s.read(ctx)
	if err != nil {
		return "", err
	}
	if !a.Current {
		return "", notCurrent()
	}
	if g, ok := a.Find(guestID); ok && g.Owner == a.NodeID && g.Replication != nil {
		return g.Replication.Target, nil
	}
	return "", nil
}

// Discard serves POST /node/v1/replicas/{guest_id}/discard on the target
// (review fix G1): the node receiver's checks, D7 and the quorum gate have
// passed. It submits guest.replica.discard on this node's agent as
// skep:replication with the envelope's origin and returns the task, or
// none true when the agent holds no replica of the guest. Nothing else in
// skep-api asks the agent to discard a replica.
func (s *Service) Discard(ctx context.Context, origin, envelope, guestID string) (models.Task, bool, error) {
	cctx := replicationCaller(ctx, origin, envelope)
	if _, err := s.o.Agent.Replica(cctx, guestID); errors.Is(err, models.ErrNotFound) {
		return models.Task{}, true, nil
	} else if err != nil {
		return models.Task{}, false, err
	}
	t, err := s.o.Agent.DiscardReplica(cctx, guestID)
	return t, false, err
}
