package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Maintenance mode (ADR 0013 amendment 12, step 8f-2): an administrator
// sets and clears it in the cluster, skep-api applies it to its own agent,
// and the engine refuses every new task but the allowed ones. Unlike a
// drain it is kept in agent.db and does not expire.

// ReasonMaintenance is the reason of a maintenance refusal's details. It is
// not a drain reason.
const ReasonMaintenance = "maintenance"

// The maintenance mode's audit actions.
const (
	ActionMaintenanceSet     = "node.maintenance.set"
	ActionMaintenanceCleared = "node.maintenance.cleared"
)

// Maintenance is the node's maintenance mode; Since and ChangedBy are set
// only while it is enabled.
type Maintenance struct {
	Enabled   bool
	Since     time.Time
	ChangedBy string
}

// MaintenanceStore keeps the maintenance mode (agent.db). The saved value
// is read before New and passed in Options.
type MaintenanceStore interface {
	SetMaintenance(ctx context.Context, enabled bool, at time.Time, by string) error
}

// maintenanceAllowed is every task type accepted in maintenance: the
// guest stops from any actor (systemOnly false), and the agent's own
// housekeeping only from the actor "system". The names of the housekeeping
// types are those of agent.TaskDiscoveryRefresh and retention.TaskType,
// whose packages import this one; a test keeps them equal.
var maintenanceAllowed = []struct {
	typ        string
	systemOnly bool
}{
	{models.TaskVMStop, false},
	{models.TaskVMForceStop, false},
	{models.TaskContainerStop, false},
	// A move's cancel, activation and conversion finish what a move
	// started (ADR 0014 amendment 9, D11); a drain still refuses them.
	{models.TaskGuestLeaveCancel, false},
	{models.TaskGuestActivate, false},
	{models.TaskGuestToReplica, false},
	// HA off removes the guest's mark, and root's clear does the same; HA
	// on is not begun in maintenance (allowedInMaintenance).
	{models.TaskGuestHASet, false},
	{models.TaskGuestHAClear, false},
	{"discovery.refresh", true},
	{"maintenance.retention", true},
}

// allowedInMaintenance reports whether a request is accepted in
// maintenance.
func allowedInMaintenance(req Request) bool {
	if req.Type == models.TaskGuestHASet {
		var p models.HATask
		if json.Unmarshal(req.Payload, &p) != nil || p.Form != models.HAFormOff {
			return false
		}
	}
	for _, a := range maintenanceAllowed {
		if a.typ == req.Type {
			return !a.systemOnly || req.Actor.ID == audit.System
		}
	}
	return false
}

// SetMaintenance sets or clears the maintenance mode. The store is written
// first: a failed write changes nothing and is the error. The value it
// already has changes nothing and is not audited. Running tasks are not
// touched.
//
// Calls are serialised by setMaintenanceMu; the engine's mu is not held
// during the store's write or the audit entry, so a slow agent.db write
// does not hold up Submit (F2 of the 8f-2 fix round). Until the write has
// succeeded, Submit sees the previous value.
func (e *Engine) SetMaintenance(ctx context.Context, on bool, by DrainActor) (Maintenance, error) {
	if by.Actor.ID == "" || by.Actor.Name == "" {
		return Maintenance{}, audit.ErrActorRequired
	}
	e.setMaintenanceMu.Lock()
	defer e.setMaintenanceMu.Unlock()
	// Only SetMaintenance changes e.maintenance, and it holds
	// setMaintenanceMu: what is read here stays current until the end.
	e.mu.Lock()
	cur := e.maintenance
	e.mu.Unlock()
	if cur.Enabled == on {
		return cur, nil
	}
	if e.maintenanceStore == nil {
		return Maintenance{}, errors.New("tasks: no maintenance store")
	}
	now := e.now().UTC().Truncate(time.Millisecond)
	if err := e.maintenanceStore.SetMaintenance(ctx, on, now, by.Actor.Name); err != nil {
		return Maintenance{}, fmt.Errorf("tasks: save the maintenance mode: %w", err)
	}
	since, action, next := cur.Since, ActionMaintenanceCleared, Maintenance{}
	if on {
		since, action = now, ActionMaintenanceSet
		next = Maintenance{Enabled: true, Since: now, ChangedBy: by.Actor.Name}
	}
	e.mu.Lock()
	e.maintenance = next
	e.mu.Unlock()
	entry := audit.Entry{ActorID: by.Actor.ID, ActorName: by.Actor.Name, PeerUID: by.PeerUID, Action: action,
		ResourceType: "node", ResourceID: e.nodeID, Phase: audit.Finished, Outcome: audit.Success, RequestID: by.RequestID,
		Details: map[string]any{"since": since}}
	if err := e.audit.Write(context.WithoutCancel(ctx), entry); err != nil {
		e.log.Error("tasks: write the maintenance mode's audit entry", "action", action, "error", err)
	}
	e.log.Info("maintenance mode changed", "enabled", on, "since", since, "actor_id", by.Actor.ID, "peer_uid", by.PeerUID)
	return next, nil
}

// CurrentMaintenance returns the maintenance mode.
func (e *Engine) CurrentMaintenance(context.Context) Maintenance {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.maintenance
}

// maintenanceRefusal is Submit's answer in maintenance.
func maintenanceRefusal(m Maintenance) *models.Error {
	return &models.Error{Code: models.CodeNodeDraining,
		Message: "this node is in maintenance mode: only stops, cancellation and reads are served",
		Details: map[string]any{"reason": ReasonMaintenance, "since": m.Since}}
}
