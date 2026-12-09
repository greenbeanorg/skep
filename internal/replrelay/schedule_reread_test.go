package replrelay

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// userRun is a user's run that takes the guest's slot at start and gives
// it back at end, with no pass in between (step 9a-3a, D1).
func (s *schedRig) userRun(start, end int) {
	s.t.Helper()
	if err := s.svc.reserve(guestA); err != nil {
		s.t.Fatal(err)
	}
	s.sim.add(guestA, t0.Add(time.Duration(start)*time.Second))
	s.finish(guestA, end, models.TaskSucceeded, "")
}

// V1 (D1): a user's run that starts and ends between two passes moves the
// next scheduled copy to one interval after its start, for a guest whose
// first scheduled copy is not yet due.
func TestScheduleUserRunBetweenPassesFirstCopy(t *testing.T) {
	s := newSchedRig(t, 60, true)
	s.at(0) // the setting is seen: the first copy would be due at 15
	s.want("the first pass")
	s.userRun(3, 6)
	s.at(10)
	s.at(15)
	s.want("FirstAfter after the setting, but a user's copy started at 3")
	s.at(62)
	s.want("before the interval after the user's copy")
	s.at(63)
	s.want("the interval after the user's copy", "a@63 skep:replication")
}

// V1 (D1): the same for a guest with a scheduled history.
func TestScheduleUserRunBetweenPassesHistory(t *testing.T) {
	s := newSchedRig(t, 60, true)
	s.accepted(-60)
	s.at(0)
	s.want("the interval after the last run", "a@0 skep:replication")
	s.finish(guestA, 5, models.TaskSucceeded, "")
	s.at(10)
	s.userRun(20, 23)
	s.at(30)
	s.at(60)
	s.want("the old due time")
	s.at(79)
	s.want("before the interval after the user's copy")
	s.at(80)
	s.want("the interval after the user's copy", "a@80 skep:replication")
}

// blockingHA answers once, then holds every long poll until its context
// ends, as ha-read does when nothing changes.
type blockingHA struct {
	*fakeHA
	mu    sync.Mutex
	polls int
}

func (b *blockingHA) Read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error) {
	a, err := b.fakeHA.Read(ctx, after, 0)
	b.mu.Lock()
	b.polls++
	b.mu.Unlock()
	if err == nil && after == a.Index {
		<-ctx.Done()
		return haapi.Answer{}, ctx.Err()
	}
	return a, err
}

// V1 (D1): a slot given back wakes the scheduler, whose next pass reads
// the guest's status, though ha-read has not answered.
func TestScheduleWokenByRelease(t *testing.T) {
	s := newSchedRig(t, 60, true)
	var mu sync.Mutex
	reads := 0
	s.agent.statusFn = func(req models.ReplicateRequest) (models.ReplicationStatus, error) {
		mu.Lock()
		reads++
		mu.Unlock()
		return s.sim.status(req)
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return reads }
	s.svc.o.HA = &blockingHA{fakeHA: s.ha}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.svc.RunSchedule(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	waitFor("the first pass reads the guest", func() bool { return count() == 1 })
	time.Sleep(50 * time.Millisecond)
	if n := count(); n != 1 {
		t.Fatalf("status reads while ha-read holds: %d, want 1", n)
	}
	s.userRun(3, 6)
	waitFor("the pass after the release reads the guest again", func() bool { return count() == 2 })
}
