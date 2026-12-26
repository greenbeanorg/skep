package service

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/lease"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
)

// The node's lease (ADR 0014 B1 to B3, amendment 12). Package lease holds
// the logic; this file connects it to Raft, to the peers and to the socket.

// leaseLevel is the feature level from which nodes hold leases.
const leaseLevel = 2

// codeNoMajority is the leader's answer when its round found no majority.
const codeNoMajority = "no_majority"

// LeaseRenewRequest is lease-renew's body. The node is the calling key's.
type LeaseRenewRequest struct{}

// LeaseRenewAnswer is a grant.
type LeaseRenewAnswer struct {
	LengthMS    int64  `json:"length_ms"`
	Term        uint64 `json:"term"`
	CommitIndex uint64 `json:"commit_index"`
}

// LeaseConfirmRequest is lease-confirm's body: the sender's term.
type LeaseConfirmRequest struct {
	Term uint64 `json:"term"`
}

// LeaseConfirmAnswer is a voter's answer: its term now, and whether it
// knows the caller as the leader.
type LeaseConfirmAnswer struct {
	Term   uint64 `json:"term"`
	Leader bool   `json:"leader"`
}

// leaseRaft is what the granter reads, from memory.
type leaseRaft struct{ s *Service }

// Leading implements lease.Raft: the rule of notLeader.
func (r leaseRaft) Leading() (uint64, bool) {
	st := r.s.getStore()
	if st == nil || !st.IsLeader() {
		return 0, false
	}
	term := st.Term()
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return term, r.s.barrierTerm == term
}

// Voters implements lease.Raft.
func (r leaseRaft) Voters() []string {
	servers, err := r.s.getStore().Servers()
	if err != nil {
		return nil // no majority can be reached
	}
	var out []string
	for _, sv := range servers {
		if sv.Voter {
			out = append(out, sv.ID)
		}
	}
	return out
}

// CommitIndex implements lease.Raft.
func (r leaseRaft) CommitIndex() uint64 { return r.s.getStore().Stats().CommitIndex }

// confirmLease sends one voter a new lease-confirm.
func (s *Service) confirmLease(ctx context.Context, voter string, term uint64) (lease.Confirmation, error) {
	m, ok := s.machine.Member(voter)
	if !ok || m.Address == "" {
		return lease.Confirmation{}, errors.New("the voter " + voter + " has no usable member entry")
	}
	var a LeaseConfirmAnswer
	if err := s.callMember(ctx, m, raftnet.OpLeaseConfirm, LeaseConfirmRequest{Term: term}, &a); err != nil {
		return lease.Confirmation{}, err
	}
	return lease.Confirmation{Term: a.Term, Leader: a.Leader}, nil
}

// handleLeaseConfirm answers from memory, also on a node whose state
// machine is stopped or behind.
func (s *Service) handleLeaseConfirm(from raftnet.Peer, body json.RawMessage) (any, error) {
	var req LeaseConfirmRequest
	if err := strictJSON(body, &req); err != nil || req.Term == 0 {
		return nil, &raftnet.PeerError{Code: raftnet.CodeInvalidRequest, Message: "the lease-confirm request is not valid"}
	}
	st := s.getStore()
	if st == nil || s.isRemoved() {
		return nil, &raftnet.PeerError{Code: raftnet.CodeUnavailable, Message: "this node was removed from the cluster"}
	}
	leader, _ := st.Leader()
	return LeaseConfirmAnswer{Term: st.Term(), Leader: leader == from.NodeID}, nil
}

// handleLeaseRenew answers a member's renewal on the leader. received was
// read before anything else was done with the request.
func (s *Service) handleLeaseRenew(ctx context.Context, received lease.Mono, from raftnet.Peer, body json.RawMessage) (any, error) {
	var req LeaseRenewRequest
	if err := strictJSON(body, &req); err != nil {
		return nil, &raftnet.PeerError{Code: raftnet.CodeInvalidRequest, Message: "the lease-renew request is not valid"}
	}
	g, err := s.grantLease(ctx, received, from.NodeID)
	if err != nil {
		return nil, err
	}
	return LeaseRenewAnswer{LengthMS: g.Length.Milliseconds(), Term: g.Term, CommitIndex: g.CommitIndex}, nil
}

// grantLease is the leader's answer to a renewal of a node, its own
// included: refused at once when it cannot grant, otherwise what the next
// round comes to. Its error is a *raftnet.PeerError.
func (s *Service) grantLease(ctx context.Context, received lease.Mono, node string) (lease.Grant, error) {
	if s.isRemoved() || s.getStore() == nil {
		return lease.Grant{}, &raftnet.PeerError{Code: raftnet.CodeUnavailable, Message: "this node was removed from the cluster"}
	}
	if hint, ok := s.notLeader(); ok {
		return lease.Grant{}, hint
	}
	view := s.machine.View()
	m, ok := memberOf(view, node)
	switch {
	case view.Stalled != nil:
		return lease.Grant{}, &raftnet.PeerError{Code: raftnet.CodeRefused, Message: "the leader's state machine is stopped"}
	case !ok || m.State != clusterstate.StateMember:
		return lease.Grant{}, &raftnet.PeerError{Code: raftnet.CodeRefused, Message: "only a member holds a lease"}
	case view.FeatureLevel < leaseLevel:
		return lease.Grant{}, &raftnet.PeerError{Code: haapi.CodeLevel, Message: haapi.LevelText}
	}
	req := s.granter.Ask()
	limit := time.NewTimer(lease.RenewLimit - s.leaseClock().Sub(received))
	defer limit.Stop()
	select {
	case o := <-req.Done():
		var e *lease.Error
		switch {
		case o.Err == nil:
			return o.Grant, nil
		case errors.As(o.Err, &e) && e.Reason == lease.NoMajority:
			return lease.Grant{}, &raftnet.PeerError{Code: codeNoMajority, Message: e.Message}
		}
		return lease.Grant{}, &raftnet.PeerError{Code: raftnet.CodeUnavailable, Message: o.Err.Error()}
	case <-limit.C:
		// The caller has given up by now: it began before received.
		return lease.Grant{}, &raftnet.PeerError{Code: codeNoMajority, Message: "no round ended within the renewal's limit"}
	case <-ctx.Done():
		return lease.Grant{}, &raftnet.PeerError{Code: raftnet.CodeUnavailable, Message: "the renewal was ended"}
	}
}

// leaseNode is this node for its lease's holder.
type leaseNode struct{ s *Service }

// Member implements lease.Node.
func (n leaseNode) Member() lease.Reason {
	s := n.s
	st := s.getStore()
	if s.isRemoved() || st == nil {
		return lease.Removed
	}
	if s.joinState() != nil {
		return lease.Joining
	}
	view := s.machine.View()
	if view.FeatureLevel >= leaseLevel {
		return ""
	}
	if st.Stats().CommitIndex == 0 {
		return lease.Starting // the state may be an old one, or none
	}
	return lease.Level
}

// Leader implements lease.Node.
func (n leaseNode) Leader() string {
	st := n.s.getStore()
	if st == nil {
		return ""
	}
	id, _ := st.Leader()
	return id
}

// Renew implements lease.Node.
func (n leaseNode) Renew(ctx context.Context) (lease.Grant, error) {
	s := n.s
	if s.getStore().IsLeader() {
		g, err := s.grantLease(ctx, s.leaseClock(), s.cfg.NodeID)
		var pe *raftnet.PeerError
		if errors.As(err, &pe) {
			return g, &lease.Error{Reason: leaseReason(pe.Code), Message: pe.Message}
		}
		return g, err
	}
	var a LeaseRenewAnswer
	if err := s.toLeader(ctx, raftnet.OpLeaseRenew, LeaseRenewRequest{}, &a); err != nil {
		var oe *localapi.OpError
		if errors.As(err, &oe) {
			return lease.Grant{}, &lease.Error{Reason: leaseReason(oe.Code), Message: oe.Message}
		}
		return lease.Grant{}, err
	}
	if a.LengthMS <= 0 || a.LengthMS > lease.Length.Milliseconds() {
		// Checked before the conversion, which could overflow.
		return lease.Grant{}, &lease.Error{Reason: lease.Refused, Message: "the leader granted a length that is not valid"}
	}
	return lease.Grant{Length: time.Duration(a.LengthMS) * time.Millisecond, Term: a.Term, CommitIndex: a.CommitIndex}, nil
}

// leaseReason maps the code of a failed renewal.
func leaseReason(code string) lease.Reason {
	switch code {
	case codeNoMajority:
		return lease.NoMajority
	case haapi.CodeLevel:
		return lease.Level
	case raftnet.CodeForbidden, raftnet.CodeRefused, raftnet.CodeInvalidRequest:
		return lease.Refused
	}
	return lease.NoLeader
}

// heldLease is this node's lease now, or why there is none. What the node
// is counts before what the holder still has.
func (s *Service) heldLease() (lease.Lease, lease.Mono, lease.Reason) {
	now := s.leaseClock()
	if why := (leaseNode{s}).Member(); why != "" {
		return lease.Lease{}, now, why
	}
	l, why := s.holder.Held(now)
	return l, now, why
}

// Lease implements localapi.Backend. It never waits.
func (s *Service) Lease(context.Context) haapi.Lease {
	a := haapi.Lease{NodeID: s.cfg.NodeID, LengthMS: lease.Length.Milliseconds()}
	if r := s.removedRecord(); r != nil {
		a.ClusterID = r.ClusterID
	} else if js := s.joinState(); js != nil {
		a.ClusterID = js.Admission.ClusterID
	} else {
		view := s.machine.View()
		a.ClusterID, a.FeatureLevel = view.ClusterID, view.FeatureLevel
	}
	l, now, why := s.heldLease()
	if why != "" {
		a.Reason, a.Message = string(why), haapi.LeaseReasons[string(why)]
		return a
	}
	a.Held, a.RemainingMS = true, l.Until.Sub(now).Milliseconds()
	return a
}

// leaseCovered is the first half of ha-read's confirmed (D8): the node
// holds a lease now, and its library's commit and applied indexes are at or
// above the lease's. The state is read after it.
func (s *Service) leaseCovered(st Store) bool {
	l, _, why := s.heldLease()
	if why != "" {
		return false
	}
	stats := st.Stats()
	return l.Covers(stats.CommitIndex, stats.AppliedIndex)
}
