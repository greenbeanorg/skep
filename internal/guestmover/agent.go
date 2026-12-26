package guestmover

import (
	"context"
	"errors"

	"github.com/greenbeanorg/skep/internal/agentclient"
	"github.com/greenbeanorg/skep/pkg/models"
)

// ClientAgent is Agent over this node's agent client.
type ClientAgent struct{ *agentclient.Client }

// Guest implements Agent. A VM's state is the one the agent last observed
// (every few seconds), a jail's is looked up as it answers.
func (c ClientAgent) Guest(ctx context.Context, kind, id string) (bool, string, error) {
	if kind == "vm" {
		v, err := c.VM(ctx, id)
		if errors.Is(err, models.ErrNotFound) {
			return false, "", nil
		}
		return err == nil, v.Observed.State, err
	}
	ct, err := c.Container(ctx, id)
	if errors.Is(err, models.ErrNotFound) {
		return false, "", nil
	}
	return err == nil, ct.State, err
}

// Start implements Agent.
func (c ClientAgent) Start(ctx context.Context, kind, id string) (models.Task, error) {
	if kind == "vm" {
		return c.VMAction(ctx, id, models.VMAction{Action: models.VMActionStart})
	}
	return c.ContainerAction(ctx, id, models.ContainerAction{Action: models.ContainerActionStart})
}

// Stop implements Agent: a VM's stop takes its default timeout; force is
// a VM's force-stop (a jail's stop ends in SIGKILL by itself).
func (c ClientAgent) Stop(ctx context.Context, kind, id string, force bool) (models.Task, error) {
	if kind == "vm" {
		act := models.VMActionStop
		if force {
			act = models.VMActionForceStop
		}
		return c.VMAction(ctx, id, models.VMAction{Action: act})
	}
	return c.ContainerAction(ctx, id, models.ContainerAction{Action: models.ContainerActionStop})
}

// NextMode implements Agent.
func (c ClientAgent) NextMode(ctx context.Context, kind, id string, base *models.ReplicaBase) (string, error) {
	st, err := c.ReplicationStatus(ctx, models.ReplicateRequest{Kind: kind, GuestID: id, Base: base})
	return st.NextMode, err
}
