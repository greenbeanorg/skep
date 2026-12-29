package lease

import (
	"container/heap"
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The lease's model (D17): the package's holders and granters over a small
// Raft, in one false time. Each node has its own clock, with its own rate.
// As a seeded random chooses, messages are lost, late and repeated, links
// are cut, processes stop for a time and go on, or start again with what
// was on disk, one whole host stands still with its clock, and voters are
// added and removed. Two conditions are checked at every moment that can
// change them:
//
//	(i)  no lease granted by an earlier leader is held later than one length
//	     (and the clocks' rate difference) after a newer leader was elected
//	     (so neither after it passed its barrier), except on a host that
//	     stood still, and there by no more than it stood still;
//	(ii) a confirmed state never lacks an entry that any node had applied
//	     when the round that granted the lease started.
//
// At the end, with every fault gone, every node holds a lease within 15 s.

const (
	second  = int64(time.Second)
	milli   = int64(time.Millisecond)
	maxRate = 500e-6 // two clocks are at most 1000 ppm apart
)

// ment is a log entry: its term, and the voters as of it (a bit set).
type ment struct {
	term   uint64
	voters uint8
}

type mevent struct {
	at  int64
	seq int
	// node is who handles it, epoch its process then; local is the clock
	// reading a timer waits for, 0 for a message.
	node, epoch int
	local       Mono
	do          func()
}

type mqueue []mevent

func (q mqueue) Len() int { return len(q) }
func (q mqueue) Less(i, j int) bool {
	return q[i].at < q[j].at || (q[i].at == q[j].at && q[i].seq < q[j].seq)
}
func (q mqueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *mqueue) Push(x any)   { *q = append(*q, x.(mevent)) }
func (q *mqueue) Pop() any     { o := *q; e := o[len(o)-1]; *q = o[:len(o)-1]; return e }

type mnode struct {
	s  *sim
	id int

	// The clock: local0 at the real time real0, then at rate. paused is
	// since when the host stands still, or -1; pausedFor what it stood
	// still before.
	rate      float64
	real0     int64
	local0    Mono
	paused    int64
	pausedFor int64

	// The process: stopped until (0: it runs); deferred is what waits.
	stopped  bool
	deferred []mevent
	epoch    int

	// On disk: the term, the vote, the log, and the snapshot's index.
	term  uint64
	voted int
	log   []ment
	snap  int
	// In memory.
	commit, applied int
	leads           bool
	leader          int
	barrier         uint64
	votes           uint8
	match           []int
	acked           []int64
	heard           Mono
	patience        time.Duration

	// The lease.
	h         *Holder
	g         *Granter
	open      int // the attempt under way, or 0
	attempts  int
	round     *Round
	roundID   int
	roundAt   Mono
	finishing bool
	asks      []mask
	// proof is what the lease held now rests on.
	proof mproof
}

// mask is a renewal that waits at a leader.
type mask struct {
	req         *Request
	from, epoch int
	end         func(g Grant, why Reason, known int)
}

type mproof struct {
	until     Mono
	known     int   // the highest index any node had committed at the round's start
	pausedFor int64 // the holder's pauses at t0
}

type sim struct {
	seed   int64
	rng    *rand.Rand
	now    int64
	seq    int
	q      mqueue
	nodes  []*mnode
	cut    [5][5]bool
	slow   float64
	loss   float64
	stall  float64 // how often a process stalls between two steps
	often  int64   // the longest time between two faults
	faults bool
	// known is the highest index any node has committed; truth the entries.
	known int
	truth []ment
	// elected and passed are when the leader of each term was elected and
	// passed its barrier.
	elected, passed map[uint64]int64
	fail            string
	grants, overlap int
	confirmed       int
	confirmedNo     int
	trace           []string
	verbose         bool
}

func (s *sim) note(f string, a ...any) {
	if s.verbose {
		s.trace = append(s.trace, fmt.Sprintf("%9.4f ", float64(s.now)/1e9)+fmt.Sprintf(f, a...))
	}
}

func (s *sim) failf(f string, a ...any) {
	if s.fail == "" {
		s.fail = fmt.Sprintf("at %.4f s: ", float64(s.now)/1e9) + fmt.Sprintf(f, a...)
	}
}

func (n *mnode) clock() Mono {
	at := n.s.now
	if n.paused >= 0 {
		at = n.paused
	}
	return n.local0 + Mono(float64(at-n.real0)*n.rate)
}

func (n *mnode) stoodStill() int64 {
	if n.paused >= 0 {
		return n.pausedFor + n.s.now - n.paused
	}
	return n.pausedFor
}

func (s *sim) push(e mevent) {
	s.seq++
	e.seq = s.seq
	heap.Push(&s.q, e)
}

// after runs do on n when its clock has gone on by d.
func (n *mnode) after(d time.Duration, do func()) {
	n.s.push(mevent{at: n.s.now + int64(float64(d)/n.rate) + 1, node: n.id, epoch: n.epoch, local: n.clock().Add(d), do: do})
}

// a short stall between two steps of a process.
func (n *mnode) soon(do func()) {
	d := time.Duration(n.s.rng.Int63n(200_000))
	if n.s.faults && n.s.rng.Float64() < n.s.stall {
		d = time.Duration(n.s.rng.Int63n(2 * second))
	}
	n.after(d, do)
}

// send delivers do at node to, unless the network loses it.
func (n *mnode) send(to int, do func()) {
	s := n.s
	t := s.nodes[to]
	if to == n.id {
		n.soon(do)
		return
	}
	times := 1
	if s.faults {
		if s.rng.Float64() < s.loss {
			return
		}
		if s.rng.Intn(20) == 0 {
			times = 2
		}
	}
	epoch := t.epoch
	for range times {
		d := milli/5 + s.rng.Int63n(4*milli)
		if s.faults && s.rng.Float64() < s.slow {
			d = s.rng.Int63n(4 * second)
		}
		from := n.id
		s.push(mevent{at: s.now + d, node: to, epoch: epoch, do: func() {
			if !s.cut[from][to] {
				do()
			}
		}})
	}
}

// The small Raft. A message of the log carries the whole log, which shares
// its memory: an entry is never changed in place.

func (n *mnode) voters() uint8 { return n.log[len(n.log)-1].voters }

func bits(b uint8) int {
	c := 0
	for ; b != 0; b &= b - 1 {
		c++
	}
	return c
}

func (n *mnode) stepTo(term uint64) {
	if term > n.term {
		led := n.leads
		n.term, n.voted, n.leads, n.leader = term, -1, false, -1
		if led {
			n.resetPatience()
		}
	}
}

func (n *mnode) resetPatience() {
	n.heard = n.clock()
	n.patience = time.Duration(second + n.s.rng.Int63n(2*second))
	if n.leads && n.s.faults && n.s.rng.Intn(3) == 0 {
		// A leader that is slow to notice that it was deposed.
		n.patience += time.Duration(n.s.rng.Int63n(15 * second))
	}
}

func (n *mnode) raftTick() {
	defer n.after(time.Duration(400*milli+n.s.rng.Int63n(200*milli)), n.raftTick)
	me := uint8(1) << n.id
	if n.leads {
		n.sendLog()
		fresh := 0
		for i := range n.s.nodes {
			if n.voters()&(1<<i) != 0 && (i == n.id || n.s.now-n.acked[i] < int64(n.patience)) {
				fresh++
			}
		}
		if fresh <= bits(n.voters())/2 {
			n.leads, n.leader = false, -1
			n.resetPatience()
		}
		return
	}
	if n.clock().Sub(n.heard) < n.patience || n.voters()&me == 0 {
		return
	}
	if !n.s.faults && !n.electable() {
		return
	}
	n.stepTo(n.term + 1)
	n.voted, n.votes = n.id, me
	n.resetPatience()
	n.won()
	term, last := n.term, n.log[len(n.log)-1].term
	size, from := len(n.log), n.id
	for i, t := range n.s.nodes {
		if i == n.id || n.voters()&(1<<i) == 0 {
			continue
		}
		n.send(i, func() {
			t.stepTo(term)
			mine := t.log[len(t.log)-1].term
			ok := t.term == term && (t.voted == -1 || t.voted == from) && (last > mine || (last == mine && size >= len(t.log)))
			if ok {
				t.voted = from
				t.heard = t.clock()
			}
			answered := t.term
			t.send(from, func() {
				n.stepTo(answered)
				if ok && n.term == term && !n.leads {
					n.votes |= 1 << i
					n.won()
				}
			})
		})
	}
}

// electable is the library's pre-vote: whether a majority would vote for the
// node's log. It is asked only once everything is back.
func (n *mnode) electable() bool {
	last, yes := n.log[len(n.log)-1].term, 0
	for i, t := range n.s.nodes {
		mine := t.log[len(t.log)-1].term
		if n.voters()&(1<<i) != 0 && (last > mine || (last == mine && len(n.log) >= len(t.log))) {
			yes++
		}
	}
	return yes > bits(n.voters())/2
}

func (n *mnode) won() {
	if n.voted != n.id || n.votes&(1<<n.id) == 0 || bits(n.votes&n.voters()) <= bits(n.voters())/2 {
		return
	}
	n.leads, n.leader, n.votes = true, n.id, 0 // a late vote elects nobody again
	if _, ok := n.s.elected[n.term]; ok {
		n.s.failf("the model elected two leaders in term %d", n.term)
	}
	n.s.elected[n.term] = n.s.now
	for _, o := range n.s.nodes {
		n.s.checkEnd(o)
	}
	n.s.note("n%d elected in term %d, commit %d", n.id, n.term, n.commit)
	n.match, n.acked = make([]int, len(n.s.nodes)), make([]int64, len(n.s.nodes))
	for i := range n.acked {
		n.acked[i] = n.s.now
	}
	n.resetPatience()
	n.propose(n.voters())
}

func (n *mnode) propose(voters uint8) {
	n.log = append(n.log[:len(n.log):len(n.log)], ment{n.term, voters})
	n.match[n.id] = len(n.log)
	n.advance()
	n.sendLog()
}

func (n *mnode) sendLog() {
	term, log, commit, from := n.term, n.log, n.commit, n.id
	for i, t := range n.s.nodes {
		if i == n.id {
			continue
		}
		beat := n.s.rng.Intn(3) == 0 // the library's heartbeat has no commit index
		n.send(i, func() {
			t.stepTo(term)
			size := 0
			if t.term == term {
				if !t.leads {
					t.leader, t.votes = from, 0 // no candidate any more
				}
				t.resetPatience()
				if !beat {
					t.take(log)
					t.setCommit(min(commit, len(t.log)))
					size = len(log)
				}
			}
			answered := t.term
			t.send(from, func() {
				n.stepTo(answered)
				if n.term == term && n.leads {
					n.acked[i] = n.s.now
					n.match[i] = max(n.match[i], size)
					n.advance()
				}
			})
		})
	}
}

// take makes the leader's log this node's, unless it is a part of it.
func (n *mnode) take(log []ment) {
	common := min(len(log), len(n.log))
	if len(log) > len(n.log) || n.log[common-1].term != log[common-1].term {
		if n.commit > len(log) {
			n.s.failf("the model truncates n%d's committed entries", n.id)
		}
		n.log = log
	}
}

func (n *mnode) setCommit(to int) {
	if to <= n.commit {
		return
	}
	n.commit = to
	for i := len(n.s.truth); i < to; i++ {
		n.s.truth = append(n.s.truth, n.log[i])
	}
	if n.log[to-1].term != n.s.truth[to-1].term {
		n.s.failf("the model committed two entries at %d", to)
	}
	n.s.known = max(n.s.known, to)
	n.soon(func() { n.applied = max(n.applied, n.commit) })
}

func (n *mnode) advance() {
	var m []int
	for i := range n.s.nodes {
		if n.voters()&(1<<i) != 0 {
			m = append(m, n.match[i])
		}
	}
	slices.Sort(m)
	to := m[(len(m)-1)/2]
	if to <= n.commit || n.log[to-1].term != n.term {
		return
	}
	n.setCommit(to)
	if n.barrier != n.term {
		term := n.term
		n.soon(func() {
			if n.leads && n.term == term && n.barrier != term {
				n.barrier = term
				n.applied = max(n.applied, n.commit)
				n.s.passed[term] = n.s.now
				n.s.note("n%d passed the barrier of term %d", n.id, term)
			}
		})
	}
}

// change adds or removes one voter, when the library would take it.
func (n *mnode) change() {
	last := len(n.log)
	for last > 1 && n.log[last-1].voters == n.log[last-2].voters {
		last--
	}
	if !n.leads || last > n.commit || n.log[n.commit-1].term != n.term {
		return
	}
	v := n.voters() ^ (1 << n.s.rng.Intn(len(n.s.nodes)))
	if v&(1<<n.id) == 0 || bits(v) < 2 {
		return
	}
	n.propose(v)
}

// The lease over it. Raft for the granter:

func (n *mnode) Leading() (uint64, bool) { return n.term, n.leads && n.barrier == n.term }
func (n *mnode) CommitIndex() uint64     { return uint64(n.commit) }
func (n *mnode) Voters() []string {
	var out []string
	for i := range n.s.nodes {
		if n.voters()&(1<<i) != 0 {
			out = append(out, strconv.Itoa(i))
		}
	}
	return out
}

func (n *mnode) leaseTick() {
	defer n.after(time.Duration(150*milli+n.s.rng.Int63n(100*milli)), n.leaseTick)
	leader := ""
	if n.leader >= 0 {
		leader = strconv.Itoa(n.leader)
	}
	if !n.h.Due(n.clock(), leader) {
		return
	}
	a := n.h.Begin(n.clock(), leader)
	pausedFor := n.stoodStill()
	n.attempts++
	open := n.attempts
	n.open = open
	end := func(g Grant, why Reason, known int) {
		if n.open != open {
			return // the renewal's limit has passed, or a repeated message
		}
		n.open = 0
		before, _ := n.h.Held(n.clock())
		n.h.End(a, n.clock(), g, why)
		if l, why := n.h.Held(n.clock()); why == "" && l != before {
			n.proof = mproof{until: l.Until, known: known, pausedFor: pausedFor}
			n.s.grants++
			n.s.checkEnd(n)
			n.s.note("n%d holds a lease of term %d, commit %d", n.id, l.Term, l.CommitIndex)
		}
	}
	n.after(RenewLimit, func() { end(Grant{}, NoLeader, 0) })
	if leader == "" {
		end(Grant{}, NoLeader, 0)
		return
	}
	to := n.s.nodes[n.leader]
	epoch := n.epoch
	n.soon(func() {
		n.send(to.id, func() {
			// The request has arrived: only a round that starts from now on
			// can grant it.
			to.soon(func() {
				if _, ok := to.Leading(); !ok {
					to.reply(mask{from: n.id, epoch: epoch, end: end}, Outcome{Err: &Error{Reason: NoLeader}}, 0)
					return
				}
				to.asks = append(to.asks, mask{req: to.g.Ask(), from: n.id, epoch: epoch, end: end})
				to.startRound()
			})
		})
	})
}

func (n *mnode) reply(a mask, o Outcome, known int) {
	n.send(a.from, func() {
		if n.s.nodes[a.from].epoch != a.epoch {
			return
		}
		if o.Err != nil {
			a.end(Grant{}, o.Err.(*Error).Reason, 0)
			return
		}
		a.end(o.Grant, "", known)
	})
}

func (n *mnode) startRound() {
	if n.round != nil || len(n.asks) == 0 {
		return
	}
	if gap := n.clock().Sub(n.roundAt); n.roundAt != 0 && gap < RoundGap {
		n.after(RoundGap-gap, n.startRound)
		return
	}
	n.roundAt = n.clock()
	known, asks := n.s.known, n.asks
	r := n.g.Start()
	if r == nil {
		n.asks = nil
		n.answered(asks, known)
		return
	}
	n.round = r
	n.roundID++
	id := n.roundID
	finish := func() {
		if n.roundID != id || n.round == nil || !r.Over() || n.finishing {
			return
		}
		n.finishing = true
		stall := n.soon
		if n.s.faults && n.s.rng.Intn(8) == 0 {
			// The leader stalls between the majority and its last look, and
			// another node stands for election meanwhile.
			stall = func(do func()) { n.after(time.Duration(n.s.rng.Int63n(3*second)), do) }
			if o := n.s.nodes[n.s.rng.Intn(len(n.s.nodes))]; !o.stopped && !o.leads {
				o.heard, o.patience = o.clock(), 0
			}
		}
		stall(func() {
			n.g.Finish(r)
			n.round, n.finishing = nil, false
			var rest []mask
			var now []mask
			for _, a := range n.asks {
				if len(a.req.done) > 0 {
					now = append(now, a)
				} else {
					rest = append(rest, a)
				}
			}
			n.asks = rest
			n.answered(now, known)
			n.startRound()
		})
	}
	n.after(ConfirmLimit, func() {
		if n.roundID == id && !n.finishing {
			for _, v := range r.Ask() {
				r.Answer(v, Confirmation{}, false)
			}
			finish()
		}
	})
	for _, v := range r.Ask() {
		i, _ := strconv.Atoi(v)
		t := n.s.nodes[i]
		n.soon(func() {
			n.send(i, func() {
				c := Confirmation{Term: t.term, Leader: t.leader == n.id}
				t.soon(func() {
					t.send(n.id, func() {
						if n.roundID == id && n.round == r && !n.finishing {
							r.Answer(v, c, true)
							finish()
						}
					})
				})
			})
		})
	}
	finish()
}

func (n *mnode) answered(asks []mask, known int) {
	for _, a := range asks {
		n.reply(a, <-a.req.done, known)
	}
}

// start is a process's start: what was in memory is gone.
func (n *mnode) start() {
	n.epoch++
	n.commit, n.applied = 0, n.snap
	n.leads, n.leader, n.barrier = false, -1, 0
	n.h, n.open = NewHolder(), 0
	n.g = NewGranter(strconv.Itoa(n.id), n)
	n.round, n.finishing, n.asks, n.roundAt = nil, false, nil, 0
	n.proof = mproof{}
	n.resetPatience()
	n.after(time.Duration(n.s.rng.Int63n(500*milli)), n.raftTick)
	n.after(time.Duration(n.s.rng.Int63n(200*milli)), n.leaseTick)
}

func (n *mnode) resume() {
	if n.paused >= 0 {
		n.local0, n.real0 = n.clock(), n.s.now
		n.pausedFor += n.s.now - n.paused
		n.paused = -1
		n.s.checkEnd(n)
		n.s.note("n%d's host goes on", n.id)
	}
	n.stopped = false
	d := n.deferred
	n.deferred = nil
	for _, e := range d {
		e.at = n.s.now + n.s.rng.Int63n(milli)
		n.s.push(e)
	}
}

// fault makes or ends one fault.
func (s *sim) fault() {
	if !s.faults {
		return
	}
	defer s.push(mevent{at: s.now + 100*milli + s.rng.Int63n(s.often), node: -1, do: s.fault})
	n := s.nodes[s.rng.Intn(len(s.nodes))]
	other := s.rng.Intn(len(s.nodes))
	stop := func(host bool, most int64) {
		if n.stopped {
			return
		}
		n.stopped = true
		if host {
			n.paused = s.now
			s.note("n%d's host stands still", n.id)
		}
		epoch := n.epoch
		s.push(mevent{at: s.now + s.rng.Int63n(most), node: -1, do: func() {
			if n.epoch == epoch && n.stopped {
				n.resume()
			}
		}})
	}
	switch s.rng.Intn(16) {
	case 0:
		s.cut[n.id][other] = true
	case 1:
		s.cut[n.id][other], s.cut[other][n.id] = true, true
	case 2:
		for i := range s.nodes {
			s.cut[n.id][i], s.cut[i][n.id] = true, true
		}
	case 3, 4, 5:
		s.cut = [5][5]bool{}
	case 6:
		stop(false, 20*second)
	case 7:
		stop(s.seed%2 == 0 && n.id == 0, 50*second)
	case 8:
		if !n.stopped {
			s.note("n%d starts again from %d (had %d)", n.id, n.snap, n.applied)
			n.start()
		}
	case 9:
		if !n.stopped {
			n.snap = max(n.snap, n.applied)
		}
	case 10, 11, 12:
		// A node stands for election while the leader is well, as in the
		// library's transfer of the leadership.
		if !n.stopped && !n.leads {
			n.heard, n.patience = n.clock(), 0
		}
	default:
		for _, l := range s.nodes {
			if l.leads && !l.stopped {
				if s.rng.Intn(2) == 0 {
					l.change()
				} else {
					l.propose(l.voters())
				}
			}
		}
	}
}

// checkEnd is condition (i) for n's lease, at each moment that can change
// it: a grant, an election, and the end of a host's standing still.
func (s *sim) checkEnd(n *mnode) {
	l, why := n.h.Held(n.clock())
	if why != "" {
		return
	}
	end := s.now + int64(float64(l.Until-n.clock())/n.rate)
	still := n.stoodStill() - n.proof.pausedFor
	for term, at := range s.elected {
		if term <= l.Term {
			continue
		}
		s.overlap++
		if most := at + int64(float64(Length)/n.rate) + milli/1000 + still; end > most {
			s.failf("(i) n%d holds a lease of term %d until %.4f s, but term %d was elected at %.4f s (latest end %.4f s, stood still %.4f s)",
				n.id, l.Term, float64(end)/1e9, term, float64(at)/1e9, float64(most)/1e9, float64(still)/1e9)
		}
	}
}

// checkState is condition (ii) for n, after each of its events.
func (s *sim) checkState(n *mnode) {
	if n.commit == 0 || n.applied < n.commit {
		return // not current
	}
	l, why := n.h.Held(n.clock())
	switch {
	case why != "":
	case !l.Covers(uint64(n.commit), uint64(n.applied)):
		s.confirmedNo++
	case n.applied < n.proof.known:
		s.failf("(ii) n%d's state at %d is confirmed, but %d was committed when the round of its lease started", n.id, n.applied, n.proof.known)
	default:
		s.confirmed++
	}
}

func (s *sim) runUntil(end int64) {
	for len(s.q) > 0 && s.q[0].at <= end && s.fail == "" {
		e := heap.Pop(&s.q).(mevent)
		s.now = max(s.now, e.at)
		if e.node >= 0 {
			n := s.nodes[e.node]
			if n.epoch != e.epoch {
				continue
			}
			if n.stopped {
				n.deferred = append(n.deferred, e)
				continue
			}
			if d := e.local.Sub(n.clock()); d > 0 {
				e.at = s.now + int64(float64(d)/n.rate) + 1 // the clock stood still meanwhile
				s.push(e)
				continue
			}
		}
		e.do()
		if e.node >= 0 {
			s.checkState(s.nodes[e.node])
		}
	}
	s.now = max(s.now, end)
}

func runLeaseModel(seed int64, verbose bool) *sim {
	s := &sim{seed: seed, rng: rand.New(rand.NewSource(seed)), faults: true, elected: map[uint64]int64{}, passed: map[uint64]int64{}, verbose: verbose}
	size := 3 + 2*int(seed/2%2)
	s.loss = []float64{0, 0.05, 0.3}[s.rng.Intn(3)]
	s.slow = []float64{0.02, 0.1, 0.4}[s.rng.Intn(3)]
	s.stall = []float64{0.05, 0.2}[s.rng.Intn(2)]
	s.often = []int64{3 * second, second}[s.rng.Intn(2)]
	first := ment{term: 1, voters: 1<<size - 1}
	s.truth, s.known = []ment{first}, 1
	for i := range size {
		n := &mnode{s: s, id: i, rate: 1 + maxRate*(2*s.rng.Float64()-1), local0: Mono(s.rng.Int63n(1000 * second)), paused: -1,
			term: 1, voted: -1, log: []ment{first}, snap: 1}
		s.nodes = append(s.nodes, n)
	}
	for _, n := range s.nodes {
		n.start()
	}
	s.push(mevent{at: 5 * second, node: -1, do: s.fault})
	s.runUntil(70 * second)
	// Everything is back.
	s.faults, s.cut = false, [5][5]bool{}
	for _, n := range s.nodes {
		n.resume()
	}
	s.note("everything is back")
	s.runUntil(85 * second)
	for _, n := range s.nodes {
		if _, why := n.h.Held(n.clock()); why != "" && s.fail == "" {
			s.failf("n%d holds no lease 15 s after everything is back: %s", n.id, why)
		}
	}
	return s
}

// TestLeaseModel runs 5,000 seeds; SKEP_LEASE_SEEDS another number, from
// SKEP_LEASE_FIRST.
func TestLeaseModel(t *testing.T) {
	seeds, first := int64(5000), int64(1)
	if v, err := strconv.ParseInt(os.Getenv("SKEP_LEASE_SEEDS"), 10, 64); err == nil {
		seeds = v
	}
	if v, err := strconv.ParseInt(os.Getenv("SKEP_LEASE_FIRST"), 10, 64); err == nil {
		first = v
	}
	began := time.Now()
	var next, grants, overlap, yes, no, passed atomic.Int64
	next.Store(first)
	var mu sync.Mutex
	failed := map[int64]string{}
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				seed := next.Add(1) - 1
				if seed >= first+seeds {
					return
				}
				s := runLeaseModel(seed, false)
				grants.Add(int64(s.grants))
				overlap.Add(int64(s.overlap))
				yes.Add(int64(s.confirmed))
				no.Add(int64(s.confirmedNo))
				passed.Add(int64(len(s.passed)))
				if s.fail != "" {
					mu.Lock()
					failed[seed] = s.fail
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	t.Logf("%d seeds in %s: %d leases, %d leaders past their barrier, %d checks of a lease beside a newer leader, %d of a confirmed state, %d of a current state that its lease does not cover",
		seeds, time.Since(began).Round(time.Millisecond), grants.Load(), passed.Load(), overlap.Load(), yes.Load(), no.Load())
	if len(failed) == 0 {
		return
	}
	var order []int64
	for seed := range failed {
		order = append(order, seed)
	}
	slices.Sort(order)
	for i, seed := range order {
		if i == 5 {
			break
		}
		t.Errorf("seed %d: %s", seed, failed[seed])
	}
	t.Errorf("%d of %d seeds failed; seed %d again:\n%s", len(failed), seeds, order[0], strings.Join(runLeaseModel(order[0], true).trace, "\n"))
}
