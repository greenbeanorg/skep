package lease

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Lease is a lease as its node holds it.
type Lease struct {
	// Until is when it ends, on this process's clock.
	Until Mono
	// Term and CommitIndex are the grant's.
	Term, CommitIndex uint64
}

// Covers reports whether a node whose library shows these two indexes, read
// after the lease, holds everything that was committed when the lease's round
// started (D8). commit and applied must also agree with the state machine:
// that is the caller's rule for a current state.
func (l Lease) Covers(commit, applied uint64) bool {
	return commit >= l.CommitIndex && applied >= l.CommitIndex
}

// Holder is one node's lease. It lives in memory only: a process that
// starts holds none.
type Holder struct {
	mu    sync.Mutex
	lease Lease
	has   bool
	// reason is why the last renewal failed or none is made.
	reason Reason
	// busy says that a renewal is under way; asked is the leader the last
	// one was begun with, and next when the next is due.
	busy  bool
	asked string
	next  Mono
}

// NewHolder returns a holder without a lease, whose first renewal is due.
func NewHolder() *Holder { return &Holder{reason: Starting} }

// Attempt is one renewal under way.
type Attempt struct {
	// t0 was read before the request was sent.
	t0 Mono
}

// Due reports whether a renewal is to be begun now: none is under way, and
// its time has come or the node knows another leader than the last one it
// asked.
func (h *Holder) Due(now Mono, leader string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.busy && (now >= h.next || (leader != "" && leader != h.asked))
}

// Begin begins a renewal; now is read before anything is sent.
func (h *Holder) Begin(now Mono, leader string) Attempt {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.busy, h.asked = true, leader
	return Attempt{t0: now}
}

// End ends a renewal with the leader's grant, or with why there is none. A
// grant that came after the renewal's limit is thrown away, and one of a
// length the build does not grant is malformed.
func (h *Holder) End(a Attempt, now Mono, g Grant, why Reason) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.busy = false
	switch {
	case why != "":
	case now.Sub(a.t0) > RenewLimit:
		why = NoLeader
	case g.Length <= 0 || g.Length > Length:
		why = Refused
	}
	if why != "" {
		h.reason, h.next = why, now.Add(RetryAfter)
		return
	}
	h.next = a.t0.Add(RenewEvery)
	// Counted from t0, not from the answer's arrival.
	if until := a.t0.Add(g.Length); !h.has || until > h.lease.Until {
		h.has, h.lease = true, Lease{Until: until, Term: g.Term, CommitIndex: g.CommitIndex}
	}
}

// Drop ends the lease at once: this node is no member, or the cluster's
// level has none.
func (h *Holder) Drop(why Reason) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.has, h.lease, h.reason = false, Lease{}, why
}

// Held returns the lease if it is held at now, or why it is not.
func (h *Holder) Held(now Mono) (Lease, Reason) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.has && now < h.lease.Until {
		return h.lease, ""
	}
	return Lease{}, h.reason
}

// Node is what a holder asks of its node.
type Node interface {
	// Member returns "" when this node may hold a lease: it is a member and
	// the cluster is at level 2. Otherwise the reason. It does not wait.
	Member() Reason
	// Leader is the leader this node knows, or "".
	Leader() string
	// Renew sends one new lease-renew to the leader. ctx ends at the
	// renewal's limit. Its error is an *Error.
	Renew(ctx context.Context) (Grant, error)
}

// holderTick is how often Run looks whether a renewal is due: a new leader
// is asked at most this long after the node learned of it.
const holderTick = 100 * time.Millisecond

// Run renews the lease until ctx ends. It has a goroutine of its own: the
// service's steps can be held up for seconds.
func (h *Holder) Run(ctx context.Context, clock Clock, n Node) {
	t := time.NewTicker(holderTick)
	defer t.Stop()
	for ctx.Err() == nil {
		if why := n.Member(); why != "" {
			h.Drop(why)
		} else if leader := n.Leader(); h.Due(clock(), leader) {
			h.renew(ctx, clock, n, leader)
			continue
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

func (h *Holder) renew(ctx context.Context, clock Clock, n Node, leader string) {
	a := h.Begin(clock(), leader)
	rctx, cancel := context.WithTimeout(ctx, RenewLimit)
	defer cancel()
	g, err := n.Renew(rctx)
	var why Reason
	if err != nil {
		why = NoLeader
		var e *Error
		if errors.As(err, &e) {
			why = e.Reason
		}
	}
	h.End(a, clock(), g, why)
}
