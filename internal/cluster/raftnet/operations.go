// Package raftnet carries Raft RPCs and Skep's own node-to-node RPCs over
// mutual TLS 1.3 on port 8444, with the sender's identity checked on every
// RPC (ADR 0013 B1, "Per-RPC identity").
//
// Outbound Raft RPCs use the library's NetworkTransport over a stream layer
// whose dialler accepts only the pin of the node it means to reach.
// Inbound RPCs are served by Skep itself (net_handler.go, adapted from the
// library's net_transport.go, MPL-2.0), because NetworkTransport does not
// hand the connection to the RPC consumer.
//
// With the store package, this is the only package that imports the Raft
// library.
package raftnet

// Kind is what a key is to the node that receives a connection from it.
type Kind int

const (
	// KindNone is a key the node does not accept.
	KindNone Kind = iota
	// KindPending is the key of an admitted host that has not joined:
	// it may call the join operation and nothing else.
	KindPending
	// KindJoining is the key of a member entry in state "joining".
	KindJoining
	// KindMember is the key of a member entry in state "member", or,
	// on a node that is joining, a key from its admission or from the
	// join call's answer.
	KindMember
	// KindRemoving is the key of a member entry in state "removing"
	// (removal step 0). It keeps Raft RPCs and the status RPC while the
	// node is a server in the receiver's latest Raft configuration, and
	// nothing else.
	KindRemoving
)

func (k Kind) String() string {
	switch k {
	case KindPending:
		return "pending"
	case KindJoining:
		return "joining"
	case KindMember:
		return "member"
	case KindRemoving:
		return "removing"
	}
	return "none"
}

// Peer is a node the receiver knows by its key.
type Peer struct {
	NodeID  string
	Name    string
	Address string
	Pin     string
	// NextPin is the pin of the node's next key while it rotates (step
	// 8b-2b, D1): both pins are this node.
	NextPin string
	Kind    Kind
	// ConnPin is the pin of the key the connection actually used, filled
	// by the listener side for a Skep RPC (F5 of the 8b-2b review: Pin is
	// the member entry's pin whichever of its keys the caller presented).
	ConnPin string
}

// Pins returns the peer's pins: its pin, and its next pin while it
// rotates.
func (p Peer) Pins() []string {
	if p.NextPin != "" {
		return []string{p.Pin, p.NextPin}
	}
	return []string{p.Pin}
}

// PinObserver is told which of a node's pins a connection to or from it
// used (step 8b-2b, D1: the leader ends a rotation once it has seen the
// node use its new key). Trust may implement it.
type PinObserver interface {
	SawPin(nodeID, pin string)
}

// Operation names.
const (
	// OpRaft is every Raft RPC: AppendEntries (with the heartbeat fast
	// path), RequestVote, RequestPreVote, InstallSnapshot, TimeoutNow.
	OpRaft = "raft"
	// OpJoin is the join call (ADR 0013 B1, join command step 5).
	OpJoin = "join"
	// OpStatus is Skep's status RPC: the state machine's applied index,
	// for catch-up and the promotion rule.
	OpStatus = "status"
	// OpAdmit is "admit" passed by a member to the leader.
	OpAdmit = "admit"
	// OpWithdraw is "admit --withdraw" passed by a member to the leader.
	OpWithdraw = "withdraw"
	// OpRemove is "skep-cluster remove" passed by a member to the leader.
	OpRemove = "remove"
	// OpRemoved is the best-effort notice a member sends a removed node
	// (ADR 0013 B1, decision D11 of step 8b-2a).
	OpRemoved = "removed"
	// OpKeyAdd asks the leader to add the caller's next pin (key
	// rotation, D1 of step 8b-2b); only for the caller's own node.
	OpKeyAdd = "key-add"
	// OpKeyAbort asks the leader to end the caller's rotation keeping
	// its old key.
	OpKeyAbort = "key-abort"
	// OpClock answers the node's clock in Unix milliseconds, for the
	// clock-offset health check (D3 of step 8b-2b). It is its own
	// operation, not a field of status, so that a node of an older build
	// answers status as before and its clock reads "not known".
	OpClock = "clock"
	// OpUsersWrite is a user entry passed by a member to the leader
	// (step 8c-1, D11).
	OpUsersWrite = "users-write"
	// OpGuestsWrite is a guest entry passed by a member to the leader
	// (step 8d-1, D23). The leader sets the entry's owner from the node
	// of the key that called, never from the body.
	OpGuestsWrite = "guests-write"
	// OpSupports answers whether this build applies a given entry type
	// and version (step 8e-1, D7). A build before it answers it as an
	// unknown operation (forbidden).
	OpSupports = "supports"
	// OpAPIKey is a member's own API key registration passed to the
	// leader (step 8e-1, D8). The node is the calling key's, never the
	// body's.
	OpAPIKey = "api-key"
	// OpMaintenance is an administrator's maintenance request passed by a
	// member to the leader (step 8f-2, D8): the member it names, the actor
	// and the request ID are the body's.
	OpMaintenance = "maintenance"
	// OpFeatures answers this build's highest feature level (step 8g-1,
	// D7). A build before it answers it as an unknown operation
	// (forbidden): "does not know feature levels".
	OpFeatures = "features"
	// OpFeatureLevel is a raise of the cluster's feature level passed by a
	// member to the leader (step 8g-1, D9): the level, the actor and the
	// request ID are the body's; the origin is the calling key's node.
	OpFeatureLevel = "feature-level"
	// OpJoinLevels is the join call with the joining host's highest
	// feature level (ADR 0014 B10; step 9a-1, D5): the join call's body
	// plus max_feature_level, the join's answer. A build before it answers
	// it as an unknown operation (forbidden); the joining host then makes
	// the join call.
	OpJoinLevels = "join-levels"
	// OpHAWrite is a guest.replication, guest.replica_ready or (step 9a-3c)
	// guest.backup_job entry passed
	// by a member to the leader (ADR 0014 amendment 3; step 9a-2b, D2).
	// The leader takes the entry's origin from the calling key, never from
	// the body. A build before it answers it as an unknown operation
	// (forbidden).
	OpHAWrite = "ha-write"
	// OpLeaseRenew asks the leader for this node's lease (ADR 0014 B2,
	// amendment 12). The node is the calling key's. A build before it
	// answers it as an unknown operation (forbidden).
	OpLeaseRenew = "lease-renew"
	// OpLeaseConfirm asks a voter for its term now and whether it knows the
	// caller as the leader: the leader's round before it grants a lease.
	OpLeaseConfirm = "lease-confirm"
)

// Operation says which kinds of key may call an operation.
type Operation struct {
	Name     string
	Pending  bool
	Joining  bool
	Member   bool
	Removing bool
	// RaftServer requires, in addition, that the sender is a server in
	// the receiver's latest Raft configuration (ADR 0013 B1, rule 2).
	RaftServer bool
}

// Operations is every operation on port 8444 and who may call it. The
// tests are driven from this table, and the documentation's table is
// checked against it.
var Operations = []Operation{
	{Name: OpRaft, Joining: true, Member: true, Removing: true, RaftServer: true},
	// A joining node repeats its join call with the same operation ID
	// when the outcome was unknown, so its key keeps the operation
	// after join step 1.
	{Name: OpJoin, Pending: true, Joining: true},
	// Open to the keys the join call is open to (step 9a-1, D5).
	{Name: OpJoinLevels, Pending: true, Joining: true},
	// The joining node asks every member for its applied index, as every
	// member does, so health on every member (the joiner included) names
	// the member being waited for.
	{Name: OpStatus, Joining: true, Member: true, Removing: true},
	// Every key that may call status may ask for the clock.
	{Name: OpClock, Joining: true, Member: true, Removing: true},
	// A member rotates its own key; the leader checks that the node is
	// the key's.
	{Name: OpKeyAdd, Member: true},
	{Name: OpKeyAbort, Member: true},
	{Name: OpAdmit, Member: true},
	{Name: OpWithdraw, Member: true},
	{Name: OpRemove, Member: true},
	// On a joining node the admission's and the answer's keys are
	// member keys, so a member can tell a joining node it was removed.
	{Name: OpRemoved, Member: true},
	{Name: OpUsersWrite, Member: true},
	{Name: OpGuestsWrite, Member: true},
	// Every key that may call status may ask what this build supports.
	{Name: OpSupports, Joining: true, Member: true, Removing: true},
	{Name: OpAPIKey, Member: true},
	{Name: OpMaintenance, Member: true},
	// Every key that may call status may ask for the feature level.
	{Name: OpFeatures, Joining: true, Member: true, Removing: true},
	{Name: OpFeatureLevel, Member: true},
	{Name: OpHAWrite, Member: true},
	{Name: OpLeaseRenew, Member: true},
	{Name: OpLeaseConfirm, Member: true},
}

// Allowed reports whether a key of this kind may call the operation. An
// unknown operation is never allowed.
func Allowed(op string, k Kind) (Operation, bool) {
	for _, o := range Operations {
		if o.Name != op {
			continue
		}
		switch k {
		case KindPending:
			return o, o.Pending
		case KindJoining:
			return o, o.Joining
		case KindMember:
			return o, o.Member
		case KindRemoving:
			return o, o.Removing
		}
		return o, false
	}
	return Operation{}, false
}

// Trust is what the transport asks about keys. The service implements it
// from the applied membership, the applied-membership file, the admission
// of a joining node and the Raft configuration.
type Trust interface {
	// ByPin returns the node a key belongs to now. A pending key whose
	// expiry time has passed by this node's clock is not returned.
	ByPin(pin string) (Peer, bool)
	// ByAddress returns the node the dialler expects at an address:
	// only joining and member kinds.
	ByAddress(address string) (Peer, bool)
	// RaftServer reports whether the node is a server in the latest Raft
	// configuration, or, on a node that is joining and not yet listed in
	// its own applied membership, whether it is a node of its admission.
	// heartbeat says the RPC is on the heartbeat fast path, where a
	// cached configuration (at most CacheAge old) is used so that the
	// fast path never waits for the Raft main loop.
	RaftServer(nodeID string, heartbeat bool) bool
}
