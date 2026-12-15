package dailybackup

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

func ptr[T any](v T) *T { return &v }

func wantErr(t *testing.T, err error, code, reason string) {
	t.Helper()
	var me *models.Error
	if !errors.As(err, &me) || me.Code != code || (reason != "" && me.Details["reason"] != reason) {
		t.Fatalf("got %v, want %s %s", err, code, reason)
	}
}

// V8 (D24): the body's rules, each refusal before anything is written,
// one write with the user's name, unchanged without a write, off without
// keep.
func TestSetJob(t *testing.T) {
	r := newRig(t)
	ctx := ctxUser()
	for _, req := range []models.BackupJobSetRequest{{}, {Enabled: ptr(true)}, {Enabled: ptr(true), Keep: ptr(0)},
		{Enabled: ptr(true), Keep: ptr(366)}, {Enabled: ptr(false), Keep: ptr(2)}} {
		_, err := r.svc.Set(ctx, "vm", guestB, req)
		wantErr(t, err, models.CodeInvalidRequest, "")
	}
	if _, err := r.svc.Set(ctx, "vm", guestC, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(3)}); err == nil {
		t.Fatal("another node's guest was set")
	}
	if _, err := r.svc.Set(ctx, "container", guestB, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(3)}); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("wrong kind: %v", err)
	}
	r.ha.ans.FeatureLevel = 1
	_, err := r.svc.Set(ctx, "vm", guestB, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(3)})
	wantErr(t, err, models.CodeBackupRefused, models.ReasonLevel)
	r.ha.ans.FeatureLevel = 2
	r.ha.ans.Current = false
	_, err = r.svc.Set(ctx, "vm", guestB, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(3)})
	wantErr(t, err, auth.CodeNoQuorum, "")
	r.ha.ans.Current = true
	if len(r.ha.writes) != 0 {
		t.Fatalf("%d writes after refusals", len(r.ha.writes))
	}
	v, err := r.svc.Set(ctx, "vm", guestB, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(3)})
	if err != nil || v.Outcome != OutcomeApplied || v.Job == nil || v.Job.Keep != 3 || v.DailyHour != 2 || v.Schedule == nil {
		t.Fatalf("%+v %v", v, err)
	}
	w := r.ha.writes[0]
	var d haapi.BackupJobData
	json.Unmarshal(w.Data, &d)
	if w.Type != clusterstate.TypeGuestBackupJob || w.Actor != "user:admin" || d != (haapi.BackupJobData{GuestID: guestB, Enabled: true, Keep: 3}) || w.RequestID == "" {
		t.Fatalf("write %+v %+v", w, d)
	}
	if v, err := r.svc.Set(ctx, "vm", guestB, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(3)}); err != nil || v.Outcome != OutcomeUnchanged || len(r.ha.writes) != 1 {
		t.Fatalf("unchanged: %+v %v", v, err)
	}
	v, err = r.svc.Set(ctx, "vm", guestB, models.BackupJobSetRequest{Enabled: ptr(false)})
	if err != nil || v.Outcome != OutcomeApplied || v.Job != nil || len(r.ha.writes) != 2 {
		t.Fatalf("off: %+v %v", v, err)
	}
	json.Unmarshal(r.ha.writes[1].Data, &d)
	if d != (haapi.BackupJobData{GuestID: guestB}) {
		t.Fatalf("off data %+v", d)
	}
}

// V8 (D24): with enabled true, a node without a directory, or a guest the
// agent's checks refuse, is refused before the write; a directory whose
// last check failed is not.
func TestSetJobAgentRefusals(t *testing.T) {
	r := newRig(t)
	ctx := ctxUser()
	for _, c := range []struct {
		set    func(*models.BackupStatus)
		reason string
	}{
		{func(s *models.BackupStatus) { s.Configured, s.CanBackUp = false, false }, models.ReasonNotConfigured},
		{func(s *models.BackupStatus) {
			s.CanBackUp, s.Reason, s.Message = false, "encrypted", "the guest's datasets are encrypted"
		}, "encrypted"},
	} {
		st := r.agent.status(guestB)
		c.set(&st)
		svc := New(Options{Agent: statusAgent{r.agent, st}, HA: r.ha, Now: r.clock})
		_, err := svc.Set(ctx, "vm", guestB, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(3)})
		wantErr(t, err, models.CodeBackupRefused, c.reason)
	}
	st := r.agent.status(guestB)
	st.Directory = &models.DirectoryCheck{Directory: "/var/skep-backup", OK: false, Problem: "mode 0770"}
	svc := New(Options{Agent: statusAgent{r.agent, st}, HA: r.ha, Now: r.clock})
	if _, err := svc.Set(ctx, "vm", guestB, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(3)}); err != nil {
		t.Fatalf("a failed directory check refused the job: %v", err)
	}
	if len(r.ha.writes) != 1 {
		t.Fatalf("%d writes", len(r.ha.writes))
	}
}

type statusAgent struct {
	*fakeAgent
	st models.BackupStatus
}

func (a statusAgent) BackupStatus(context.Context, models.BackupStatusRequest) (models.BackupStatus, error) {
	return a.st, nil
}

// V8 (D24): a write whose outcome is unknown is repeated with the same
// operation ID; one that stays unknown is outcome_unknown.
func TestSetJobRepeatsUnknown(t *testing.T) {
	r := newRig(t)
	unknown := &haapi.Error{HTTPStatus: 503, Code: "outcome_unknown", Message: "no leader"}
	r.ha.writeErrs = []error{unknown, haapi.ErrNoAnswer, nil}
	v, err := r.svc.Set(ctxUser(), "vm", guestB, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(4)})
	if err != nil || v.Outcome != OutcomeApplied || len(r.ha.writes) != 3 {
		t.Fatalf("%+v %v %d", v, err, len(r.ha.writes))
	}
	if r.ha.writes[0].OpID != r.ha.writes[2].OpID || r.ha.writes[0].OpID == "" {
		t.Fatalf("operation IDs %q %q", r.ha.writes[0].OpID, r.ha.writes[2].OpID)
	}
	r.ha.writeErrs = make([]error, 100)
	for i := range r.ha.writeErrs {
		r.ha.writeErrs[i] = unknown
	}
	_, err = r.svc.Set(ctxUser(), "vm", guestB, models.BackupJobSetRequest{Enabled: ptr(true), Keep: ptr(5)})
	var me *models.Error
	if !errors.As(err, &me) || me.Code != auth.CodeNoQuorum || me.Details["outcome"] != auth.OutcomeUnknown {
		t.Fatalf("stays unknown: %v %+v", err, me)
	}
}

// V10 (D21): keep N for a backup by hand: N with a current answer, quorum,
// ownership and a job; otherwise none and why.
func TestKeepFor(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if n, why := r.svc.KeepFor(ctx, guestA); n != 2 || why != "" {
		t.Fatalf("%d %q", n, why)
	}
	for _, c := range []struct {
		guest, want string
		set         func()
	}{
		{guestB, "the guest has no backup job", func() {}},
		{guestC, "does not own the guest", func() {}},
		{guestA, "has no quorum", func() { r.quorum = false }},
		{guestA, "not current", func() { r.ha.ans.Current = false }},
		{guestA, "did not answer", func() { r.ha.down = true }},
	} {
		c.set()
		if n, why := r.svc.KeepFor(ctx, c.guest); n != 0 || !strings.HasPrefix(why, "keep N is not applied: ") || !strings.Contains(why, c.want) {
			t.Errorf("%s: %d %q", c.want, n, why)
		}
	}
}

// F1 (amendment 7, section 7): the view does not call a daily backup
// running once the agent's status read names it as the last daily backup,
// though the scheduler has not yet seen it end. Finished and succeeded:
// the next run is tomorrow at the hour; finished and failed: the retry 10
// min after its end; still running, or cancelled (never named the last
// daily backup): no next run until the scheduler's pass.
func TestViewRightAfterTheDailyEnds(t *testing.T) {
	for _, c := range []struct {
		name   string
		status models.TaskStatus
		next   *time.Duration
	}{
		{"succeeded", models.TaskSucceeded, ptr(26 * time.Hour)},
		{"failed", models.TaskFailed, ptr(2*time.Hour + 5*time.Minute + 10*time.Minute)},
		{"running", "", nil},
		{"cancelled", models.TaskCancelled, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.at(2 * time.Hour)
			r.want("at the hour", guestA, 1)
			id := r.agent.dailies(guestA)[0].id
			r.mu.Lock()
			r.now = day0.Add(2*time.Hour + 5*time.Minute)
			r.mu.Unlock()
			if c.status != "" {
				r.agent.finish(guestA, c.status, "")
			}
			r.mu.Lock()
			r.now = r.now.Add(2 * time.Second) // read before the scheduler's next pass
			r.mu.Unlock()
			v, err := r.svc.View(ctxUser(), "container", guestA)
			if err != nil {
				t.Fatal(err)
			}
			sc := v.Schedule
			if c.next == nil {
				if sc.NextRunAt != nil || sc.LastDaily != nil {
					t.Fatalf("not named: next %v, last daily %+v", sc.NextRunAt, sc.LastDaily)
				}
				return
			}
			if sc.LastDaily == nil || sc.LastDaily.TaskID != id {
				t.Fatalf("last daily %+v, want task %s", sc.LastDaily, id)
			}
			if sc.NextRunAt == nil || !sc.NextRunAt.Equal(day0.Add(*c.next)) {
				t.Fatalf("next run %v, want %v", sc.NextRunAt, day0.Add(*c.next))
			}
		})
	}
}
