package dailybackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agentclient"
	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/backup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	nodeA  = "aaaaaaaa-1111-4222-8333-444444444444"
	nodeB  = "bbbbbbbb-1111-4222-8333-444444444444"
	guestA = "11111111-1111-4222-8333-444444444444"
	guestB = "22222222-1111-4222-8333-444444444444"
	guestC = "33333333-1111-4222-8333-444444444444"
)

// fakeTask is one guest.backup of the fake agent.
type fakeTask struct {
	id, guest, actor string
	keep             int
	status           models.TaskStatus
	started          time.Time
	finished         *time.Time
	reason           string
}

// fakeAgent answers the status read from its own tasks as the real agent
// does (D9), and refuses as it does: a second backup of a guest at the
// gate (resource_busy), keep out of bounds (invalid), a guest it does not
// hold (not found).
type fakeAgent struct {
	mu      sync.Mutex
	now     func() time.Time
	hour    int
	held    map[string]bool
	tasks   []*fakeTask
	refuse  error // the next Backup's answer
	down    bool
	reads   int
	callers []string
	n       int
}

func (f *fakeAgent) status(guest string) models.BackupStatus {
	st := models.BackupStatus{GuestID: guest, DailyHour: f.hour, Configured: true, CanBackUp: true}
	// The agent's own rule over its tasks, newest first.
	var list []tasks.Task
	for i := len(f.tasks) - 1; i >= 0; i-- {
		t := f.tasks[i]
		if t.guest != guest {
			continue
		}
		s := t.started
		tt := tasks.Task{ID: t.id, Status: t.status, Actor: models.TaskActor{ID: t.actor}, StartedAt: &s, FinishedAt: t.finished}
		if t.reason != "" {
			tt.ErrorDetails = map[string]any{"reason": t.reason}
		}
		list = append(list, tt)
	}
	backup.Daily(&st, list)
	return st
}

func (f *fakeAgent) BackupStatus(ctx context.Context, req models.BackupStatusRequest) (models.BackupStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return models.BackupStatus{}, errors.New("dial unix: connection refused")
	}
	f.reads++
	if !f.held[req.GuestID] {
		return models.BackupStatus{}, fmt.Errorf("no such guest: %w", models.ErrNotFound)
	}
	return f.status(req.GuestID), nil
}

func (f *fakeAgent) Backup(ctx context.Context, req models.BackupRequest) (models.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, _ := agentproto.CallerFrom(ctx)
	f.callers = append(f.callers, c.ActorID)
	if f.down {
		return models.Task{}, errors.New("dial unix: connection refused")
	}
	if err := f.refuse; err != nil {
		f.refuse = nil
		return models.Task{}, err
	}
	if req.Keep != 0 && (req.Keep < 1 || req.Keep > 365) {
		return models.Task{}, models.Invalid("keep must be from 1 to 365, or absent")
	}
	if st := f.status(req.GuestID); st.RunningTaskID != "" {
		return models.Task{}, &models.Error{Code: models.CodeResourceBusy, Message: "busy with " + st.RunningTaskID, Details: map[string]any{"task_id": st.RunningTaskID}}
	}
	f.n++
	t := &fakeTask{id: fmt.Sprintf("t%d", f.n), guest: req.GuestID, actor: c.ActorID, keep: req.Keep, status: models.TaskRunning, started: f.now()}
	f.tasks = append(f.tasks, t)
	return models.Task{ID: t.id, Status: t.status}, nil
}

func (f *fakeAgent) Task(ctx context.Context, id string) (models.TaskDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.tasks {
		if t.id == id {
			return models.TaskDetail{Task: models.Task{ID: id, Status: t.status}}, nil
		}
	}
	return models.TaskDetail{}, models.ErrNotFound
}

// finish ends the newest task of a guest.
func (f *fakeAgent) finish(guest string, status models.TaskStatus, reason string) *fakeTask {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.tasks) - 1; i >= 0; i-- {
		if t := f.tasks[i]; t.guest == guest && !t.status.Terminal() {
			now := f.now()
			t.status, t.finished, t.reason = status, &now, reason
			return t
		}
	}
	return nil
}

func (f *fakeAgent) dailies(guest string) []*fakeTask {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*fakeTask
	for _, t := range f.tasks {
		if t.guest == guest && t.actor == audit.ActorBackup {
			out = append(out, t)
		}
	}
	return out
}

// fakeHA answers ha-read and records ha-write; writeErrs answer the
// writes in turn.
type fakeHA struct {
	mu        sync.Mutex
	ans       haapi.Answer
	down      bool
	writes    []haapi.WriteRequest
	writeErrs []error
}

func (h *fakeHA) Read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.down {
		return haapi.Answer{}, haapi.ErrNoAnswer
	}
	a := h.ans
	a.Guests = append([]haapi.Guest(nil), h.ans.Guests...)
	return a, nil
}

func (h *fakeHA) Write(ctx context.Context, req haapi.WriteRequest) (haapi.WriteResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writes = append(h.writes, req)
	if len(h.writeErrs) > 0 {
		err := h.writeErrs[0]
		h.writeErrs = h.writeErrs[1:]
		if err != nil {
			return haapi.WriteResult{}, err
		}
	}
	var d haapi.BackupJobData
	json.Unmarshal(req.Data, &d)
	for i, g := range h.ans.Guests {
		if g.ID == d.GuestID {
			if d.Enabled {
				h.ans.Guests[i].BackupJob = &clusterstate.BackupJob{Keep: d.Keep}
			} else {
				h.ans.Guests[i].BackupJob = nil
			}
		}
	}
	h.ans.Index++
	return haapi.WriteResult{Index: h.ans.Index, Outcome: OutcomeApplied}, nil
}

func (h *fakeHA) setJob(guest string, keep int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, g := range h.ans.Guests {
		if g.ID == guest {
			if keep == 0 {
				h.ans.Guests[i].BackupJob = nil
			} else {
				h.ans.Guests[i].BackupJob = &clusterstate.BackupJob{Keep: keep}
			}
		}
	}
	h.ans.Index++
}

type rig struct {
	t      *testing.T
	svc    *Service
	agent  *fakeAgent
	ha     *fakeHA
	now    time.Time
	quorum bool
	mu     sync.Mutex
}

var day0 = time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)

func (r *rig) clock() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now }

// at sets the clock to day0 plus d and makes one pass with the current
// answer.
func (r *rig) at(d time.Duration) {
	r.t.Helper()
	r.mu.Lock()
	r.now = day0.Add(d)
	r.mu.Unlock()
	a, _ := r.ha.Read(context.Background(), 0, 0)
	r.svc.Pass(context.Background(), a)
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, quorum: true}
	r.agent = &fakeAgent{now: r.clock, hour: 2, held: map[string]bool{guestA: true, guestB: true, guestC: true}}
	r.ha = &fakeHA{ans: haapi.Answer{NodeID: nodeA, FeatureLevel: 2, Current: true, Index: 1, Guests: []haapi.Guest{
		{ID: guestA, Kind: "container", Name: "bj-j1", Owner: nodeA, BackupJob: &clusterstate.BackupJob{Keep: 2}},
		{ID: guestB, Kind: "vm", Name: "bj-v1", Owner: nodeA},
		{ID: guestC, Kind: "vm", Name: "other", Owner: nodeB, BackupJob: &clusterstate.BackupJob{Keep: 3}},
	}}}
	r.svc = New(Options{Agent: r.agent, HA: r.ha, Quorum: func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.quorum },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: r.clock})
	return r
}

func (r *rig) want(what string, guest string, n int) {
	r.t.Helper()
	if got := len(r.agent.dailies(guest)); got != n {
		r.t.Fatalf("%s: %d daily backups of %s, want %d", what, got, guest, n)
	}
}

// V7 (D16, D17): not before the hour; at the first pass at or after it,
// one daily backup by skep:backup with keep N; none while it runs; none
// after it the same day, after a restart either; the next day at the hour.
// Only the guest this node owns with a job.
func TestDailyAtTheHour(t *testing.T) {
	r := newRig(t)
	r.at(1*time.Hour + 59*time.Minute)
	r.want("before the hour", guestA, 0)
	r.at(2 * time.Hour)
	r.want("at the hour", guestA, 1)
	if d := r.agent.dailies(guestA)[0]; d.keep != 2 || d.actor != audit.ActorBackup {
		t.Fatalf("keep %d, actor %s", d.keep, d.actor)
	}
	r.want("no job", guestB, 0)
	r.want("another node's", guestC, 0)
	r.at(2*time.Hour + time.Minute)
	r.want("while it runs", guestA, 1)
	r.agent.finish(guestA, models.TaskSucceeded, "")
	r.at(2*time.Hour + 2*time.Minute)
	r.at(23 * time.Hour)
	r.want("the same day", guestA, 1)
	v, err := r.svc.View(ctxUser(), "container", guestA)
	if err != nil || v.Schedule.NextRunAt == nil || !v.Schedule.NextRunAt.Equal(day0.Add(26*time.Hour)) || v.Schedule.LastDaily == nil {
		t.Fatalf("view %+v %v", v.Schedule, err)
	}
	r.svc = New(r.svc.o) // a restart
	r.at(23*time.Hour + time.Minute)
	r.want("after a restart", guestA, 1)
	r.at(26*time.Hour - time.Second)
	r.want("before the next day's hour", guestA, 1)
	r.at(26 * time.Hour)
	r.want("the next day", guestA, 2)
}

// V7 (D17): a job set after the hour is due at once; a missed day is not
// made up (one backup the day after, not two).
func TestJobSetAfterTheHour(t *testing.T) {
	r := newRig(t)
	r.ha.setJob(guestA, 0)
	r.at(10 * time.Hour)
	r.want("no job", guestA, 0)
	r.ha.setJob(guestA, 2)
	r.at(10*time.Hour + 5*time.Second)
	r.want("set after the hour", guestA, 1)
	r.agent.finish(guestA, models.TaskSucceeded, "")
	r.at(10*time.Hour + 10*time.Second)
	// Two days later: one backup, not two.
	r.at(48*time.Hour + 3*time.Hour)
	r.want("a missed day", guestA, 2)
	r.agent.finish(guestA, models.TaskSucceeded, "")
	r.at(48*time.Hour + 3*time.Hour + 10*time.Second)
	r.want("a missed day, no second", guestA, 2)
}

// V7 (D19): a failure is tried again 10 min after it ended, then 20 min,
// doubling, at most 2 h, the same UTC day; the next day starts at the
// hour. Failures show in the view and the health check.
func TestFailureRetries(t *testing.T) {
	r := newRig(t)
	r.at(2 * time.Hour)
	r.at(2*time.Hour + time.Minute)
	r.agent.finish(guestA, models.TaskFailed, models.ReasonDirectoryUnsafe)
	r.at(2*time.Hour + 2*time.Minute) // the end is seen
	if h := r.svc.Health(context.Background()); h != "daily backups: bj-j1: the last daily backup failed (directory_unsafe)" {
		t.Fatalf("health %q", h)
	}
	v, _ := r.svc.View(ctxUser(), "container", guestA)
	if v.Schedule.FailuresInARow != 1 || v.Schedule.NextRunAt == nil || !v.Schedule.NextRunAt.Equal(day0.Add(2*time.Hour+11*time.Minute)) {
		t.Fatalf("schedule %+v", v.Schedule)
	}
	r.at(2*time.Hour + 10*time.Minute + 59*time.Second)
	r.want("before 10 min", guestA, 1)
	r.at(2*time.Hour + 11*time.Minute)
	r.want("at 10 min", guestA, 2)
	r.agent.finish(guestA, models.TaskFailed, models.ReasonDirectoryUnsafe)
	r.at(2*time.Hour + 11*time.Minute + 30*time.Second)
	r.at(2*time.Hour + 30*time.Minute + 59*time.Second)
	r.want("before 20 min", guestA, 2)
	r.at(2*time.Hour + 31*time.Minute)
	r.want("at 20 min", guestA, 3)
	// Eight failures in a row: capped at 2 h.
	for i := 0; i < 5; i++ {
		r.agent.finish(guestA, models.TaskFailed, "x")
		r.agent.tasks = append(r.agent.tasks, &fakeTask{id: fmt.Sprintf("f%d", i), guest: guestA, actor: audit.ActorBackup, status: models.TaskRunning, started: r.clock()})
	}
	end := r.clock()
	r.agent.finish(guestA, models.TaskFailed, "x")
	r.at(end.Sub(day0) + time.Second)
	v, _ = r.svc.View(ctxUser(), "container", guestA)
	if !v.Schedule.NextRunAt.Equal(end.Add(2 * time.Hour)) {
		t.Fatalf("after %d failures: next %v, want %v", v.Schedule.FailuresInARow, v.Schedule.NextRunAt, end.Add(2*time.Hour))
	}
	// Late in the day the retry falls tomorrow: the next day starts at
	// the hour.
	r.at(23*time.Hour + 30*time.Minute)
	n := len(r.agent.dailies(guestA))
	r.agent.finish(guestA, models.TaskFailed, "x")
	r.at(23*time.Hour + 31*time.Minute)
	v, _ = r.svc.View(ctxUser(), "container", guestA)
	if !v.Schedule.NextRunAt.Equal(day0.Add(26 * time.Hour)) {
		t.Fatalf("late failure: next %v", v.Schedule.NextRunAt)
	}
	r.at(26 * time.Hour)
	r.want("the next day", guestA, n+1)
}

// V7 (D18): the gate's resource_busy, the agent's busy, a drain and
// maintenance wait 60 s; the agent not answering waits 15 s; none is a
// failure, each is in the view in words, and the guest is not in the
// health check.
func TestWaitingIsNotFailing(t *testing.T) {
	for _, c := range []struct {
		name  string
		err   error
		why   string
		every time.Duration
	}{
		{"gate", &models.Error{Code: models.CodeResourceBusy, Message: "the guest is busy with task t9", Details: map[string]any{"task_id": "t9"}}, WaitBusy, 60 * time.Second},
		{"agent busy", models.BackupRefused(models.ReasonBusy, "two backups are going on this node", nil), WaitBusy, 60 * time.Second},
		{"draining", &models.Error{Code: models.CodeNodeDraining, Message: "draining for upgrade", Details: map[string]any{"reason": "upgrade"}}, WaitDraining, 60 * time.Second},
		{"maintenance", &models.Error{Code: models.CodeNodeDraining, Message: "in maintenance", Details: map[string]any{"reason": models.ReasonMaintenance}}, WaitMaintenance, 60 * time.Second},
		{"agent down", errors.New("dial unix /var/run/skep/agent.sock: connection refused"), WaitAgent, 15 * time.Second},
		// Review fix F2: the agent client's own error is a wait too.
		{"agent unavailable", agentclient.ErrUnavailable, WaitAgent, 15 * time.Second},
		{"agent unavailable, not sent", errors.Join(agentclient.ErrUnavailable, agentclient.ErrNotSent), WaitAgent, 15 * time.Second},
	} {
		r := newRig(t)
		r.at(2*time.Hour - time.Minute) // first seen, read
		r.agent.refuse = c.err
		r.at(2 * time.Hour)
		v, _ := r.svc.View(ctxUser(), "container", guestA)
		if v.Schedule.Waiting != c.why || v.Schedule.WaitingMessage == "" || v.Schedule.NextRunAt != nil || v.Schedule.FailuresInARow != 0 ||
			v.Schedule.LastRefusal != nil {
			t.Errorf("%s: %+v", c.name, v.Schedule)
			continue
		}
		if h := r.svc.Health(context.Background()); h != "" {
			t.Errorf("%s: health %q", c.name, h)
		}
		r.agent.refuse = c.err
		r.at(2*time.Hour + c.every - time.Second)
		if len(r.agent.callers) != 1 {
			t.Errorf("%s: tried again before %s", c.name, c.every)
		}
		r.at(2*time.Hour + c.every)
		if len(r.agent.callers) != 2 {
			t.Errorf("%s: not tried again at %s (%d)", c.name, c.every, len(r.agent.callers))
		}
		r.at(2*time.Hour + 2*c.every)
		if len(r.agent.dailies(guestA)) != 1 {
			t.Errorf("%s: %d daily backups after the wait", c.name, len(r.agent.dailies(guestA)))
		}
		v, _ = r.svc.View(ctxUser(), "container", guestA)
		if v.Schedule.Waiting != "" {
			t.Errorf("%s: still waiting %q", c.name, v.Schedule.Waiting)
		}
	}
}

// V7 (D18, D19): a refusal that is not a wait (directory_unsafe before a
// task) counts as a failure and is tried again 10 min later.
func TestRefusalIsAFailure(t *testing.T) {
	r := newRig(t)
	r.agent.refuse = models.BackupRefused(models.ReasonDirectoryUnsafe, "the backup directory is not safe", nil)
	r.at(2 * time.Hour)
	if h := r.svc.Health(context.Background()); !strings.Contains(h, "bj-j1: the last daily backup failed (directory_unsafe)") {
		t.Fatalf("health %q", h)
	}
	r.at(2*time.Hour + 9*time.Minute)
	r.want("before 10 min", guestA, 0)
	r.at(2*time.Hour + 10*time.Minute)
	r.want("at 10 min", guestA, 1)
	r.agent.finish(guestA, models.TaskSucceeded, "")
	r.at(2*time.Hour + 11*time.Minute)
	if h := r.svc.Health(context.Background()); h != "" {
		t.Fatalf("health after success %q", h)
	}
}

// V7 (D16, D21): without quorum the last current answer's jobs go on, with
// no keep; a process that has read no current answer runs none; below
// level 2 nothing happens.
func TestWithoutQuorum(t *testing.T) {
	r := newRig(t)
	r.at(time.Hour) // a current answer, before the hour
	r.mu.Lock()
	r.quorum = false
	r.mu.Unlock()
	r.ha.mu.Lock()
	r.ha.ans.Current = false
	r.ha.mu.Unlock()
	r.at(2 * time.Hour)
	r.want("without quorum", guestA, 1)
	if d := r.agent.dailies(guestA)[0]; d.keep != 0 {
		t.Fatalf("keep %d without quorum", d.keep)
	}
	// A new process that never read a current answer.
	r2 := newRig(t)
	r2.ha.ans.Current = false
	r2.at(2 * time.Hour)
	r2.want("no current answer since the start", guestA, 0)
	// Below level 2.
	r3 := newRig(t)
	r3.ha.ans.FeatureLevel = 1
	r3.at(2 * time.Hour)
	r3.want("level 1", guestA, 0)
	if r3.agent.reads != 0 {
		t.Fatalf("level 1: %d status reads", r3.agent.reads)
	}
}

// V7 (D20): one daily backup at a time per skep-api, the guest waiting
// longest first, ties by guest ID.
func TestOneAtATime(t *testing.T) {
	r := newRig(t)
	r.ha.setJob(guestB, 1)
	r.at(2 * time.Hour)
	if a, b := len(r.agent.dailies(guestA)), len(r.agent.dailies(guestB)); a != 1 || b != 0 {
		t.Fatalf("first pass: %d %d", a, b)
	}
	r.at(2*time.Hour + time.Minute)
	if b := len(r.agent.dailies(guestB)); b != 0 {
		t.Fatal("a second daily backup while one runs")
	}
	r.agent.finish(guestA, models.TaskSucceeded, "")
	r.at(2*time.Hour + 2*time.Minute)
	if b := len(r.agent.dailies(guestB)); b != 1 {
		t.Fatal("the second guest did not follow")
	}
}

// V7 (D22): at most five guests named, then how many more.
func TestHealthNamesFive(t *testing.T) {
	r := newRig(t)
	for i := 0; i < 7; i++ {
		id := fmt.Sprintf("%08d-1111-4222-8333-444444444444", i)
		end := day0
		r.svc.plan[id] = &planned{name: fmt.Sprintf("g%d", i), read: true, st: models.BackupStatus{DailyFailuresInARow: 1,
			LastDaily: &models.BackupRun{Status: models.TaskFailed, FinishedAt: &end, Reason: "encrypted"}}}
	}
	r.svc.plan[guestB] = &planned{name: "waits", read: true, waiting: WaitBusy}
	h := r.svc.Health(context.Background())
	if !strings.HasPrefix(h, "daily backups: g0: the last daily backup failed (encrypted); ") || !strings.HasSuffix(h, "g4: the last daily backup failed (encrypted); and 2 more") || strings.Contains(h, "waits") {
		t.Fatalf("health %q", h)
	}
}

func ctxUser() context.Context {
	return agentproto.WithCaller(context.Background(), agentproto.Caller{ActorID: "u-1", ActorName: "admin", RequestID: "req-1"})
}

// V7 (D16): a guest that lost its job, or whose owner is another node now,
// is dropped: no retry of its failure, no further daily backup, and the
// health check no longer names it.
func TestLostJobOrOwnerIsDropped(t *testing.T) {
	r := newRig(t)
	r.at(2 * time.Hour)
	r.agent.finish(guestA, models.TaskFailed, models.ReasonDirectoryUnsafe)
	r.at(2*time.Hour + time.Minute)
	if h := r.svc.Health(context.Background()); !strings.Contains(h, "bj-j1") {
		t.Fatalf("health %q", h)
	}
	r.ha.setJob(guestA, 0)
	r.at(2*time.Hour + 2*time.Minute)
	if h := r.svc.Health(context.Background()); h != "" {
		t.Fatalf("health after the job went: %q", h)
	}
	r.at(2*time.Hour + 30*time.Minute)
	r.at(5 * time.Hour)
	r.want("without a job", guestA, 1)
	if v, err := r.svc.View(ctxUser(), "container", guestA); err != nil || v.Job != nil || (v.Schedule != nil && v.Schedule.NextRunAt != nil) {
		t.Fatalf("view without a job: %+v %v", v, err)
	}
	// Another guest's owner changes before its first daily backup.
	r2 := newRig(t)
	r2.ha.mu.Lock()
	r2.ha.ans.Guests[0].Owner = nodeB
	r2.ha.ans.Index++
	r2.ha.mu.Unlock()
	r2.at(2 * time.Hour)
	r2.at(3 * time.Hour)
	r2.want("owned by another node", guestA, 0)
}

// Step 9a-4, D1: a daily backup refused before a task is in the view with
// when, its reason and its words; a daily backup finished after it, even a
// failed one, clears it; a wait does not set it; a code without a reason
// is kept as the reason; the words are cut at 300 characters; a new
// process (a restart of skep-api) does not know it.
func TestLastRefusalInTheView(t *testing.T) {
	r := newRig(t)
	r.at(time.Hour)
	if v, _ := r.svc.View(ctxUser(), "container", guestA); v.Schedule.LastRefusal != nil {
		t.Fatalf("before any refusal: %+v", v.Schedule.LastRefusal)
	}
	r.agent.refuse = models.BackupRefused(models.ReasonDirectoryUnsafe, "the backup directory is not safe", nil)
	r.at(2 * time.Hour)
	v, _ := r.svc.View(ctxUser(), "container", guestA)
	want := models.BackupRefusal{At: day0.Add(2 * time.Hour), Reason: models.ReasonDirectoryUnsafe, Message: "the backup directory is not safe"}
	if lr := v.Schedule.LastRefusal; lr == nil || *lr != want {
		t.Fatalf("after the refusal: %+v, want %+v", lr, want)
	}
	raw, _ := json.Marshal(v.Schedule)
	if !strings.Contains(string(raw), `"last_refusal":{"at":"2026-12-11T02:00:00Z","reason":"directory_unsafe","message":"the backup directory is not safe"}`) {
		t.Fatalf("document %s", raw)
	}

	// A restart: a new process has no memory of it.
	fresh := New(Options{Agent: r.agent, HA: r.ha, Quorum: func() bool { return true },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: r.clock})
	a, _ := r.ha.Read(context.Background(), 0, 0)
	fresh.Pass(context.Background(), a)
	if v, _ := fresh.View(ctxUser(), "container", guestA); v.Schedule.LastRefusal != nil {
		t.Fatalf("after a restart: %+v", v.Schedule.LastRefusal)
	}

	// The retry 10 min later starts a daily backup that fails: it
	// finished after the refusal, so the refusal is gone from the view.
	r.at(2*time.Hour + 10*time.Minute)
	r.want("at 10 min", guestA, 1)
	if v, _ := r.svc.View(ctxUser(), "container", guestA); v.Schedule.LastRefusal == nil {
		t.Fatal("cleared while the daily backup runs")
	}
	r.at(2*time.Hour + 11*time.Minute)
	r.agent.finish(guestA, models.TaskFailed, "zfs_failed")
	r.at(2*time.Hour + 12*time.Minute)
	if v, _ := r.svc.View(ctxUser(), "container", guestA); v.Schedule.LastRefusal != nil {
		t.Fatalf("after a daily backup finished after it: %+v", v.Schedule.LastRefusal)
	}
}

func TestLastRefusalWaitsAndCodes(t *testing.T) {
	r := newRig(t)
	r.at(time.Hour)
	r.agent.refuse = &models.Error{Code: models.CodeResourceBusy, Message: "the guest is busy with task t9", Details: map[string]any{"task_id": "t9"}}
	r.at(2 * time.Hour)
	if v, _ := r.svc.View(ctxUser(), "container", guestA); v.Schedule.Waiting != WaitBusy || v.Schedule.LastRefusal != nil {
		t.Fatalf("a wait: %+v", v.Schedule)
	}

	r = newRig(t)
	r.at(time.Hour)
	long := strings.Repeat("é", 400)
	r.agent.refuse = &models.Error{Code: "invalid_request", Message: long}
	r.at(2 * time.Hour)
	v, _ := r.svc.View(ctxUser(), "container", guestA)
	lr := v.Schedule.LastRefusal
	if lr == nil || lr.Reason != "invalid_request" || lr.Message != strings.Repeat("é", 300) {
		t.Fatalf("a code without a reason: %+v", lr)
	}
}
