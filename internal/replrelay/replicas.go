package replrelay

import (
	"context"
	"encoding/json"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// NodeReplicas is GET /replicas (step 9a-2c, D15): the replicas this
// node's agent holds, each with its role from one fresh ha-read with no
// wait: target, left_over, or unknown while this node's copy of the
// cluster state is not current. names are the guest inventory's names by
// guest ID; a guest not listed is named from the replica's stored
// definition, which is never in the answer. ctx carries the requesting
// user's caller.
func (s *Service) NodeReplicas(ctx context.Context, names map[string]string) (models.NodeReplicaList, error) {
	list, err := s.o.Agent.Replicas(ctx)
	if err != nil {
		return models.NodeReplicaList{}, err
	}
	a, aerr := s.read(ctx)
	peers, _ := s.o.Nodes.PeersNow()
	out := models.NodeReplicaList{NodeID: a.NodeID, Items: []models.NodeReplica{}}
	if out.NodeID == "" {
		out.NodeID = peers.NodeID
	}
	for _, r := range list.Items {
		n := models.NodeReplica{GuestID: r.GuestID, Kind: r.Kind, Name: names[r.GuestID], State: r.State, ReceivedAt: r.ReceivedAt,
			Bytes: r.Bytes, MissingBridges: nonNil(r.MissingBridges), OriginNode: r.OriginNode, Role: models.ReplicaRoleUnknown}
		if n.Name == "" {
			n.Name = definitionName(r.Definition)
		}
		if r.Base != nil {
			n.Base = r.Base.Snapshot
		}
		if p, ok := peers.Find(r.OriginNode); ok {
			n.OriginName = p.Name
		}
		if aerr == nil && a.Current {
			n.Role = models.ReplicaRoleLeftOver
			if isTarget(a, r.GuestID) {
				n.Role = models.ReplicaRoleTarget
			}
		}
		out.Items = append(out.Items, n)
	}
	return out, nil
}

// isTarget reports whether the answer makes its node the guest's
// replication target.
func isTarget(a haapi.Answer, guestID string) bool {
	g, ok := a.Find(guestID)
	return ok && g.Replication != nil && g.Replication.Target == a.NodeID
}

// definitionName is the guest's name in a replica's stored definition.
func definitionName(raw json.RawMessage) string {
	var d struct {
		VM        *struct{ Name string } `json:"vm"`
		Container *struct{ Name string } `json:"container"`
	}
	if json.Unmarshal(raw, &d) != nil {
		return ""
	}
	switch {
	case d.VM != nil:
		return d.VM.Name
	case d.Container != nil:
		return d.Container.Name
	}
	return ""
}

// DiscardLeftOver is DELETE /replicas/{guest_id} (step 9a-2c, D16): an
// administrator's explicit request to discard a left-over replica this
// node holds. It is decided from one fresh ha-read with no wait: not
// current is refused (not_current); a replica of a guest this node is the
// replication target of is refused (in_use); no replica is
// models.ErrNotFound. Otherwise the agent's guest.replica.discard is
// submitted with the requesting user (ctx's caller) as its actor. It
// returns the task and the replica as it was. This and Discard (the node
// route) are the only two places skep-api asks its agent to discard a
// replica.
func (s *Service) DiscardLeftOver(ctx context.Context, guestID string) (models.Task, models.Replica, error) {
	a, err := s.read(ctx)
	if err != nil || !a.Current {
		return models.Task{}, models.Replica{}, refused(ReasonNotCurrent,
			"this node's copy of the cluster state is not current: it cannot tell whether the replica is in use; nothing was discarded")
	}
	r, err := s.o.Agent.Replica(ctx, guestID)
	if err != nil {
		return models.Task{}, r, err
	}
	if isTarget(a, guestID) {
		return models.Task{}, r, refused(models.ReasonInUse,
			"this node is the guest's replication target; turn its replication off, or change its target, on the guest's node instead")
	}
	t, err := s.o.Agent.DiscardReplica(ctx, guestID)
	return t, r, err
}
