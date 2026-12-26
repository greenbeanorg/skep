// Package ha is the root agent's part of high availability (ADR 0014 B1,
// amendment 12). So far it is the keeper: it asks this node's skep-cluster
// for the node's lease every second and keeps a deadline of its own.
// Nothing acts on the deadline yet.
package ha

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/lease"
	"github.com/greenbeanorg/skep/internal/cluster/rootapi"
)

// AskEvery is how often the keeper asks (Q in ADR 0014 B3).
const AskEvery = time.Second

// The keeper's own reasons, beside skep-cluster's (haapi.LeaseReasons).
const (
	// ReasonNotAsked: no answer has come since the agent started.
	ReasonNotAsked = "not_asked"
	// ReasonNoAnswer: skep-cluster gives no answer, and the deadline of the
	// last one has passed.
	ReasonNoAnswer = "no_answer"
	// ReasonNotBelieved: the server of the socket is not skep-cluster's
	// account, or its answer is not valid.
	ReasonNotBelieved = "not_believed"
)

// Source answers the node's lease (*rootapi.Client).
type Source interface {
	Lease(ctx context.Context) (haapi.Lease, error)
}

// State is what the keeper has now.
type State struct {
	Held        bool  `json:"held"`
	RemainingMS int64 `json:"remaining_ms"`
	// Reason says why the lease is not held; empty when it is.
	Reason string `json:"reason"`
	// LastAnswerAt is when the last answer that was believed came, by the
	// wall clock, to be read by people; nothing is computed from it.
	LastAnswerAt *time.Time `json:"last_answer_at"`
	ClusterID    string     `json:"cluster_id"`
}

// Keeper keeps the deadline.
type Keeper struct {
	src   Source
	clock lease.Clock
	log   *slog.Logger

	mu       sync.Mutex
	deadline lease.Mono
	some     bool   // a deadline was ever set
	reason   string // of the last request, "" after an answer "held"
	last     *time.Time
	cluster  string
	said     string // what was last logged
}

// NewKeeper returns a keeper without a deadline. clock is nil for the
// system's monotonic clock.
func NewKeeper(src Source, clock lease.Clock, log *slog.Logger) *Keeper {
	if clock == nil {
		clock = lease.NewClock(nil)
	}
	if log == nil {
		log = slog.Default()
	}
	return &Keeper{src: src, clock: clock, log: log, reason: ReasonNotAsked, said: "(nothing yet)"}
}

// Run asks every AskEvery until ctx ends, one request at a time.
func (k *Keeper) Run(ctx context.Context) {
	t := time.NewTicker(AskEvery)
	defer t.Stop()
	for {
		k.Ask(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Ask asks once. The deadline is counted from before the request; without
// a believed answer it stays as it is and passes.
func (k *Keeper) Ask(ctx context.Context) {
	t0 := k.clock()
	l, err := k.src.Lease(ctx)
	if ctx.Err() != nil {
		return // the agent stops
	}
	now, wall := k.clock(), time.Now().UTC()
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case errors.Is(err, rootapi.ErrPeer), errors.Is(err, rootapi.ErrAnswer):
		k.reason = ReasonNotBelieved
	case err != nil:
		k.reason = ReasonNoAnswer
	case l.Held:
		k.deadline, k.some, k.reason = t0.Add(time.Duration(l.RemainingMS)*time.Millisecond), true, ""
		k.last, k.cluster = &wall, l.ClusterID
	default:
		k.deadline, k.some, k.reason = now, true, l.Reason
		k.last, k.cluster = &wall, l.ClusterID
	}
	st := k.stateLocked(now)
	say := st.Reason
	if say == k.said {
		return
	}
	k.said = say
	if st.Held {
		k.log.Info("this node holds a lease", "cluster_id", st.ClusterID)
	} else {
		attrs := []any{"reason", st.Reason, "cluster_id", st.ClusterID}
		if err != nil {
			attrs = append(attrs, "error", err)
		}
		k.log.Info("this node holds no lease", attrs...)
	}
}

// State answers what the keeper has now.
func (k *Keeper) State() State {
	now := k.clock()
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.stateLocked(now)
}

func (k *Keeper) stateLocked(now lease.Mono) State {
	st := State{LastAnswerAt: k.last, ClusterID: k.cluster, Reason: k.reason}
	if left := k.deadline.Sub(now); k.some && left > 0 {
		st.Held, st.RemainingMS, st.Reason = true, left.Milliseconds(), ""
	} else if st.Reason == "" {
		st.Reason = ReasonNoAnswer // held at the last answer, and it has run out
	}
	return st
}
