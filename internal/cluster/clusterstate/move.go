package clusterstate

import (
	"encoding/json"
	"maps"
	"regexp"
)

// A planned move (ADR 0014 A7, B11; step 9b-1a, D1 to D5): three feature
// level 2 entry types. guest.moving marks a move under way and ends it;
// guest.owner moves the guest's ownership to the replication target in one
// entry; guest.activated says the new owner's agent made the guest of its
// replica. guest.owner and guest.moving ended aborted of one move each need
// the move under way with that move_id and the owner still its origin, and
// each, applied, ends one of the two conditions: whichever Raft applies
// first makes the other refused, on every node alike (B9, B16.4).
const (
	TypeGuestMoving    = "guest.moving"
	TypeGuestOwner     = "guest.owner"
	TypeGuestActivated = "guest.activated"
)

// Phases and results of guest.moving (D1).
const (
	MovePhaseStarted = "started"
	MovePhaseEnded   = "ended"
	MoveCompleted    = "completed"
	MoveAborted      = "aborted"
	// OwnerReasonMove is guest.owner's only reason in this step.
	OwnerReasonMove = "move"
)

// CodeMoving is the refusal code of an entry refused because the guest is
// moving or its activation is pending (D5).
const CodeMoving = "moving"

// moveDetailRE is guest.moving ended's detail: a reason code (D1).
var moveDetailRE = regexp.MustCompile(`^[a-z0-9_]{0,64}$`)

// replicationNameRE is a replication snapshot's short name (hostops's
// ParseReplicationName; clusterstate does not import hostops).
var replicationNameRE = regexp.MustCompile(`^skep-repl-[1-9][0-9]{0,12}$`)

// GuestMoving is the data of guest.moving, version 1. Started carries To and
// WasRunning; ended carries Result and Detail.
type GuestMoving struct {
	GuestID    string `json:"guest_id"`
	MoveID     string `json:"move_id"`
	Phase      string `json:"phase"`
	To         string `json:"to,omitempty"`
	WasRunning bool   `json:"was_running,omitempty"`
	Result     string `json:"result,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// GuestOwner is the data of guest.owner, version 1 (D2).
type GuestOwner struct {
	GuestID string `json:"guest_id"`
	From    string `json:"from"`
	To      string `json:"to"`
	Reason  string `json:"reason"`
	MoveID  string `json:"move_id"`
	Base    string `json:"base"`
}

// GuestActivated is the data of guest.activated, version 1 (D3).
type GuestActivated struct {
	GuestID string `json:"guest_id"`
	MoveID  string `json:"move_id"`
}

// Moving is a move under way (D1).
type Moving struct {
	MoveID     string `json:"move_id"`
	From       string `json:"from"`
	To         string `json:"to"`
	WasRunning bool   `json:"was_running"`
	Index      uint64 `json:"index"`
}

// Activation is an activation pending on the guest's new owner (D2).
type Activation struct {
	MoveID string `json:"move_id"`
	Base   string `json:"base"`
	Index  uint64 `json:"index"`
}

// LastMove is the last move's outcome (D1).
type LastMove struct {
	MoveID     string `json:"move_id"`
	From       string `json:"from"`
	To         string `json:"to"`
	WasRunning bool   `json:"was_running"`
	Result     string `json:"result"`
	Detail     string `json:"detail,omitempty"`
	Index      uint64 `json:"index"`
}

// Busy reports whether the guest is moving or its activation is pending.
func (g GuestSettings) Busy() bool { return g.Moving != nil || g.Activation != nil }

// applyMoving applies guest.moving version 1 (D1).
func (s *state) applyMoving(e Entry, index uint64) (change, error) {
	var d GuestMoving
	if err := decodeOrStall(e, &d); err != nil {
		return change{}, err
	}
	g, ok := s.guests[d.GuestID]
	if !ok {
		return change{}, refuse(CodeInvalid, "guest %s does not exist", d.GuestID)
	}
	if !ValidNodeID(d.MoveID) {
		return change{}, refuse(CodeInvalid, "a move needs a move_id that is a lower-case UUID")
	}
	cur := s.settings[d.GuestID]
	out := cur
	out.GuestID = d.GuestID
	switch d.Phase {
	case MovePhaseStarted:
		if d.Result != "" || d.Detail != "" {
			return change{}, refuse(CodeInvalid, "a started move takes no result or detail")
		}
		if g.Owner != e.Origin {
			return change{}, refuse(CodeNotOwner, "the guest %s belongs to node %s, not to the writer %s", d.GuestID, s.holderName(g.Owner), e.Origin)
		}
		if cur.Replication == nil || cur.Replication.Target != d.To {
			return change{}, refuse(CodeInvalid, "node %s is not the replication target of guest %s", d.To, d.GuestID)
		}
		if s.members[d.To].State != StateMember {
			return change{}, refuse(CodeInvalid, "the target %s is not a member in state member", d.To)
		}
		if r, ok := findReady(cur.ReplicaReady, d.To); !ok || !r.Ready || len(r.MissingBridges) > 0 {
			return change{}, refuse(CodeInvalid, "the target's replica of guest %s is not ready, or a bridge of the guest is missing there", d.GuestID)
		}
		if cur.Busy() {
			return change{}, refuse(CodeMoving, "guest %s is already moving or its activation is pending", d.GuestID)
		}
		out.Moving = &Moving{MoveID: d.MoveID, From: g.Owner, To: d.To, WasRunning: d.WasRunning, Index: index}
	case MovePhaseEnded:
		if d.To != "" || d.WasRunning {
			return change{}, refuse(CodeInvalid, "an ended move takes no target or was_running")
		}
		if !moveDetailRE.MatchString(d.Detail) {
			return change{}, refuse(CodeInvalid, "a move's detail is a reason code of at most 64 characters of a-z, 0-9 and _")
		}
		m := cur.Moving
		if m == nil || m.MoveID != d.MoveID {
			return change{}, refuse(CodeInvalid, "no move %s of guest %s is under way", d.MoveID, d.GuestID)
		}
		switch d.Result {
		case MoveAborted:
			if g.Owner != m.From || e.Origin != m.From {
				return change{}, refuse(CodeNotOwner, "a move is aborted only by its origin %s while it owns the guest", s.holderName(m.From))
			}
		case MoveCompleted:
			if g.Owner != m.To || e.Origin != m.To || cur.Activation != nil {
				return change{}, refuse(CodeInvalid, "a move is completed only by its new owner %s once the activation is done", s.holderName(m.To))
			}
		default:
			return change{}, refuse(CodeInvalid, "a move's result is completed or aborted, not %q", d.Result)
		}
		out.Moving = nil
		out.LastMove = &LastMove{MoveID: m.MoveID, From: m.From, To: m.To, WasRunning: m.WasRunning, Result: d.Result, Detail: d.Detail, Index: index}
	default:
		return change{}, refuse(CodeInvalid, "a move's phase is started or ended, not %q", d.Phase)
	}
	s.setSettings(out)
	return change{}, nil
}

// applyOwner applies guest.owner version 1 (D2): the one entry that moves
// a guest's ownership.
func (s *state) applyOwner(e Entry, index uint64) (change, error) {
	var d GuestOwner
	if err := decodeOrStall(e, &d); err != nil {
		return change{}, err
	}
	g, ok := s.guests[d.GuestID]
	if !ok {
		return change{}, refuse(CodeInvalid, "guest %s does not exist", d.GuestID)
	}
	if d.Reason != OwnerReasonMove {
		return change{}, refuse(CodeInvalid, "an owner change's reason is move, not %q", d.Reason)
	}
	if !replicationNameRE.MatchString(d.Base) {
		return change{}, refuse(CodeInvalid, "the base %q is not a replication snapshot's name", d.Base)
	}
	if g.Owner != d.From || e.Origin != d.From {
		return change{}, refuse(CodeNotOwner, "the guest %s belongs to node %s; the owner change is written by its owner", d.GuestID, s.holderName(g.Owner))
	}
	if s.members[d.To].State != StateMember || d.To == d.From {
		return change{}, refuse(CodeInvalid, "the new owner %s is not another member in state member", d.To)
	}
	cur := s.settings[d.GuestID]
	if r, ok := findReady(cur.ReplicaReady, d.To); !ok || !r.Ready {
		return change{}, refuse(CodeInvalid, "the replica of guest %s on %s is not ready", d.GuestID, s.holderName(d.To))
	}
	if m := cur.Moving; m == nil || m.MoveID != d.MoveID || m.From != d.From || m.To != d.To {
		return change{}, refuse(CodeInvalid, "no move %s of guest %s from %s to %s is under way", d.MoveID, d.GuestID, d.From, d.To)
	}
	// The inventory's guest map is copied before it changes.
	guests := maps.Clone(s.guests)
	g.Owner = d.To
	guests[d.GuestID] = g
	s.guests, s.guestsIndex = guests, index
	out := cur
	out.GuestID = d.GuestID
	out.Activation = &Activation{MoveID: d.MoveID, Base: d.Base, Index: index}
	interval := int64(0)
	if cur.Replication != nil {
		interval = cur.Replication.IntervalS
	}
	out.Replication = &Replication{Target: d.From, IntervalS: interval}
	out.ReplicaReady = nil
	s.setSettings(out)
	return change{}, nil
}

// applyActivated applies guest.activated version 1 (D3).
func (s *state) applyActivated(e Entry) (change, error) {
	var d GuestActivated
	if err := decodeOrStall(e, &d); err != nil {
		return change{}, err
	}
	g, ok := s.guests[d.GuestID]
	if !ok || g.Owner != e.Origin {
		return change{}, refuse(CodeNotOwner, "the writer does not own guest %s", d.GuestID)
	}
	cur := s.settings[d.GuestID]
	if cur.Activation == nil || cur.Activation.MoveID != d.MoveID {
		return change{}, refuse(CodeInvalid, "no activation of move %s of guest %s is pending", d.MoveID, d.GuestID)
	}
	out := cur
	out.Activation = nil
	s.setSettings(out)
	return change{}, nil
}

func findReady(list []ReplicaReady, target string) (ReplicaReady, bool) {
	for _, r := range list {
		if r.Target == target {
			return r, true
		}
	}
	return ReplicaReady{}, false
}

// describeMove fills the audit's move fields of a move entry from the entry
// and the state before it (D6): the move, the two nodes.
func (s state) describeMove(e Entry, a *AuditEntry) {
	switch e.Type {
	case TypeGuestMoving:
		var d GuestMoving
		if json.Unmarshal(e.Data, &d) != nil {
			return
		}
		a.MoveID, a.MoveResult = d.MoveID, d.Result
		if d.Phase == MovePhaseStarted {
			a.MoveFrom, a.MoveTo = e.Origin, d.To
		} else if m := s.settings[d.GuestID].Moving; m != nil && m.MoveID == d.MoveID {
			a.MoveFrom, a.MoveTo = m.From, m.To
		}
	case TypeGuestOwner:
		var d GuestOwner
		if json.Unmarshal(e.Data, &d) == nil {
			a.MoveID, a.MoveFrom, a.MoveTo = d.MoveID, d.From, d.To
		}
	case TypeGuestActivated:
		var d GuestActivated
		if json.Unmarshal(e.Data, &d) == nil {
			a.MoveID = d.MoveID
			if m := s.settings[d.GuestID].Moving; m != nil {
				a.MoveFrom, a.MoveTo = m.From, m.To
			}
		}
	}
}
