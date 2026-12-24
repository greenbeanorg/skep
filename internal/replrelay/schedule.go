package replrelay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The scheduler (step 9a-2c, D2 to D11): a loop in the owner's skep-api
// that copies each guest this node owns with a replication setting every
// interval. It keeps nothing on disk: the agent's guest.replicate tasks,
// read with the status read (D1), are the record; what the loop holds in
// memory is rebuilt from them after a restart (D8).
const (
	// RetryAfter is the first try after a failed run, doubled with each
	// failure in a row, never later than the interval (D4); also the try
	// after the agent's drain or the target's busy (D7).
	RetryAfter = 60 * time.Second
	// WaitEvery is how often a guest that waits is looked at again (D7).
	WaitEvery = 15 * time.Second
	// ClearEvery is how often a clear that could not be submitted is
	// submitted again (D10).
	ClearEvery = 60 * time.Second
	// LateAfter is the slack before a replica counts as late (D12).
	LateAfter = 60 * time.Second
	// FirstAfter is how long after this skep-api first saw a guest's
	// setting its first scheduled copy waits when it has no finished run
	// and none going, so that the request that set replication starts the
	// first copy and answers with its task (review fix H1).
	FirstAfter = 15 * time.Second
	// MaxScheduledRuns is how many runs may go in this skep-api before the
	// scheduler starts none (D6): the agent's limit, so that its third-run
	// refusal is never caused by the scheduler.
	MaxScheduledRuns = 2
)

// Waiting reasons (D7, D12): a run that is due but not started, which is
// not a failure.
const (
	WaitNotCurrent     = "not_current"
	WaitNoQuorum       = "no_quorum"
	WaitLevel          = models.ReasonLevel
	WaitMaintenance    = models.ReasonMaintenance
	WaitTargetUnusable = models.ReasonTargetUnusable
	WaitDraining       = models.CodeNodeDraining
	WaitBusy           = models.ReasonBusy
)

// planned is the loop's memory of one guest.
type planned struct {
	kind, name, target string
	interval           time.Duration
	// firstSeen is when this skep-api first saw the guest's setting.
	firstSeen time.Time
	// missing are the bridges its target's replica_ready says it lacks.
	missing []string
	// st is the last status read, at readAt.
	st     models.ReplicationStatus
	readAt time.Time
	read   bool
	// lastStart and lastEnd are the last run's; refusals the runs refused
	// in a row before a task (by the target or the agent), the last at
	// refusedAt; reason the last failure's reason.
	lastStart, lastEnd, refusedAt time.Time
	refusals                      int
	reason                        string
	// waiting is D7's reason, until waitUntil, with the error's message
	// (review fix H2); logged the reason last logged.
	waiting, waitMsg string
	waitUntil        time.Time
	logged           string
	// found is an unfinished guest.replicate this process did not start
	// (D8); inRun says a run of this process was going at the last look.
	found string
	inRun bool
}

func (p *planned) fails() int { return p.st.FailuresInARow + p.refusals }

func (p *planned) running() bool { return p.inRun || p.found != "" }

// due is when the next run is due; ok is false while a run is going.
func (p *planned) due() (time.Time, bool) {
	if p.running() {
		return time.Time{}, false
	}
	var d time.Time
	switch f := p.fails(); {
	case f > 0:
		b := RetryAfter << min(f-1, 16)
		if b > p.interval {
			b = p.interval
		}
		d = p.lastEnd.Add(b)
	case !p.lastStart.IsZero():
		// interval after the last run's start; a run that outlasted it is
		// not doubled: the next is due at the first such point after its
		// end.
		d = p.lastStart.Add(p.interval)
		if p.lastEnd.After(d) && p.interval > 0 {
			d = p.lastStart.Add((p.lastEnd.Sub(p.lastStart)/p.interval + 1) * p.interval)
		}
	default:
		// No finished run: FirstAfter after the setting was first seen
		// here (review fix H1).
		d = p.firstSeen.Add(FirstAfter)
	}
	if p.waitUntil.After(d) {
		d = p.waitUntil
	}
	return d, true
}

// clearing is a clear that could not be submitted (D10).
type clearing struct {
	kind    string
	lastTry time.Time
}

// schedCaller is the actor of the scheduler's runs and clears (D5), with
// a request ID of its own: no user request carries one, and the node
// envelope that asks the target for its base needs one.
func schedCaller(ctx context.Context) context.Context {
	var b [12]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	ctx = httpkit.WithRequestIDValue(ctx, id)
	return agentproto.WithCaller(ctx, agentproto.Caller{ActorID: haapi.ActorReplication, ActorName: haapi.ActorReplication, RequestID: id})
}

// RunSchedule is the scheduler until ctx ends (D2): it follows ha-read as
// the upkeep does, a long poll of at most haapi.MaxWait, and makes a pass
// after each answer, so at each change and at least every 5 s.
func (s *Service) RunSchedule(ctx context.Context) {
	var after uint64
	var last *haapi.Answer
	for ctx.Err() == nil {
		// A slot given back ends the long poll early: the pass that
		// follows reads that guest's status first (step 9a-3a, D1).
		rctx, cancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-s.wake:
				cancel()
			case <-rctx.Done():
			}
		}()
		a, err := s.o.HA.Read(rctx, after, haapi.MaxWait)
		woken := ctx.Err() == nil && rctx.Err() != nil
		cancel()
		if err != nil && woken && last != nil {
			s.Pass(ctx, *last)
			continue
		}
		if err != nil {
			s.setSkip(WaitNotCurrent)
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		s.Pass(ctx, a)
		after, last = a.Index, &a
	}
}

func (s *Service) setSkip(why string) {
	s.mu.Lock()
	s.skip = why
	s.mu.Unlock()
}

// Pass is one pass of the scheduler. It does nothing at all, no agent
// call and no node call, unless the answer is current, the feature level
// is 2 and this node has quorum (D2).
func (s *Service) Pass(ctx context.Context, a haapi.Answer) {
	switch {
	case !a.Current:
		s.setSkip(WaitNotCurrent)
		return
	case a.FeatureLevel < 2:
		s.setSkip(WaitLevel)
		return
	case !s.quorum():
		s.setSkip(WaitNoQuorum)
		return
	}
	s.setSkip("")
	now := s.now()
	s.follow(a, now)
	s.clearAgain(ctx, now)
	s.mu.Lock()
	ids := make([]string, 0, len(s.plan))
	for id := range s.plan {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		s.observe(ctx, id, now)
	}
	s.startDue(ctx, now)
}

// follow brings the plan in line with the answer: a guest this node owns
// with a setting is added or updated; any other is dropped, and nothing
// more is done for it (D9). Clears waiting to be submitted again are
// dropped when the guest has a setting again or this node no longer owns
// it (D10).
func (s *Service) follow(a haapi.Answer, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	owned := map[string]haapi.Guest{}
	for _, g := range a.Guests {
		if g.Owner == a.NodeID {
			owned[g.ID] = g
		}
	}
	for id := range s.plan {
		if g, ok := owned[id]; !ok || g.Replication == nil {
			delete(s.plan, id)
			s.log.Debug("replication schedule: the guest is no longer replicated from this node", "guest_id", id)
		}
	}
	for id := range s.clears {
		if g, ok := owned[id]; !ok || g.Replication != nil {
			delete(s.clears, id)
		}
	}
	for id, g := range owned {
		if g.Replication == nil {
			continue
		}
		p := s.plan[id]
		if p == nil {
			p = &planned{firstSeen: now}
			s.plan[id] = p
		}
		p.kind, p.name, p.target = g.Kind, g.Name, g.Replication.Target
		p.interval = time.Duration(g.Replication.IntervalS) * time.Second
		p.missing = nil
		if r, ok := g.Ready(g.Replication.Target); ok {
			p.missing = slices.Clone(r.MissingBridges)
		}
	}
}

// observe updates one guest's runs: a run of this process going, its end,
// an unfinished task found by the status read and its end (D8), or the
// first read (D3).
func (s *Service) observe(ctx context.Context, id string, now time.Time) {
	s.mu.Lock()
	p := s.plan[id]
	if p == nil {
		s.mu.Unlock()
		return
	}
	_, inRun := s.runs[id]
	refresh := !p.read || s.reread[id]
	switch {
	case inRun:
		p.inRun = true
		s.mu.Unlock()
		return
	case p.inRun:
		p.inRun, refresh = false, true
	}
	found := p.found
	s.mu.Unlock()
	if found != "" {
		t, err := s.o.Agent.Task(schedCaller(ctx), found)
		if err == nil && !t.Status.Terminal() {
			return
		}
		refresh = true
	}
	if refresh {
		s.refresh(ctx, id, now)
	}
}

// refresh is one status read of a guest (D1, D3), applied to the plan. A
// guest the agent does not hold is dropped (D9).
func (s *Service) refresh(ctx context.Context, id string, now time.Time) {
	s.mu.Lock()
	p := s.plan[id]
	if p == nil {
		s.mu.Unlock()
		return
	}
	kind := p.kind
	s.mu.Unlock()
	st, err := s.o.Agent.ReplicationStatus(schedCaller(ctx), models.ReplicateRequest{Kind: kind, GuestID: id})
	s.mu.Lock()
	defer s.mu.Unlock()
	if p = s.plan[id]; p == nil {
		return
	}
	switch {
	case errors.Is(err, models.ErrNotFound):
		delete(s.plan, id)
		s.log.Debug("replication schedule: this node's agent does not hold the guest", "guest_id", id)
		return
	case err != nil:
		s.log.Debug("replication schedule: the guest's status cannot be read", "guest_id", id, "error", err)
		return
	}
	p.st, p.readAt, p.read = st, now, true
	delete(s.reread, id)
	p.found = ""
	if _, mine := s.runs[id]; !mine && st.RunningTaskID != "" {
		p.found = st.RunningTaskID
	}
	if l := st.Last; l != nil {
		if l.StartedAt != nil {
			p.lastStart = *l.StartedAt
		} else if l.FinishedAt != nil {
			p.lastStart = *l.FinishedAt
		}
		if l.FinishedAt != nil && l.FinishedAt.After(p.refusedAt) {
			p.lastEnd = *l.FinishedAt
			if l.Status == models.TaskSucceeded {
				p.refusals = 0
			}
		}
		if l.Status == models.TaskFailed {
			p.reason = cmp(l.Reason, l.ErrorCode)
		}
	}
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// startDue starts the runs that are due, the one due longest first, while
// fewer than MaxScheduledRuns go in this skep-api (D4, D6).
func (s *Service) startDue(ctx context.Context, now time.Time) {
	type cand struct {
		id  string
		due time.Time
	}
	var due []cand
	s.mu.Lock()
	for id, p := range s.plan {
		if _, busy := s.runs[id]; busy {
			continue
		}
		if d, ok := p.due(); ok && !d.After(now) {
			due = append(due, cand{id, d})
		}
	}
	s.mu.Unlock()
	sort.Slice(due, func(i, j int) bool {
		if due[i].due.Equal(due[j].due) {
			return due[i].id < due[j].id
		}
		return due[i].due.Before(due[j].due)
	})
	for _, c := range due {
		s.mu.Lock()
		p := s.plan[c.id]
		full := len(s.runs) >= MaxScheduledRuns
		stale := p != nil && now.Sub(p.readAt) > p.interval
		s.mu.Unlock()
		if full {
			return
		}
		if p == nil {
			continue
		}
		if stale {
			// D3: read again before a run when the last read is older than
			// the interval; a run found then is waited for.
			s.refresh(ctx, c.id, now)
			s.mu.Lock()
			p = s.plan[c.id]
			var ok bool
			var d time.Time
			if p != nil {
				d, ok = p.due()
			}
			s.mu.Unlock()
			if !ok || d.After(now) {
				continue
			}
		}
		s.mu.Lock()
		kind := p.kind
		s.mu.Unlock()
		if err := s.reserveScheduled(c.id); err != nil {
			continue
		}
		s.starting.Add(1)
		go func() {
			defer s.starting.Done()
			t, err := s.launchFn(schedCaller(s.ctx), kind, c.id)
			s.launched(c.id, t, err)
		}()
	}
}

// reserveScheduled is reserve with D6's limit checked under the same lock.
func (s *Service) reserveScheduled(guestID string) error {
	s.mu.Lock()
	full := len(s.runs) >= MaxScheduledRuns
	s.mu.Unlock()
	if full {
		return refused(models.ReasonBusy, "two replications are going here")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.runs[guestID]; busy || s.stopped || len(s.runs) >= MaxScheduledRuns {
		return refused(models.ReasonBusy, "a replication of this guest is going on here")
	}
	s.runs[guestID] = ""
	s.wg.Add(1)
	return nil
}

// launch is a scheduled run once its slot is reserved (D5): Run's check,
// the target's base and the submission, as a user's run. A target that
// cannot be asked, or that refuses without quorum or not current (review
// fix H3), is told apart from one that refused otherwise. On an error the
// slot is released.
func (s *Service) launch(ctx context.Context, kind, guestID string) (models.Task, error) {
	pre, err := s.check(ctx, kind, guestID, "")
	var t models.Task
	if err == nil {
		var r models.TargetReplica
		if r, err = s.targetBase(ctx, pre.target, guestID); err != nil && targetWaits(refusalReason(err)) {
			err = targetUnreachable{err}
		} else if err == nil {
			t, err = s.submit(ctx, pre, kind, guestID, r)
		}
	}
	if err != nil {
		s.release(guestID)
	}
	return t, err
}

// targetWaits says whether a target's answer to the ask for its base
// makes the guest wait: no answer at all, or the target's refusal without
// quorum or not current (review fix H3). not_target and every other
// refusal are failures.
func targetWaits(reason string) bool {
	return reason == "" || reason == WaitNoQuorum || reason == ReasonNotCurrent
}

// targetUnreachable is a target that could not be asked for its base, or
// that cannot answer now.
type targetUnreachable struct{ err error }

func (e targetUnreachable) Error() string { return e.err.Error() }
func (e targetUnreachable) Unwrap() error { return e.err }

// Outcomes of a scheduled run that did not start.
const (
	outFailed = iota
	outWait15
	outWait60
	outDrop
)

// classify says what a scheduled run's error means (D4, D7, D9).
func classify(err error) (int, string) {
	var me *models.Error
	var tu targetUnreachable
	switch {
	case errors.As(err, &tu):
		return outWait15, WaitTargetUnusable
	case errors.Is(err, models.ErrNotFound):
		return outDrop, models.ReasonNotFound
	case !errors.As(err, &me):
		return outFailed, "error"
	case me.Code == auth.CodeNoQuorum:
		return outWait15, WaitNoQuorum
	case me.Code == models.CodeNodeDraining:
		return outWait60, WaitDraining
	case me.Code == httpkit.CodeNotFound:
		return outDrop, models.ReasonNotFound
	case me.Code == models.CodeResourceBusy && me.Details["reason"] == models.ReasonMoving:
		// A move holds the guest (D28): a wait, not a failure.
		return outWait60, models.ReasonMoving
	case me.Code == models.CodeResourceBusy:
		// The agent's gate: another task holds the guest (step 9a-3c,
		// D30). A wait, with the gate's words.
		return outWait60, WaitBusy
	case me.Code != models.CodeReplicationRefused:
		return outFailed, me.Code
	}
	switch r := refusalReason(err); r {
	case models.ReasonMaintenance, models.ReasonTargetUnusable, models.ReasonLevel:
		return outWait15, r
	case models.ReasonBusy:
		return outWait60, WaitBusy
	case models.ReasonMoving, models.ReasonConverting:
		// D28 (amendment 9): a move, on this node or the target.
		return outWait60, r
	case models.ReasonNotOwner, models.ReasonNotConfigured, models.ReasonNotFound:
		return outDrop, r
	default:
		return outFailed, r
	}
}

// launched records a scheduled run's start or why it did not start.
func (s *Service) launched(id string, t models.Task, err error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.plan[id]
	if p == nil {
		return
	}
	if err == nil {
		p.inRun, p.lastStart, p.waitUntil = true, now, time.Time{}
		s.wait(p, id, "", "")
		s.log.Debug("replication schedule: a copy started", "guest_id", id, "task_id", t.ID)
		return
	}
	out, why := classify(err)
	switch out {
	case outDrop:
		delete(s.plan, id)
		s.log.Debug("replication schedule: the guest is no longer replicated from this node", "guest_id", id, "reason", why)
	case outWait15, outWait60:
		every := WaitEvery
		if out == outWait60 {
			every = RetryAfter
		}
		p.waitUntil = now.Add(every)
		s.wait(p, id, why, errText(err))
	default:
		p.refusals++
		p.refusedAt, p.lastEnd, p.reason, p.waitUntil = now, now, why, time.Time{}
		s.wait(p, id, "", "")
		s.log.Warn("replication schedule: a copy was refused", "guest_id", id, "reason", why, "error", err)
	}
}

// wait sets a guest's waiting reason and its message, and logs one line,
// with the message, per change of the reason (D7, review fix H2).
func (s *Service) wait(p *planned, id, why, msg string) {
	p.waiting, p.waitMsg = why, msg
	if why == p.logged {
		return
	}
	p.logged = why
	if why == "" {
		s.log.Info("replication schedule: the guest no longer waits", "guest_id", id)
		return
	}
	s.log.Info("replication schedule: a due copy waits", "guest_id", id, "reason", why, "message", msg)
}

// errText is an error's message in words: a Skep error's message, else
// the error's text.
func errText(err error) string {
	var me *models.Error
	if errors.As(err, &me) && me.Message != "" {
		return me.Message
	}
	return err.Error()
}

// RememberClear keeps a clear that could not be submitted, to submit it
// again (D10). Memory only.
func (s *Service) RememberClear(kind, guestID string) {
	s.mu.Lock()
	s.clears[guestID] = &clearing{kind: kind, lastTry: s.now()}
	s.mu.Unlock()
}

// clearAgain submits each remembered clear again every ClearEvery until
// the agent accepts it or no longer holds the guest; follow drops it when
// the guest has a setting again or this node no longer owns it (D10).
func (s *Service) clearAgain(ctx context.Context, now time.Time) {
	s.mu.Lock()
	var due []string
	for id, c := range s.clears {
		if now.Sub(c.lastTry) >= ClearEvery {
			c.lastTry = now
			due = append(due, id)
		}
	}
	kinds := map[string]string{}
	for _, id := range due {
		kinds[id] = s.clears[id].kind
	}
	s.mu.Unlock()
	sort.Strings(due)
	for _, id := range due {
		t, err := s.o.Agent.ClearReplication(schedCaller(ctx), models.ReplicationGuest{Kind: kinds[id], GuestID: id})
		var me *models.Error
		gone := errors.Is(err, models.ErrNotFound) || (errors.As(err, &me) && me.Code == httpkit.CodeNotFound)
		if err == nil || gone {
			s.mu.Lock()
			delete(s.clears, id)
			s.mu.Unlock()
		}
		switch {
		case err == nil:
			s.log.Info("replication schedule: the clear of replication snapshots was submitted again", "guest_id", id, "task_id", t.ID)
		case !gone:
			s.log.Debug("replication schedule: the clear is still refused", "guest_id", id, "error", err)
		}
	}
}

// waitScheduled waits for the scheduled starts under way (tests).
func (s *Service) waitScheduled() { s.starting.Wait() }
