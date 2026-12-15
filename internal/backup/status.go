package backup

import (
	"context"
	"errors"
	"fmt"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// statusWindow is how many of a guest's newest guest.backup tasks the
// status read looks at (D9): backups by hand and daily ones together.
const statusWindow = 128

// Status is the status read of a guest this agent holds (step 9a-3c, D9).
// It changes nothing and makes no file-system read: the directory's state
// is its last check; can_back_up runs the checks a backup makes before its
// snapshot (the guest's rows and ZFS, A5), not the directory check. A
// guest the agent does not hold is models.ErrNotFound.
func (s *Service) Status(ctx context.Context, req models.BackupStatusRequest) (models.BackupStatus, error) {
	breq := models.BackupRequest{Kind: req.Kind, GuestID: req.GuestID}
	if err := checkBackup(breq); err != nil {
		return models.BackupStatus{}, models.Invalid(err.Error())
	}
	out := models.BackupStatus{GuestID: req.GuestID, DailyHour: s.o.DailyHour, Configured: s.o.Directory != ""}
	if s.o.Ops.Backup == nil {
		return out, models.BackupRefused(models.ReasonInvalid, "backups are not available on this host", nil)
	}
	switch _, _, err := s.backupable(ctx, breq, refuseBackup); {
	case errors.Is(err, models.ErrNotFound):
		return models.BackupStatus{}, fmt.Errorf("this node holds no %s %s: %w", req.Kind, req.GuestID, models.ErrNotFound)
	case err != nil:
		var me *models.Error
		if !errors.As(err, &me) || me.Code != models.CodeBackupRefused {
			return models.BackupStatus{}, err
		}
		out.Reason, _ = me.Details["reason"].(string)
		out.Message = me.Message
	case !out.Configured:
		out.Reason, out.Message = models.ReasonNotConfigured, errNotConfigured.Error()
	default:
		out.CanBackUp = true
	}
	if out.Configured {
		c := s.LastCheck()
		out.Directory = &c
	}
	if s.o.History == nil {
		return out, nil
	}
	list, err := s.o.History.ResourceTasks(ctx, ResourceBackup, req.GuestID, models.TaskGuestBackup, statusWindow)
	if err != nil {
		return models.BackupStatus{}, err
	}
	Daily(&out, list)
	return out, nil
}

// Daily fills a status read's daily fields from a guest's guest.backup
// tasks, newest first (D9): the running task, the last daily backup and the
// daily failures in a row. The scheduler's tests use it as the agent does.
func Daily(out *models.BackupStatus, list []tasks.Task) {
	succeeded := false
	for _, t := range list {
		switch {
		case !t.Status.Terminal():
			if out.RunningTaskID == "" {
				out.RunningTaskID = t.ID
			}
			continue
		case t.Actor.ID != audit.ActorBackup, t.Status == models.TaskCancelled, t.Status == models.TaskInterrupted:
			// A backup by hand is not a daily one, and a cancelled or
			// interrupted daily backup is not counted (V4, the review's
			// F6): the next pass may start another.
			continue
		case out.LastDaily == nil:
			out.LastDaily = runOf(t)
		}
		switch {
		case succeeded:
		case t.Status == models.TaskSucceeded:
			succeeded = true
		case t.Status == models.TaskFailed && out.DailyFailuresInARow < models.MaxFailuresCounted:
			out.DailyFailuresInARow++
		}
	}
}

// runOf is a finished guest.backup as the status read gives it.
func runOf(t tasks.Task) *models.BackupRun {
	r := &models.BackupRun{TaskID: t.ID, Status: t.Status, StartedAt: t.StartedAt, FinishedAt: t.FinishedAt}
	if t.Status != models.TaskSucceeded {
		r.ErrorCode = t.ErrorCode
		r.Reason, _ = t.ErrorDetails["reason"].(string)
	}
	return r
}
