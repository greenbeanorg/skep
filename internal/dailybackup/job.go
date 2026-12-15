package dailybackup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Outcomes of PUT …/backup-job.
const (
	OutcomeApplied   = "applied"
	OutcomeUnchanged = "unchanged"
)

// notCurrent is the answer while this node's copy of the cluster state is
// not current, as GET …/replication gives it.
func notCurrent() error {
	return auth.NoQuorum(auth.OutcomeNotWritten, "this node's copy of the cluster state is not current: the backup job cannot be read or written now")
}

// ownGuest reads ha-read and returns the guest this node owns.
func (s *Service) ownGuest(ctx context.Context, kind, guestID string) (haapi.Answer, haapi.Guest, error) {
	a, err := s.o.HA.Read(ctx, 0, 0)
	if err != nil {
		return a, haapi.Guest{}, auth.NoQuorum(auth.OutcomeNotWritten, "skep-cluster did not answer: the backup job cannot be read or written now")
	}
	if !a.Current {
		return a, haapi.Guest{}, notCurrent()
	}
	g, ok := a.Find(guestID)
	if !ok || g.Kind != kind {
		return a, g, fmt.Errorf("no %s %s in the cluster's guest inventory: %w", kind, guestID, models.ErrNotFound)
	}
	if g.Owner != a.NodeID {
		return a, g, models.BackupRefused(models.ReasonNotOwner, "this node does not own the guest in the cluster's guest inventory", nil)
	}
	return a, g, nil
}

// View is GET …/backup-job (D23): the job, the agent's daily hour, and the
// schedule as this skep-api holds it, with the last daily backup from a
// status read.
func (s *Service) View(ctx context.Context, kind, guestID string) (models.BackupJobView, error) {
	_, g, err := s.ownGuest(ctx, kind, guestID)
	if err != nil {
		return models.BackupJobView{}, err
	}
	return s.view(ctx, kind, guestID, g.BackupJob)
}

func (s *Service) view(ctx context.Context, kind, guestID string, job *clusterstate.BackupJob) (models.BackupJobView, error) {
	st, err := s.o.Agent.BackupStatus(ctx, models.BackupStatusRequest{Kind: kind, GuestID: guestID})
	if err != nil {
		return models.BackupJobView{}, err
	}
	v := models.BackupJobView{GuestID: guestID, DailyHour: st.DailyHour,
		Schedule: &models.BackupJobSchedule{LastDaily: st.LastDaily, FailuresInARow: st.DailyFailuresInARow}}
	if job == nil {
		return v, nil
	}
	v.Job = &models.BackupJobSetting{Keep: int(job.Keep)}
	now := s.o.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.plan[guestID]
	if p == nil {
		// Not yet followed by the loop: the schedule from this read alone.
		p = &planned{kind: kind}
	} else {
		p = clonePlan(p)
	}
	p.st, p.read = st, true
	if l := st.LastDaily; l != nil && p.task != "" && l.TaskID == p.task {
		// The agent says the daily backup this process started has
		// ended; the scheduler's next pass will see it too (F1).
		p.task = ""
	}
	v.Schedule.FailuresInARow = p.fails()
	v.Schedule.LastRefusal = p.lastRefusal()
	v.Schedule.Waiting, v.Schedule.WaitingMessage = p.waiting, p.waitMsg
	if p.waiting == "" {
		if d, ok := p.next(now); ok {
			d = maxTime(d, now.Truncate(time.Second))
			v.Schedule.NextRunAt = &d
		}
	}
	return v, nil
}

func clonePlan(p *planned) *planned { c := *p; return &c }

// Set is PUT …/backup-job (D24). Everything is checked before the one
// write; a write whose outcome is unknown is repeated with the same
// operation ID. Turning the job off removes no file.
func (s *Service) Set(ctx context.Context, kind, guestID string, req models.BackupJobSetRequest) (models.BackupJobView, error) {
	if req.Enabled == nil {
		return models.BackupJobView{}, models.Invalid("enabled is required")
	}
	var keep int64
	if *req.Enabled {
		if req.Keep == nil || *req.Keep < models.MinBackupKeep || *req.Keep > models.MaxBackupKeep {
			return models.BackupJobView{}, models.Invalid(fmt.Sprintf("keep is required with enabled true, from %d to %d", models.MinBackupKeep, models.MaxBackupKeep))
		}
		keep = int64(*req.Keep)
	} else if req.Keep != nil {
		return models.BackupJobView{}, models.Invalid("keep is not taken with enabled false")
	}
	a, g, err := s.ownGuest(ctx, kind, guestID)
	if err != nil {
		return models.BackupJobView{}, err
	}
	if a.FeatureLevel < 2 {
		return models.BackupJobView{}, models.BackupRefused(models.ReasonLevel, haapi.LevelText, nil)
	}
	if *req.Enabled {
		st, err := s.o.Agent.BackupStatus(ctx, models.BackupStatusRequest{Kind: kind, GuestID: guestID})
		if err != nil {
			return models.BackupJobView{}, err
		}
		switch {
		case !st.Configured:
			return models.BackupJobView{}, models.BackupRefused(models.ReasonNotConfigured,
				"this node has no backup directory: set backup.directory in agent.json and restart skep_agent", nil)
		case !st.CanBackUp:
			return models.BackupJobView{}, models.BackupRefused(st.Reason, st.Message, nil)
		}
	}
	var want *clusterstate.BackupJob
	if *req.Enabled {
		want = &clusterstate.BackupJob{Keep: keep}
	}
	outcome := OutcomeUnchanged
	if !equalJob(g.BackupJob, want) {
		res, err := s.write(ctx, haapi.BackupJobData{GuestID: guestID, Enabled: *req.Enabled, Keep: keep})
		if err != nil {
			return models.BackupJobView{}, err
		}
		outcome = res.Outcome
		if outcome == "" {
			outcome = OutcomeApplied
		}
	}
	v, err := s.view(ctx, kind, guestID, want)
	if err != nil {
		// The job is written: the answer says so without the schedule.
		v = models.BackupJobView{GuestID: guestID}
		if want != nil {
			v.Job = &models.BackupJobSetting{Keep: int(want.Keep)}
		}
	}
	v.Outcome = outcome
	return v, nil
}

func equalJob(a, b *clusterstate.BackupJob) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Keep == b.Keep
}

func newOpID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "bjob-" + hex.EncodeToString(b)
}

// write writes guest.backup_job through ha-write with the requesting
// user's name, repeating it with the same operation ID while its outcome
// is unknown (D24).
func (s *Service) write(ctx context.Context, d haapi.BackupJobData) (haapi.WriteResult, error) {
	c, _ := agentproto.CallerFrom(ctx)
	data, err := json.Marshal(d)
	if err != nil {
		return haapi.WriteResult{}, err
	}
	rid := httpkit.RequestID(ctx)
	if rid == "" {
		rid = c.RequestID
	}
	req := haapi.WriteRequest{Type: clusterstate.TypeGuestBackupJob, OpID: newOpID(), Actor: "user:" + c.ActorName,
		RequestID: rid, Data: data}
	deadline := time.Now().Add(RepeatFor)
	for {
		res, err := s.o.HA.Write(ctx, req)
		var e *haapi.Error
		unknown := errors.Is(err, haapi.ErrNoAnswer) || (errors.As(err, &e) && e.Code == "outcome_unknown")
		switch {
		case err == nil:
			return res, nil
		case errors.As(err, &e) && e.Code == haapi.CodeLevel:
			return res, models.BackupRefused(models.ReasonLevel, haapi.LevelText, nil)
		case unknown && time.Now().Add(repeatPause).Before(deadline) && ctx.Err() == nil:
			select {
			case <-ctx.Done():
			case <-time.After(repeatPause):
			}
			continue
		case unknown:
			return res, auth.NoQuorum(auth.OutcomeUnknown, "skep-cluster did not say whether the backup job was written")
		case errors.As(err, &e) && e.HTTPStatus < 500:
			return res, models.BackupRefused(e.Code, e.Message, nil)
		case errors.As(err, &e):
			return res, auth.NoQuorum(auth.OutcomeNotWritten, "the backup job was not written: "+e.Message)
		}
		return res, err
	}
}

// KeepFor is keep N for a backup by hand (D21): from a fresh ha-read, N
// when the answer is current, this node owns the guest and it has a job;
// otherwise 0 and why keep N is not applied, in words.
func (s *Service) KeepFor(ctx context.Context, guestID string) (int, string) {
	a, err := s.o.HA.Read(ctx, 0, 0)
	switch {
	case err != nil:
		return 0, "keep N is not applied: skep-cluster did not answer, so the guest's backup job is not known"
	case !a.Current:
		return 0, "keep N is not applied: this node's copy of the cluster state is not current"
	case !s.quorum():
		return 0, "keep N is not applied: this node has no quorum"
	}
	g, ok := a.Find(guestID)
	switch {
	case !ok || g.Owner != a.NodeID:
		return 0, "keep N is not applied: this node does not own the guest in the cluster's guest inventory"
	case g.BackupJob == nil:
		return 0, "keep N is not applied: the guest has no backup job"
	}
	return int(g.BackupJob.Keep), ""
}
