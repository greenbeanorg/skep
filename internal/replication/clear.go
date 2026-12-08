package replication

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

func checkGuest(p models.ReplicationGuest) error {
	if p.Kind != hostops.OwnerVM && p.Kind != hostops.OwnerContainer {
		return errors.New("kind must be vm or container")
	}
	if !hostops.ValidID(p.GuestID) {
		return errors.New("invalid guest ID")
	}
	return nil
}

// Check answers whether guest.replicate would accept a guest (step 9a-2b,
// D16), from the same code, changing nothing: replicable, or the refusal's
// reason (directory_pool, encrypted, several_pools, no_zfs_disk,
// not_found) and text.
func (s *Service) Check(ctx context.Context, req models.ReplicationGuest) (models.ReplicationCheck, error) {
	if err := checkGuest(req); err != nil {
		return models.ReplicationCheck{}, models.Invalid(err.Error())
	}
	if s.opts.Ops.Repl == nil {
		return models.ReplicationCheck{Reason: models.ReasonInvalid, Message: "replication is not available on this host"}, nil
	}
	_, _, err := s.replicable(ctx, req.Kind, req.GuestID)
	var me *models.Error
	switch {
	case err == nil:
		return models.ReplicationCheck{Replicable: true}, nil
	case errors.Is(err, models.ErrNotFound):
		return models.ReplicationCheck{Reason: models.ReasonNotFound, Message: "this node holds no " + req.Kind + " " + req.GuestID}, nil
	case errors.As(err, &me) && me.Code == models.CodeReplicationRefused:
		reason, _ := me.Details["reason"].(string)
		return models.ReplicationCheck{Reason: reason, Message: me.Message}, nil
	}
	return models.ReplicationCheck{}, err
}

// Clear submits guest.replication.clear for a guest the agent holds (step
// 9a-2b, D15).
func (s *Service) Clear(ctx context.Context, who Caller, req models.ReplicationGuest) (tasks.Task, error) {
	if err := checkGuest(req); err != nil {
		return tasks.Task{}, models.Invalid(err.Error())
	}
	if _, err := s.loadGuest(ctx, req.Kind, req.GuestID); errors.Is(err, models.ErrNotFound) {
		return tasks.Task{}, err
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return tasks.Task{}, err
	}
	t, _, err := s.opts.Engine.Submit(ctx, tasks.Request{Type: models.TaskGuestReplicationClear,
		ResourceType: ResourceReplicationClear, ResourceID: req.GuestID, Payload: payload,
		Actor: who.Actor, PeerUID: who.PeerUID, RequestID: who.RequestID})
	return t, err
}

func validateClear(raw json.RawMessage) error {
	var p models.ReplicationGuest
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	return checkGuest(p)
}

// runClear is guest.replication.clear: it ends a running replication of the
// guest, then releases and destroys every replication snapshot of it, and
// names them. A guest that cannot be replicated (a directory pool, no ZFS
// disk, several pools) has none, and the result names none.
func (s *Service) runClear(ctx context.Context, task tasks.Task, _ tasks.Reporter) (any, error) {
	var p models.ReplicationGuest
	if err := json.Unmarshal(task.Payload, &p); err != nil {
		return nil, err
	}
	release, err := s.EndReplication(ctx, p.GuestID, task.Actor)
	if err != nil {
		return nil, failure(err)
	}
	defer release()
	res := models.ReplicationClearResult{GuestID: p.GuestID, Destroyed: []string{}}
	if s.opts.Ops.Repl == nil {
		return res, nil
	}
	g, err := s.loadGuest(ctx, p.Kind, p.GuestID)
	var me *models.Error
	if errors.As(err, &me) && me.Code == models.CodeReplicationRefused {
		return res, nil
	}
	if err != nil {
		return nil, failure(err)
	}
	repl := s.opts.Ops.Repl
	tree, err := repl.ReplicationTree(ctx, g.pool, g.owner)
	if err != nil {
		return nil, failure(err)
	}
	for _, n := range numbers(tree, p.GuestID) {
		if err := repl.DropReplication(ctx, g.pool, g.owner, n); err != nil {
			return nil, failure(err)
		}
		res.Destroyed = append(res.Destroyed, hostops.ReplicationPrefix+strconv.FormatInt(n, 10))
	}
	return res, nil
}
