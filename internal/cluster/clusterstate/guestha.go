package clusterstate

// guest.ha (ADR 0014 A8, B4, B9, amendment 13): whether a guest is highly
// available. A feature level 2 entry written by the guest's owner. The
// setting follows the guest to a new owner, and it stays on when what it
// needs is lost later (a replica, a bridge, the target): only guest.ha
// turns it off.

// TypeGuestHA turns HA on or off for a guest.
const TypeGuestHA = "guest.ha"

// Refusal codes of guest.ha, and of a guest.replication refused because HA
// is on.
const (
	CodeHAOn            = "ha_on"
	CodeNoReplication   = "no_replication"
	CodeTargetNotMember = "target_not_member"
	CodeReplicaNotReady = "replica_not_ready"
	CodeMissingBridges  = "missing_bridges"
)

// GuestHA is the data of guest.ha, version 1.
type GuestHA struct {
	GuestID string `json:"guest_id"`
	On      bool   `json:"on"`
}

// HASetting is a guest's HA setting; a guest without HA has none.
type HASetting struct {
	On bool `json:"on"`
}

// applyHA applies guest.ha version 1. Off needs only that the writer owns
// the guest and that no move is under way. On needs besides a replica that
// could be started: replication to a member, whose replica is ready and
// misses no bridge. The present value is unchanged.
func (s *state) applyHA(e Entry) (change, error) {
	var d GuestHA
	if err := decodeOrStall(e, &d); err != nil {
		return change{}, err
	}
	g, ok := s.guests[d.GuestID]
	if !ok {
		return change{}, refuse(CodeInvalid, "guest %s does not exist", d.GuestID)
	}
	if g.Owner != e.Origin {
		return change{}, refuse(CodeNotOwner, "the guest %s belongs to node %s, not to the writer %s", d.GuestID, s.holderName(g.Owner), e.Origin)
	}
	cur := s.settings[d.GuestID]
	if cur.Busy() {
		return change{}, refuse(CodeMoving, "the guest %s is moving or its activation is pending; change HA when the move has ended", d.GuestID)
	}
	if d.On == cur.HighlyAvailable() {
		return change{unchanged: true}, nil
	}
	out := cur
	out.GuestID, out.HA = d.GuestID, nil
	if d.On {
		if err := s.haReady(cur); err != nil {
			return change{}, err
		}
		out.HA = &HASetting{On: true}
	}
	s.setSettings(out)
	return change{}, nil
}

// haReady refuses a guest that no other node could start.
func (s *state) haReady(cur GuestSettings) error {
	if cur.Replication == nil {
		return refuse(CodeNoReplication, "HA needs the guest's replication to another node")
	}
	target := cur.Replication.Target
	if s.members[target].State != StateMember {
		return refuse(CodeTargetNotMember, "the replication target %s is not a member in state member", target)
	}
	r, ok := findReady(cur.ReplicaReady, target)
	if !ok || !r.Ready {
		return refuse(CodeReplicaNotReady, "the replica on %s is not ready", s.holderName(target))
	}
	if len(r.MissingBridges) > 0 {
		return refuse(CodeMissingBridges, "%s lacks bridges the guest uses", s.holderName(target))
	}
	return nil
}

// HighlyAvailable reports whether HA is on.
func (g GuestSettings) HighlyAvailable() bool { return g.HA != nil && g.HA.On }

// haKeepsTarget refuses a change of replication that would leave a guest
// with HA on without its replica: off, or another target. It is allowed
// when there is no replication, or its target is no member any more.
func (s *state) haKeepsTarget(cur GuestSettings, next *Replication) error {
	if !cur.HighlyAvailable() || cur.Replication == nil || s.members[cur.Replication.Target].State != StateMember ||
		(next != nil && next.Target == cur.Replication.Target) {
		return nil
	}
	return refuse(CodeHAOn, "HA is on for the guest: turn HA off before replication is turned off or given another target")
}
