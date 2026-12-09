package replication

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// History reads a resource's tasks (database.TaskStore), for the status
// read (step 9a-2c, D1).
type History interface {
	// ResourceTasks returns up to limit tasks of type typ on a resource,
	// newest first.
	ResourceTasks(ctx context.Context, resourceType, resourceID, typ string, limit int) ([]tasks.Task, error)
	// LastSucceeded returns the newest succeeded task of type typ on a
	// resource, if any.
	LastSucceeded(ctx context.Context, resourceType, resourceID, typ string) (tasks.Task, bool, error)
}

// historyWindow is how many of a guest's newest guest.replicate tasks the
// status read looks at before it asks for the newest succeeded one.
const historyWindow = 32

// Status is the status read of a guest this agent holds (step 9a-2c, D1).
// It changes nothing: it lists the guest's replication snapshots, says
// which mode guest.replicate would use with req.Base (plan, the task's
// own code; no base is a full copy) and reads the guest's guest.replicate
// tasks. A guest the agent does not hold is models.ErrNotFound.
func (s *Service) Status(ctx context.Context, req models.ReplicateRequest) (models.ReplicationStatus, error) {
	if err := checkRequest(req); err != nil {
		return models.ReplicationStatus{}, models.Invalid(err.Error())
	}
	out := models.ReplicationStatus{GuestID: req.GuestID, Snapshots: []string{}, NextMode: ModeFull}
	g, err := s.loadGuest(ctx, req.Kind, req.GuestID)
	var me *models.Error
	switch {
	case errors.Is(err, models.ErrNotFound):
		return out, fmt.Errorf("this node holds no %s %s: %w", req.Kind, req.GuestID, models.ErrNotFound)
	case errors.As(err, &me) && me.Code == models.CodeReplicationRefused:
		// It cannot be replicated: it has no replication snapshot.
	case err != nil:
		return out, err
	case s.opts.Ops.Repl != nil:
		tree, err := s.opts.Ops.Repl.ReplicationTree(ctx, g.pool, g.owner)
		if err != nil {
			return out, err
		}
		out.Snapshots = append(out.Snapshots, hostops.ReplicationNames(tree.Snapshots, req.GuestID)...)
		_, _, out.NextMode = plan(tree, req.GuestID, req.Base)
	}
	if s.opts.History == nil {
		return out, nil
	}
	return out, s.history(ctx, &out)
}

// history fills the runs: the unfinished one, the newest finished, the
// newest succeeded and the failed ones since (a cancelled or interrupted
// task is not a failure).
func (s *Service) history(ctx context.Context, out *models.ReplicationStatus) error {
	list, err := s.opts.History.ResourceTasks(ctx, ResourceReplication, out.GuestID, models.TaskGuestReplicate, historyWindow)
	if err != nil {
		return err
	}
	for _, t := range list {
		switch {
		case !t.Status.Terminal():
			if out.RunningTaskID == "" {
				out.RunningTaskID = t.ID
			}
			continue
		case out.Last == nil:
			out.Last = runOf(t)
		}
		if t.Status == models.TaskSucceeded {
			out.LastAccepted = acceptedOf(t)
			return nil
		}
		if t.Status == models.TaskFailed && out.FailuresInARow < models.MaxFailuresCounted {
			out.FailuresInARow++
		}
	}
	if len(list) < historyWindow {
		return nil
	}
	t, ok, err := s.opts.History.LastSucceeded(ctx, ResourceReplication, out.GuestID, models.TaskGuestReplicate)
	if err != nil || !ok {
		return err
	}
	out.LastAccepted = acceptedOf(t)
	return nil
}

func runOf(t tasks.Task) *models.ReplicationRun {
	r := &models.ReplicationRun{TaskID: t.ID, Status: t.Status, StartedAt: t.StartedAt, FinishedAt: t.FinishedAt}
	if t.Status == models.TaskSucceeded {
		var res models.ReplicateResult
		if json.Unmarshal(t.Result, &res) == nil {
			r.Mode = res.Mode
		}
	}
	if t.Status == models.TaskFailed {
		r.ErrorCode = t.ErrorCode
		r.Reason, _ = t.ErrorDetails["reason"].(string)
	}
	return r
}

func acceptedOf(t tasks.Task) *models.ReplicationAccepted {
	a := &models.ReplicationAccepted{TaskID: t.ID, StartedAt: t.StartedAt, FinishedAt: t.FinishedAt}
	var res models.ReplicateResult
	if json.Unmarshal(t.Result, &res) == nil {
		a.Mode, a.Bytes, a.Base = res.Mode, res.Bytes, res.Base.Snapshot
	}
	return a
}
