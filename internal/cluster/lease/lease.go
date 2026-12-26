// Package lease holds the node's lease (ADR 0014 B1 to B3, amendment 12):
// the holder, which is one node's lease and its renewals; the granter,
// which is the leader's queue of requests and its rounds of confirmation;
// and a voter's answer to such a round.
//
// Every comparison of times is between two readings of one process's Clock,
// which cannot carry a wall-clock time. No time crosses a process or a
// node: a grant is a length.
//
// Why a lease is sound (B2): the holder counts from a moment before it sent
// its request, the leader starts the round after the request arrived, and a
// majority of the latest configuration's voters answers "my term is still
// yours" to requests sent in that round. A newer leader needs a majority
// whose term is higher, so its election comes after the round began, and
// the lease ends less than one length after that election. raft's
// VerifyLeader is not used: it counts answers to requests that were already
// in flight.
package lease

import (
	"time"
)

// The numbers of ADR 0014 B3. None is a setting.
const (
	// RenewEvery is R: a node renews this long after the start of its last
	// granted renewal.
	RenewEvery = 5 * time.Second
	// Length is L: the length of a grant, and the longest a holder accepts.
	Length = 35 * time.Second
	// RenewLimit is C: one renewal, its round included. An answer that
	// comes later is thrown away.
	RenewLimit = 3 * time.Second
	// ConfirmLimit is how long one voter's answer is waited for.
	ConfirmLimit = 2 * time.Second
	// RoundGap is the shortest time between the starts of two rounds.
	RoundGap = 250 * time.Millisecond
	// RetryAfter is the wait after a renewal that failed.
	RetryAfter = time.Second
)

// Mono is a reading of a Clock: the time since an arbitrary moment of this
// process. It is no time.Time, so that it can neither lose its monotonic
// reading nor be compared with a wall-clock time.
type Mono time.Duration

// Add returns m + d.
func (m Mono) Add(d time.Duration) Mono { return m + Mono(d) }

// Sub returns m - o.
func (m Mono) Sub(o Mono) time.Duration { return time.Duration(m - o) }

// Clock reads the time.
type Clock func() Mono

// NewClock returns a clock over now, which must keep its monotonic reading,
// as time.Now does. nil is time.Now.
func NewClock(now func() time.Time) Clock {
	if now == nil {
		now = time.Now
	}
	start := now()
	return func() Mono { return Mono(now().Sub(start)) }
}

// Grant is the leader's answer to a renewal.
type Grant struct {
	Length time.Duration
	// Term is the leader's term.
	Term uint64
	// CommitIndex is the leader's commit index, read after the request
	// arrived: everything any node had applied when the granting round
	// started is at or below it.
	CommitIndex uint64
}

// Reason says why a node holds no lease, or why a renewal failed.
type Reason string

// The reasons.
const (
	// Starting: no renewal has ended since the process started.
	Starting Reason = "starting"
	// Level: the cluster's feature level is below 2.
	Level Reason = "level"
	// Joining and Removed: this node is no member.
	Joining Reason = "joining"
	Removed Reason = "removed"
	// NoLeader: no leader is known, or it did not answer.
	NoLeader Reason = "no_leader"
	// NoMajority: the leader could not confirm that it leads.
	NoMajority Reason = "no_majority"
	// Refused: the leader refused, or does not know the operation (an older
	// build).
	Refused Reason = "refused"
)

// Error is a renewal that failed, with its reason.
type Error struct {
	Reason  Reason
	Message string
}

func (e *Error) Error() string { return e.Message }
