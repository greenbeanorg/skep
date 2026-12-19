package dailybackup

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// planned is the loop's memory of one guest with a job.
type planned struct {
	kind, name string
	keep       int64
	// st is the last status read, at readAt; read says there was one.
	st     models.BackupStatus
	readAt time.Time
	read   bool
	// task is the daily backup this process started, until it ends.
	task string
	// refusals are the daily backups refused before a task since the last
	// succeeded one, the last at refusedAt, with its reason.
	refusals  int
	refusedAt time.Time
	refusal   string
	// refusalMsg is the last refusal's words (step 9a-4, D1).
	refusalMsg string
	// waiting is D18's reason, until waitUntil, with its words; logged
	// the reason last logged; waitSince when it began (D20's order).
	waiting, waitMsg string
	waitUntil        time.Time
	logged           string
}

func (p *planned) fails() int { return p.st.DailyFailuresInARow + p.refusals }

func (p *planned) running() bool { return p.task != "" || p.st.RunningTaskID != "" }

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.UTC().Date()
	by, bm, bd := b.UTC().Date()
	return ay == by && am == bm && ad == bd
}

// atHour is the UTC day of t at hour.
func atHour(t time.Time, hour int) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, hour, 0, 0, 0, time.UTC)
}

// lastEnd is when the last daily backup, or the last refusal, ended.
func (p *planned) lastEnd() time.Time {
	e := p.refusedAt
	if l := p.st.LastDaily; l != nil && l.FinishedAt != nil && l.FinishedAt.After(e) {
		e = *l.FinishedAt
	}
	return e
}

// next is when the next daily backup is due (D17, D19), ignoring a wait;
// ok is false while one runs or before the first status read.
func (p *planned) next(now time.Time) (time.Time, bool) {
	if !p.read || p.running() {
		return time.Time{}, false
	}
	today := atHour(now, p.st.DailyHour)
	tomorrow := today.AddDate(0, 0, 1)
	end := p.lastEnd()
	if f := p.fails(); f > 0 && sameDay(end, now) {
		// A failure today: tried again the same day, 10 min after it
		// ended, doubled with each failure in a row, at most 2 h.
		b := RetryAfter << min(f-1, 16)
		if b > RetryCap {
			b = RetryCap
		}
		if d := end.Add(b); sameDay(d, now) {
			return maxTime(d, today), true
		}
		return tomorrow, true
	}
	if l := p.st.LastDaily; l != nil && l.StartedAt != nil && sameDay(*l.StartedAt, now) {
		return tomorrow, true
	}
	return today, true
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// RunSchedule is the scheduler until ctx ends (D15): it follows ha-read, a
// long poll of at most haapi.MaxWait, and makes a pass after each answer,
// so at each change and at least every 5 s.
func (s *Service) RunSchedule(ctx context.Context) {
	var after uint64
	for ctx.Err() == nil {
		a, err := s.o.HA.Read(ctx, after, haapi.MaxWait)
		if err != nil {
			// skep-cluster does not answer: the last current answer's
			// jobs go on (D16).
			s.Pass(ctx, haapi.Answer{})
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		s.Pass(ctx, a)
		after = a.Index
	}
}

// Pass is one pass (D16): a current answer with quorum sets the jobs;
// otherwise the last current answer's jobs go on. A process that has read
// no current answer, or below level 2, does nothing at all.
func (s *Service) Pass(ctx context.Context, a haapi.Answer) {
	now := s.o.Now().UTC()
	q := a.Current && s.quorum()
	s.mu.Lock()
	if q {
		s.seen, s.level = true, a.FeatureLevel
		s.follow(a)
	}
	if s.seen && s.quorumless != !q {
		s.quorumless = !q
		if !q {
			s.log.Warn("daily backups run without quorum: the jobs of the last current answer are used, and keep N is not applied")
		} else {
			s.log.Info("daily backups run with quorum again")
		}
	}
	if !s.seen || s.level < 2 {
		s.mu.Unlock()
		return
	}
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

// follow brings the plan in line with a current answer: a guest this node
// owns with a job is added or updated; any other is dropped. s.mu is
// held.
func (s *Service) follow(a haapi.Answer) {
	owned := map[string]haapi.Guest{}
	for _, g := range a.Guests {
		if g.Owner == a.NodeID && g.BackupJob != nil {
			owned[g.ID] = g
		}
	}
	for id := range s.plan {
		if _, ok := owned[id]; !ok {
			delete(s.plan, id)
			s.log.Debug("daily backups: the guest has no job on this node", "guest_id", id)
		}
	}
	for id, g := range owned {
		p := s.plan[id]
		if p == nil {
			p = &planned{}
			s.plan[id] = p
		}
		p.kind, p.name, p.keep = g.Kind, g.Name, g.BackupJob.Keep
	}
}

// observe follows one guest's run and reads its status when it is first
// seen, when a run ends, and at least once a minute (D17).
func (s *Service) observe(ctx context.Context, id string, now time.Time) {
	s.mu.Lock()
	p := s.plan[id]
	if p == nil {
		s.mu.Unlock()
		return
	}
	task := p.task
	refresh := !p.read || now.Sub(p.readAt) >= ReadEvery
	s.mu.Unlock()
	if task != "" {
		cctx, cancel := context.WithTimeout(caller(ctx), agentCall)
		t, err := s.o.Agent.Task(cctx, task)
		cancel()
		if err == nil && !t.Status.Terminal() {
			return
		}
		s.mu.Lock()
		if p = s.plan[id]; p != nil {
			p.task = ""
		}
		if s.run == id {
			s.run = ""
		}
		s.mu.Unlock()
		refresh = true
	}
	if refresh {
		s.refresh(ctx, id, now)
	}
}

// refresh is one status read of a guest. A guest the agent does not hold
// is dropped.
func (s *Service) refresh(ctx context.Context, id string, now time.Time) {
	s.mu.Lock()
	p := s.plan[id]
	if p == nil {
		s.mu.Unlock()
		return
	}
	kind := p.kind
	s.mu.Unlock()
	cctx, cancel := context.WithTimeout(caller(ctx), agentCall)
	st, err := s.o.Agent.BackupStatus(cctx, models.BackupStatusRequest{Kind: kind, GuestID: id})
	cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if p = s.plan[id]; p == nil {
		return
	}
	switch {
	case notFound(err):
		delete(s.plan, id)
		s.log.Debug("daily backups: this node's agent does not hold the guest", "guest_id", id)
		return
	case err != nil:
		s.log.Debug("daily backups: the guest's status cannot be read", "guest_id", id, "error", err)
		return
	}
	p.st, p.readAt, p.read = st, now, true
	if l := st.LastDaily; l != nil && l.Status == models.TaskSucceeded && l.FinishedAt != nil && l.FinishedAt.After(p.refusedAt) {
		p.refusals, p.refusal, p.refusalMsg = 0, "", ""
	}
}

func notFound(err error) bool {
	var me *models.Error
	return errors.Is(err, models.ErrNotFound) || (errors.As(err, &me) && me.Code == httpkit.CodeNotFound)
}

// startDue starts the daily backup due longest, one at a time per
// skep-api (D20), after a fresh status read (D17).
func (s *Service) startDue(ctx context.Context, now time.Time) {
	type cand struct {
		id  string
		due time.Time
	}
	var due []cand
	s.mu.Lock()
	if s.run != "" {
		s.mu.Unlock()
		return
	}
	for id, p := range s.plan {
		d, ok := p.next(now)
		if !ok || now.Before(p.waitUntil) || now.Before(d) {
			continue
		}
		due = append(due, cand{id, d})
	}
	s.mu.Unlock()
	sort.Slice(due, func(i, j int) bool {
		if due[i].due.Equal(due[j].due) {
			return due[i].id < due[j].id
		}
		return due[i].due.Before(due[j].due)
	})
	for _, c := range due {
		s.refresh(ctx, c.id, now)
		s.mu.Lock()
		p := s.plan[c.id]
		var ok bool
		var d time.Time
		if p != nil {
			d, ok = p.next(now)
		}
		if !ok || now.Before(d) {
			s.mu.Unlock()
			continue
		}
		req := models.BackupRequest{Kind: p.kind, GuestID: c.id}
		s.mu.Unlock()
		// Keep N only with a current answer and quorum now (D21).
		if a, err := s.o.HA.Read(ctx, 0, 0); err == nil && a.Current && s.quorum() {
			if g, found := a.Find(c.id); found && g.Owner == a.NodeID && g.BackupJob != nil {
				req.Keep = int(g.BackupJob.Keep)
			}
		}
		cctx, cancel := context.WithTimeout(caller(ctx), agentCall)
		t, err := s.o.Agent.Backup(cctx, req)
		cancel()
		if s.launched(c.id, t, err, now) {
			return
		}
	}
}

// launched records a daily backup's start, or why it did not start; it
// says whether one now runs.
func (s *Service) launched(id string, t models.Task, err error, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.plan[id]
	if p == nil {
		return false
	}
	if err == nil {
		p.task, s.run = t.ID, id
		s.wait(p, id, "", "", now)
		s.log.Info("daily backups: a daily backup started", "guest_id", id, "task_id", t.ID)
		return true
	}
	why, every, failed := classify(err)
	switch {
	case notFound(err):
		delete(s.plan, id)
	case !failed:
		p.waitUntil = now.Add(every)
		s.wait(p, id, why, errText(err), now)
	default:
		p.refusals++
		p.refusedAt, p.refusal, p.refusalMsg = now, why, clip(errText(err), models.MaxRefusalMessage)
		s.wait(p, id, "", "", now)
		s.log.Warn("daily backups: a daily backup was refused", "guest_id", id, "reason", why, "error", err)
	}
	return false
}

// classify says what an error starting a daily backup means (D18): a wait
// and when to try again, or a failure.
func classify(err error) (why string, every time.Duration, failed bool) {
	var me *models.Error
	switch {
	case !errors.As(err, &me):
		return WaitAgent, WaitAgent15, false
	case me.Code == models.CodeResourceBusy:
		return WaitBusy, WaitBusy60, false
	case me.Code == models.CodeNodeDraining && me.Details["reason"] == models.ReasonMaintenance:
		return WaitMaintenance, WaitBusy60, false
	case me.Code == models.CodeNodeDraining:
		return WaitDraining, WaitBusy60, false
	case me.Code == auth.CodeNoQuorum:
		return WaitAgent, WaitAgent15, false
	case me.Code == models.CodeAgentUnavailable:
		// The agent client's own error (review fix F2): a wait, as an
		// agent that does not answer is (step 9a-3c).
		return WaitAgent, WaitAgent15, false
	case me.Code == models.CodeBackupRefused && me.Details["reason"] == models.ReasonBusy:
		return WaitBusy, WaitBusy60, false
	}
	if r, _ := me.Details["reason"].(string); r != "" {
		return r, 0, true
	}
	return me.Code, 0, true
}

// wait sets a guest's waiting reason and words, and logs one line per
// change of the reason (D18). s.mu is held.
func (s *Service) wait(p *planned, id, why, msg string, now time.Time) {
	p.waiting, p.waitMsg = why, msg
	if why == "" {
		p.waitUntil = time.Time{}
	}
	if why == p.logged {
		return
	}
	p.logged = why
	if why == "" {
		s.log.Info("daily backups: the guest no longer waits", "guest_id", id)
		return
	}
	s.log.Info("daily backups: a due daily backup waits", "guest_id", id, "reason", why, "message", msg)
}

// errText is an error's words: a Skep error's message, else the error's
// text.
func errText(err error) string {
	var me *models.Error
	if errors.As(err, &me) && me.Message != "" {
		return me.Message
	}
	return "this node's agent does not answer: " + err.Error()
}

// clip is s cut to at most n characters.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// lastRefusal is the newest daily backup refused before a task existed,
// or nil when there is none or a daily backup has finished after it, the
// rule Health uses (step 9a-4, D1). s.mu is held.
func (p *planned) lastRefusal() *models.BackupRefusal {
	if p.refusal == "" || p.refusedAt.IsZero() {
		return nil
	}
	if l := p.st.LastDaily; l != nil && l.FinishedAt != nil && l.FinishedAt.After(p.refusedAt) {
		return nil
	}
	return &models.BackupRefusal{At: p.refusedAt, Reason: p.refusal, Message: p.refusalMsg}
}
