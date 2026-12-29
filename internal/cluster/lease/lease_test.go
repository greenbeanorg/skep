package lease

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

// jumpWall returns t with its wall clock moved by d and its monotonic
// reading as it was: what time.Now returns after the wall clock was set.
// time.Time has no way to say that, so the test writes its first word: bit
// 63 says that there is a monotonic reading, and bits 30 to 62 are the wall
// clock's seconds.
func jumpWall(t *testing.T, at time.Time, d time.Duration) time.Time {
	t.Helper()
	out := at
	wall := (*uint64)(unsafe.Pointer(&out))
	if *wall>>63 != 1 {
		t.Fatal("the reading has no monotonic part")
	}
	*wall = uint64(int64(*wall) + int64(d/time.Second)<<30)
	if got := out.Round(0).Sub(at.Round(0)); got != d {
		t.Fatalf("the wall clock moved by %v, not %v", got, d)
	}
	if got := out.Sub(at); got != 0 {
		t.Fatalf("the monotonic reading moved by %v", got)
	}
	return out
}

// D6: the wall clock jumps by an hour in either direction, and neither the
// lease nor the next renewal changes.
func TestWallClockJumpChangesNoLease(t *testing.T) {
	for _, jump := range []time.Duration{time.Hour, -time.Hour} {
		base := time.Now()
		var moved, wall time.Duration
		clock := NewClock(func() time.Time { return jumpWall(t, base.Add(moved), wall) })
		h := NewHolder()
		a := h.Begin(clock(), "n1")
		moved = time.Second
		h.End(a, clock(), Grant{Length: Length, Term: 3, CommitIndex: 7}, "")
		before, why := h.Held(clock())
		if why != "" {
			t.Fatalf("no lease: %s", why)
		}
		wall = jump
		if after, why := h.Held(clock()); why != "" || after != before || after.Until.Sub(clock()) != Length-time.Second {
			t.Errorf("jump %v: the lease is %+v (%s), was %+v", jump, after, why, before)
		}
		if h.Due(clock(), "n1") {
			t.Errorf("jump %v: a renewal is due after 1 s", jump)
		}
		moved = Length - time.Millisecond
		if _, why := h.Held(clock()); why != "" {
			t.Errorf("jump %v: the lease ended early: %s", jump, why)
		}
		moved = Length
		if _, why := h.Held(clock()); why == "" {
			t.Errorf("jump %v: the lease is held past its end", jump)
		}
	}
}

func TestHolder(t *testing.T) {
	at := func(d time.Duration) Mono { return Mono(100 * time.Second).Add(d) }
	h := NewHolder()
	if _, why := h.Held(at(0)); why != Starting {
		t.Errorf("a new holder: %q", why)
	}
	if !h.Due(at(0), "a") {
		t.Fatal("the first renewal is not due")
	}
	a := h.Begin(at(0), "a")
	if h.Due(at(10*time.Second), "b") {
		t.Error("a second renewal while one is under way")
	}
	// Counted from before the request, not from the answer.
	h.End(a, at(2*time.Second), Grant{Length: Length, Term: 2, CommitIndex: 5}, "")
	l, why := h.Held(at(2 * time.Second))
	if why != "" || l.Until != at(Length) || l.CommitIndex != 5 {
		t.Fatalf("the lease: %+v %s", l, why)
	}
	// The next one R after the start; at once when another leader is known.
	if h.Due(at(RenewEvery-1), "a") || !h.Due(at(RenewEvery), "a") || !h.Due(at(3*time.Second), "b") || h.Due(at(3*time.Second), "") {
		t.Error("the next renewal is due at the wrong time")
	}
	// A failure: again 1 s after it ended; the lease stays.
	a = h.Begin(at(5*time.Second), "a")
	h.End(a, at(6*time.Second), Grant{}, NoMajority)
	if l, why := h.Held(at(6 * time.Second)); why != "" || l.Until != at(Length) {
		t.Errorf("after a failure: %+v %s", l, why)
	}
	if h.Due(at(7*time.Second-1), "a") || !h.Due(at(7*time.Second), "a") {
		t.Error("the retry is due at the wrong time")
	}
	// Late, malformed: thrown away.
	for _, c := range []struct {
		took   time.Duration
		length time.Duration
		why    Reason
	}{{RenewLimit + 1, Length, NoLeader}, {time.Second, 0, Refused}, {time.Second, -1, Refused}, {time.Second, Length + 1, Refused}} {
		a = h.Begin(at(8*time.Second), "a")
		h.End(a, at(8*time.Second+c.took), Grant{Length: c.length, Term: 2, CommitIndex: 9}, "")
		if l, _ := h.Held(at(8*time.Second + c.took)); l.Until != at(Length) || l.CommitIndex != 5 {
			t.Errorf("%+v changed the lease to %+v", c, l)
		}
		if _, why := h.Held(at(Length)); why != c.why {
			t.Errorf("%+v: the reason is %q", c, why)
		}
	}
	// A newer grant that ends earlier replaces nothing.
	a = h.Begin(at(12*time.Second), "a")
	h.End(a, at(12*time.Second), Grant{Length: time.Second, Term: 4, CommitIndex: 11}, "")
	if l, _ := h.Held(at(12 * time.Second)); l.Term != 2 {
		t.Errorf("a shorter grant replaced the lease: %+v", l)
	}
	h.Drop(Removed)
	if _, why := h.Held(at(12 * time.Second)); why != Removed {
		t.Errorf("after the removal: %q", why)
	}
}

type fakeRaft struct {
	mu     sync.Mutex
	term   uint64
	leads  bool
	voters []string
	commit uint64
}

func (f *fakeRaft) set(do func(f *fakeRaft)) { f.mu.Lock(); do(f); f.mu.Unlock() }
func (f *fakeRaft) Leading() (uint64, bool)  { f.mu.Lock(); defer f.mu.Unlock(); return f.term, f.leads }
func (f *fakeRaft) Voters() []string         { f.mu.Lock(); defer f.mu.Unlock(); return f.voters }
func (f *fakeRaft) CommitIndex() uint64      { f.mu.Lock(); defer f.mu.Unlock(); return f.commit }

func outcome(t *testing.T, r *Request) (Grant, Reason) {
	t.Helper()
	select {
	case o := <-r.Done():
		if o.Err != nil {
			var e *Error
			if !errors.As(o.Err, &e) {
				t.Fatalf("the error is a %T", o.Err)
			}
			return Grant{}, e.Reason
		}
		return o.Grant, ""
	default:
		t.Fatal("the request has no outcome")
	}
	return Grant{}, ""
}

func TestRound(t *testing.T) {
	yes, no := Confirmation{Term: 5, Leader: true}, Confirmation{}
	type ans struct {
		voter string
		c     Confirmation
		ok    bool
	}
	for _, c := range []struct {
		name   string
		voters string
		answ   []ans
		over   bool
		why    Reason
	}{
		{"alone", "a", nil, true, ""},
		{"three, one answers", "a b c", []ans{{"b", yes, true}}, true, ""},
		{"three, one is silent", "a b c", []ans{{"b", no, false}}, false, ""},
		{"three, both silent", "a b c", []ans{{"b", no, false}, {"c", no, false}}, true, NoMajority},
		{"an answer twice", "a b c d e", []ans{{"b", yes, true}, {"b", yes, true}}, false, ""},
		{"a stranger", "a b c", []ans{{"x", yes, true}}, false, ""},
		{"another leader", "a b c", []ans{{"b", Confirmation{Term: 5}, true}, {"c", Confirmation{Term: 5}, true}}, true, NoMajority},
		{"an older term", "a b c", []ans{{"b", Confirmation{Term: 4, Leader: true}, true}, {"c", no, false}}, true, NoMajority},
		{"a higher term beside a majority", "a b c d e", []ans{{"b", yes, true}, {"c", Confirmation{Term: 6}, true}}, true, NoMajority},
		{"the leader is no voter", "b c", []ans{{"b", yes, true}}, false, ""},
	} {
		raft := &fakeRaft{term: 5, leads: true, voters: strings.Fields(c.voters), commit: 9}
		g := NewGranter("a", raft)
		req := g.Ask()
		r := g.Start()
		late := g.Ask()
		for _, a := range c.answ {
			r.Answer(a.voter, a.c, a.ok)
		}
		if r.Over() != c.over {
			t.Errorf("%s: over %v", c.name, r.Over())
		}
		if !c.over {
			continue
		}
		g.Finish(r)
		grant, why := outcome(t, req)
		if why != c.why || (why == "" && grant != Grant{Length: Length, Term: 5, CommitIndex: 9}) {
			t.Errorf("%s: %+v %q", c.name, grant, why)
		}
		if len(late.done) != 0 {
			t.Errorf("%s: a request received during the round was answered by it", c.name)
		}
	}
}

func TestRoundLosesTheLeadership(t *testing.T) {
	raft := &fakeRaft{term: 5, leads: true, voters: []string{"a", "b", "c"}}
	g := NewGranter("a", raft)
	for _, change := range []func(*fakeRaft){func(f *fakeRaft) { f.leads = false }, func(f *fakeRaft) { f.leads, f.term = true, 6 }} {
		raft.set(func(f *fakeRaft) { f.leads, f.term = true, 5 })
		req := g.Ask()
		r := g.Start()
		r.Answer("b", Confirmation{Term: 5, Leader: true}, true)
		raft.set(change)
		g.Finish(r)
		if _, why := outcome(t, req); why != NoLeader {
			t.Errorf("granted after the leadership was lost: %q", why)
		}
	}
	raft.set(func(f *fakeRaft) { f.leads = false })
	req := g.Ask()
	if g.Start() != nil {
		t.Error("a round without the leadership")
	}
	if _, why := outcome(t, req); why != NoLeader {
		t.Errorf("without the leadership: %q", why)
	}
}

// A dead voter costs a healthy cluster no time, and the rounds are apart.
func TestGranterRunWithADeadVoter(t *testing.T) {
	raft := &fakeRaft{term: 2, leads: true, voters: []string{"a", "b", "c"}, commit: 4}
	g := NewGranter("a", raft)
	var rounds atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		g.Run(ctx, func(ctx context.Context, v string, term uint64) (Confirmation, error) {
			if v == "c" {
				<-ctx.Done()
				return Confirmation{}, ctx.Err()
			}
			rounds.Add(1)
			return Confirmation{Term: term, Leader: true}, nil
		})
	}()
	began := time.Now()
	for range 3 {
		select {
		case o := <-g.Ask().Done():
			if o.Err != nil {
				t.Fatal(o.Err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no outcome")
		}
	}
	took := time.Since(began)
	if took > ConfirmLimit || took < 2*RoundGap {
		t.Errorf("three rounds one after another took %v", took)
	}
	if rounds.Load() != 3 {
		t.Errorf("%d rounds", rounds.Load())
	}
	cancel()
	<-done
}

type fakeNode struct {
	why    Reason
	leader string
	renew  func(ctx context.Context) (Grant, error)
}

func (f fakeNode) Member() Reason                           { return f.why }
func (f fakeNode) Leader() string                           { return f.leader }
func (f fakeNode) Renew(ctx context.Context) (Grant, error) { return f.renew(ctx) }

func TestHolderRun(t *testing.T) {
	run := func(n fakeNode, until func(h *Holder, c Clock) bool) {
		t.Helper()
		h, clock := NewHolder(), NewClock(nil)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); h.Run(ctx, clock, n) }()
		limit := time.Now().Add(5 * time.Second)
		for !until(h, clock) {
			if time.Now().After(limit) {
				t.Error("not reached")
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		<-done
	}
	run(fakeNode{leader: "a", renew: func(context.Context) (Grant, error) { return Grant{Length: Length, Term: 1}, nil }},
		func(h *Holder, c Clock) bool { _, why := h.Held(c()); return why == "" })
	run(fakeNode{why: Level, renew: func(context.Context) (Grant, error) { t.Error("asked below level 2"); return Grant{}, nil }},
		func(h *Holder, c Clock) bool { _, why := h.Held(c()); return why == Level })
	run(fakeNode{leader: "a", renew: func(context.Context) (Grant, error) { return Grant{}, &Error{Reason: Refused} }},
		func(h *Holder, c Clock) bool { _, why := h.Held(c()); return why == Refused })
}
