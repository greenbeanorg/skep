package lease

import (
	"context"
	"sync"
	"time"
)

// Raft is what a granter reads of its node, each from memory.
type Raft interface {
	// Leading returns the term this node leads in and whose barrier it has
	// passed. ok is false when it does not lead, or has not passed it.
	Leading() (term uint64, ok bool)
	// Voters is the voters of the latest configuration, committed or not.
	Voters() []string
	// CommitIndex is the library's commit index.
	CommitIndex() uint64
}

// Confirmation is a voter's answer to lease-confirm: its term at the moment
// it answered, and whether it knows the asking node as the leader.
type Confirmation struct {
	Term   uint64
	Leader bool
}

// Outcome is what became of a request.
type Outcome struct {
	Grant Grant
	Err   error
}

// Request is one node's queued renewal. Its outcome comes once.
type Request struct {
	done chan Outcome
}

// Done is the request's outcome.
func (r *Request) Done() <-chan Outcome { return r.done }

// Granter is the leader's queue of requests and its rounds, one at a time.
type Granter struct {
	self string
	raft Raft

	mu    sync.Mutex
	queue []*Request
	wake  chan struct{}
}

// NewGranter returns the granter of the node self.
func NewGranter(self string, raft Raft) *Granter {
	return &Granter{self: self, raft: raft, wake: make(chan struct{}, 1)}
}

// Ask queues a request that has arrived. Only a round that starts later can
// grant it.
func (g *Granter) Ask() *Request {
	r := &Request{done: make(chan Outcome, 1)}
	g.mu.Lock()
	g.queue = append(g.queue, r)
	g.mu.Unlock()
	select {
	case g.wake <- struct{}{}:
	default:
	}
	return r
}

// Round is one round of confirmation.
type Round struct {
	term     uint64
	requests []*Request
	// ask is the voters to ask, this node left out; open those that have
	// not answered; yes the answers that count; need the majority.
	ask    []string
	open   map[string]bool
	yes    int
	need   int
	higher bool
}

// Start starts a round for every request that is queued, or returns nil
// when there is none or this node cannot grant; the requests are answered
// then. The caller sends each of Ask's voters a new lease-confirm with
// Term after Start has returned: no answer to an older one may reach
// Answer.
func (g *Granter) Start() *Round {
	g.mu.Lock()
	reqs := g.queue
	g.queue = nil
	g.mu.Unlock()
	if len(reqs) == 0 {
		return nil
	}
	term, ok := g.raft.Leading()
	if !ok {
		answer(reqs, Outcome{Err: &Error{Reason: NoLeader, Message: "this node does not lead the cluster"}})
		return nil
	}
	r := &Round{term: term, requests: reqs, open: map[string]bool{}}
	voters := g.raft.Voters()
	r.need = len(voters)/2 + 1
	for _, v := range voters {
		if v == g.self {
			r.yes++ // made good by Finish's last look
			continue
		}
		r.ask, r.open[v] = append(r.ask, v), true
	}
	return r
}

// Term is the term of the round's requests.
func (r *Round) Term() uint64 { return r.term }

// Ask is the voters to ask.
func (r *Round) Ask() []string { return r.ask }

// Answer takes a voter's answer to this round's request; answered is false
// when none came. A second answer of a voter changes nothing.
func (r *Round) Answer(voter string, c Confirmation, answered bool) {
	if !r.open[voter] {
		return
	}
	delete(r.open, voter)
	switch {
	case !answered:
	case c.Term > r.term:
		r.higher = true
	case c.Term == r.term && c.Leader:
		r.yes++
	}
}

// Over reports whether the round's result is known: a majority has
// confirmed the term, none can any more, or a voter has a higher term.
func (r *Round) Over() bool {
	return r.higher || r.yes >= r.need || r.yes+len(r.open) < r.need
}

// Finish answers the round's requests. The commit index is read before the
// last look at the leadership, so that it is the index of a node that still
// led in the round's term afterwards.
func (g *Granter) Finish(r *Round) {
	if r.higher || r.yes < r.need {
		answer(r.requests, Outcome{Err: &Error{Reason: NoMajority, Message: "the leader could not confirm with a majority of the voters that it still leads"}})
		return
	}
	commit := g.raft.CommitIndex()
	if term, ok := g.raft.Leading(); !ok || term != r.term {
		answer(r.requests, Outcome{Err: &Error{Reason: NoLeader, Message: "this node lost the leadership"}})
		return
	}
	answer(r.requests, Outcome{Grant: Grant{Length: Length, Term: r.term, CommitIndex: commit}})
}

func answer(reqs []*Request, o Outcome) {
	for _, r := range reqs {
		r.done <- o
	}
}

// Confirm sends one voter a new lease-confirm and returns its answer. ctx
// ends at the answer's limit.
type Confirm func(ctx context.Context, voter string, term uint64) (Confirmation, error)

// Run runs the rounds until ctx ends. It has a goroutine of its own.
func (g *Granter) Run(ctx context.Context, confirm Confirm) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-g.wake:
		}
		gap := time.NewTimer(RoundGap)
		if r := g.Start(); r != nil {
			g.round(ctx, r, confirm)
		}
		select {
		case <-ctx.Done():
			gap.Stop()
			return
		case <-gap.C:
		}
	}
}

// round asks the voters and finishes the round as soon as its result is
// known: a voter that does not answer costs a healthy cluster no time. Its
// call ends by itself at the answer's limit.
func (g *Granter) round(ctx context.Context, r *Round, confirm Confirm) {
	type reply struct {
		voter string
		c     Confirmation
		err   error
	}
	replies := make(chan reply, len(r.ask))
	for _, v := range r.ask {
		go func() {
			cctx, cancel := context.WithTimeout(ctx, ConfirmLimit)
			defer cancel()
			c, err := confirm(cctx, v, r.term)
			replies <- reply{v, c, err}
		}()
	}
	limit := time.NewTimer(ConfirmLimit)
	defer limit.Stop()
	for !r.Over() {
		select {
		case a := <-replies:
			r.Answer(a.voter, a.c, a.err == nil)
		case <-limit.C:
			for _, v := range r.ask {
				r.Answer(v, Confirmation{}, false)
			}
		}
	}
	g.Finish(r)
}
