package replrelay

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/pkg/models"
)

// probe calls Health at t0 + sec and checks that it called nothing: no
// agent call, no ha-read, no node call.
func (s *schedRig) probe(sec int) string {
	s.t.Helper()
	s.clk.set(t0.Add(time.Duration(sec) * time.Second))
	s.agent.take()
	s.ha.mu.Lock()
	reads := s.ha.reads
	s.ha.mu.Unlock()
	s.nodes.mu.Lock()
	sent := len(s.nodes.sent)
	s.nodes.mu.Unlock()
	text := s.svc.Health(context.Background())
	s.ha.mu.Lock()
	moreReads := s.ha.reads != reads
	s.ha.mu.Unlock()
	s.nodes.mu.Lock()
	moreSent := len(s.nodes.sent) != sent
	s.nodes.mu.Unlock()
	if calls := s.agent.take(); len(calls) != 0 || moreReads || moreSent {
		s.t.Fatalf("the probe called something: agent %v, ha-read %v, nodes %v", calls, moreReads, moreSent)
	}
	return text
}

// accepted gives the fake agent an accepted copy of guestA started at sec.
func (s *schedRig) accepted(sec int) {
	s.sim.add(guestA, t0.Add(time.Duration(sec)*time.Second))
	s.sim.end(guestA, t0.Add(time.Duration(sec+1)*time.Second), models.TaskSucceeded, "")
}

// V7 (D13): each of the three causes, with the maintenance and the
// no-quorum cause of "late"; ok otherwise; the probe makes no call; the
// text's five-guest limit.
func TestHealthCheck(t *testing.T) {
	// Ok on a node that owns no replicated guest.
	s := newSchedRig(t, 60, true)
	if text := s.probe(0); text != "" {
		t.Fatalf("no guest: %q", text)
	}
	// Ok while the replica is younger than three intervals.
	s.accepted(-10)
	s.at(0)
	if text := s.probe(169); text != "" {
		t.Fatalf("young replica: %q", text)
	}
	// Late, cause unknown.
	if text := s.probe(171); !strings.Contains(text, "web1: its replica is 3m1s old, more than three intervals") {
		t.Fatalf("late: %q", text)
	}

	// Late, the target in maintenance.
	m := newSchedRig(t, 60, false)
	m.accepted(-10)
	m.nodes.ans.Peers[2].Maintenance = true
	m.at(50)
	if text := m.probe(200); !strings.Contains(text, "web1: its replica is 3m30s old") || !strings.Contains(text, "in maintenance") {
		t.Fatalf("late in maintenance: %q", text)
	}

	// Late, no quorum.
	q := newSchedRig(t, 60, false)
	q.accepted(-10)
	q.at(0)
	q.setQuorum(false)
	q.at(50)
	if text := q.probe(200); !strings.Contains(text, "web1: its replica is") || !strings.Contains(text, "this node has no quorum") {
		t.Fatalf("late without quorum: %q", text)
	}

	// No accepted copy three intervals after the setting was first seen.
	n := newSchedRig(t, 60, false)
	n.nodes.forward = func(forward.NodeRequest) forward.Result {
		return forward.Result{Err: forward.Unreachable(peer(star, "star"), "connection refused")}
	}
	n.at(0)
	n.at(15) // the first try (FirstAfter)
	if text := n.probe(179); text != "" {
		t.Fatalf("before three intervals: %q", text)
	}
	if text := n.probe(181); !strings.Contains(text, "web1: it has no accepted copy 3m1s after") || !strings.Contains(text, "the target cannot be used") {
		t.Fatalf("no copy: %q", text)
	}

	// Three failures in a row, with the last reason.
	f := newSchedRig(t, 60, false)
	f.accepted(-100)
	f.nodes.forward = func(forward.NodeRequest) forward.Result {
		return answer(403, models.ErrorResponse{Error: models.ErrorBody{Code: "forbidden", Message: "no",
			Details: map[string]any{"reason": ReasonNotTarget}}})
	}
	f.at(0)
	f.at(60)
	if text := f.probe(61); text != "" {
		t.Fatalf("two failures: %q", text)
	}
	f.at(181)
	if text := f.probe(182); !strings.Contains(text, "; its last 3 runs failed (not_target)") {
		t.Fatalf("three failures: %q", text)
	}

	// Missing bridges on the target.
	b := newSchedRig(t, 60, true)
	b.accepted(-10)
	b.ha.ans.Guests[0].ReplicaReady = []clusterstate.ReplicaReady{{Target: star, Ready: true, Base: "skep-repl-1", MissingBridges: []string{"bridge1", "bridge7"}}}
	b.at(0)
	if text := b.probe(1); text != "replication: web1: its target lacks the bridges bridge1, bridge7" {
		t.Fatalf("missing bridges: %q", text)
	}

	// At most five guests by name, and how many more.
	g := newSchedRig(t, 60, true)
	g.ha.ans.Guests = nil
	for i := range 7 {
		id := fmt.Sprintf("%08d-1111-4222-8333-444444444444", i)
		g.ha.ans.Guests = append(g.ha.ans.Guests, haapi.Guest{ID: id, Kind: "container", Name: fmt.Sprintf("g%d", i), Owner: smith,
			Replication:  &clusterstate.Replication{Target: star, IntervalS: 60},
			ReplicaReady: []clusterstate.ReplicaReady{{Target: star, Ready: true, MissingBridges: []string{"b"}}}})
	}
	g.at(0)
	text := g.probe(1)
	if !strings.Contains(text, "g4: ") || strings.Contains(text, "g5: ") || !strings.HasSuffix(text, "; and 2 more") {
		t.Fatalf("five guests: %q", text)
	}
}
