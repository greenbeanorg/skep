package ha

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/lease"
	"github.com/greenbeanorg/skep/internal/cluster/rootapi"
)

type source func() (haapi.Lease, error)

func (s source) Lease(context.Context) (haapi.Lease, error) { return s() }

// D10: the deadline counts from before the request; without a believed
// answer it stays and passes; an answer "not held" ends it now.
func TestKeeper(t *testing.T) {
	ctx := context.Background()
	now := lease.Mono(time.Hour)
	step := func(d time.Duration) { now = now.Add(d) }
	var answer source
	var log bytes.Buffer
	k := NewKeeper(source(func() (haapi.Lease, error) { return answer() }), func() lease.Mono { return now }, slog.New(slog.NewTextHandler(&log, nil)))
	want := func(what string, held bool, ms int64, reason string) {
		t.Helper()
		if st := k.State(); st.Held != held || st.RemainingMS != ms || st.Reason != reason {
			t.Errorf("%s: %+v, want %v %d %q", what, st, held, ms, reason)
		}
	}
	held := func(ms int64) source {
		return func() (haapi.Lease, error) {
			step(1500 * time.Millisecond) // the answer takes its time
			return haapi.Lease{Held: true, RemainingMS: ms, ClusterID: "c"}, nil
		}
	}
	want("before any answer", false, 0, ReasonNotAsked)
	if st := k.State(); st.LastAnswerAt != nil {
		t.Error("a last answer before any")
	}
	answer = held(30_000)
	k.Ask(ctx)
	want("held", true, 28_500, "")
	if st := k.State(); st.LastAnswerAt == nil || st.ClusterID != "c" {
		t.Errorf("%+v", st)
	}
	for _, err := range []error{rootapi.ErrNoAnswer, rootapi.ErrPeer, rootapi.ErrAnswer} {
		answer = func() (haapi.Lease, error) { return haapi.Lease{}, err }
		step(time.Second)
		k.Ask(ctx)
	}
	want("three requests without a believed answer", true, 25_500, "")
	step(25_499 * time.Millisecond)
	want("just before the deadline", true, 1, "")
	step(time.Millisecond)
	want("at the deadline", false, 0, ReasonNotBelieved)
	answer = func() (haapi.Lease, error) { return haapi.Lease{}, rootapi.ErrNoAnswer }
	k.Ask(ctx)
	want("no answer", false, 0, ReasonNoAnswer)
	// A shorter time than the deadline has counts too.
	answer = held(30_000)
	k.Ask(ctx)
	answer = held(5_000)
	k.Ask(ctx)
	want("a shorter lease", true, 3_500, "")
	step(3500 * time.Millisecond)
	want("ran out after an answer held", false, 0, ReasonNoAnswer)
	answer = held(30_000)
	k.Ask(ctx)
	answer = func() (haapi.Lease, error) { return haapi.Lease{Reason: "removed"}, nil }
	k.Ask(ctx)
	want("not held", false, 0, "removed")
	k.Ask(ctx)
	// An agent that stops changes nothing.
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	answer = func() (haapi.Lease, error) { return haapi.Lease{}, errors.New("cancelled") }
	k.Ask(stopped)
	want("while the agent stops", false, 0, "removed")
	// A line per change of held or the reason, none for a repeat: held, no
	// answer, held, removed... the deadline that ran out unasked says
	// nothing until the next request.
	if n := strings.Count(log.String(), "\n"); n != 4 {
		t.Errorf("%d log lines:\n%s", n, log.String())
	}
}

func TestKeeperRun(t *testing.T) {
	asked := make(chan struct{}, 8)
	k := NewKeeper(source(func() (haapi.Lease, error) {
		asked <- struct{}{}
		return haapi.Lease{Held: true, RemainingMS: 30_000}, nil
	}), nil, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	began := time.Now()
	go func() { defer close(done); k.Run(ctx) }()
	<-asked
	<-asked
	if d := time.Since(began); d < 900*time.Millisecond || d > 3*time.Second {
		t.Errorf("the second request after %v", d)
	}
	cancel()
	<-done
	if !k.State().Held {
		t.Error("not held")
	}
}
