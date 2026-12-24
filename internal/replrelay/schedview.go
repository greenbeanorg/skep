package replrelay

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// CheckName is the scheduler's health check in skep-api (D13).
const CheckName = "replication"

// schedule is GET …/replication's schedule (D12): the loop's memory and
// one status read, with the target's base when the target answered. It is
// nil when the status read fails.
func (s *Service) schedule(ctx context.Context, kind, guestID string, interval time.Duration, base *models.ReplicaBase) (*models.ReplicationSchedule, string) {
	st, err := s.o.Agent.ReplicationStatus(ctx, models.ReplicateRequest{Kind: kind, GuestID: guestID, Base: base})
	if err != nil {
		s.log.Debug("replication: the guest's status cannot be read", "guest_id", guestID, "error", err)
		return nil, ""
	}
	now := s.now()
	out := &models.ReplicationSchedule{LastRun: st.Last, NextMode: st.NextMode, FailuresInARow: st.FailuresInARow}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.plan[guestID]
	_, inRun := s.runs[guestID]
	running := inRun || st.RunningTaskID != ""
	firstSeen := now
	if p != nil {
		firstSeen = p.firstSeen
		out.FailuresInARow += p.refusals
		out.Waiting, out.WaitingMessage = p.waiting, p.waitMsg
		running = running || p.found != ""
	}
	if s.skip != "" {
		out.Waiting, out.WaitingMessage = s.skip, waitText(s.skip)
	}
	if a := st.LastAccepted; a != nil && a.StartedAt != nil {
		at := *a.StartedAt
		age := int64(now.Sub(at) / time.Second)
		out.LastAcceptedAt, out.AgeS = &at, &age
		out.Late = now.Sub(at) > interval+LateAfter
	} else {
		out.Late = !running && now.Sub(firstSeen) > LateAfter
	}
	if p != nil && !running && out.Waiting == "" {
		if d, ok := p.due(); ok {
			if d.Before(now) {
				d = now
			}
			out.NextRunAt = &d
		}
	}
	return out, st.RunningTaskID
}

// Health is the probe of the check `replication` (D13). It reads the
// loop's memory only: no agent call, no socket call, no node call. It
// warns for a guest this node owns whose replica is late (older than
// three intervals, or no accepted copy three intervals after its setting
// was first seen here), whose last three runs in a row failed, or whose
// target lacks bridges; "" otherwise.
func (s *Service) Health(context.Context) string {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	type warn struct{ name, text string }
	var warns []warn
	for id, p := range s.plan {
		var parts []string
		limit := 3 * p.interval
		if a := p.st.LastAccepted; p.read && a != nil && a.StartedAt != nil {
			if age := now.Sub(*a.StartedAt); age > limit {
				parts = append(parts, fmt.Sprintf("its replica is %s old, more than three intervals%s", age.Truncate(time.Second), s.cause(p)))
			}
		} else if age := now.Sub(p.firstSeen); age > limit {
			parts = append(parts, fmt.Sprintf("it has no accepted copy %s after its replication was first seen here%s", age.Truncate(time.Second), s.cause(p)))
		}
		if f := p.fails(); f >= 3 {
			parts = append(parts, fmt.Sprintf("its last %d runs failed (%s)", f, p.reason))
		}
		if len(p.missing) > 0 {
			parts = append(parts, "its target lacks the bridges "+strings.Join(p.missing, ", "))
		}
		if len(parts) > 0 {
			name := p.name
			if name == "" {
				name = id
			}
			warns = append(warns, warn{name, name + ": " + strings.Join(parts, "; ")})
		}
	}
	if len(warns) == 0 {
		return ""
	}
	sort.Slice(warns, func(i, j int) bool { return warns[i].name < warns[j].name })
	var texts []string
	for i, w := range warns {
		if i == 5 {
			texts = append(texts, fmt.Sprintf("and %d more", len(warns)-5))
			break
		}
		texts = append(texts, w.text)
	}
	return "replication: " + strings.Join(texts, "; ")
}

// cause is why a late replica is late, when it is known (D13).
func (s *Service) cause(p *planned) string {
	why := s.skip
	if why == "" {
		why = p.waiting
	}
	if t := waitText(why); t != "" {
		return " (" + t + ")"
	}
	if p.fails() > 0 && p.reason != "" {
		return " (the last run failed: " + p.reason + ")"
	}
	return ""
}

// waitText is a waiting reason in words.
func waitText(why string) string {
	switch why {
	case WaitNoQuorum:
		return "this node has no quorum"
	case WaitNotCurrent:
		return "this node's copy of the cluster state is not current"
	case WaitLevel:
		return "the cluster is below feature level 2"
	case models.ReasonMoving:
		return "the guest is moving"
	case models.ReasonConverting:
		return "the target is still turning the guest it held into a replica"
	case WaitMaintenance:
		return "the guest's node or its target is in maintenance"
	case WaitTargetUnusable:
		return "the target cannot be used now"
	case WaitDraining:
		return "this node's agent is draining or in maintenance"
	case WaitBusy:
		return "busy"
	}
	return ""
}
