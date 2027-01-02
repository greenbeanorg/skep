package guestmove

import (
	"context"
	"encoding/json"

	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The gate (D10): while a guest has a move row, every task on that guest's
// resources is refused resource_busy with reason moving, except:
//   - this step's own tasks with the row's move_id;
//   - a stop or a force-stop while the row is leaving;
//   - guest.replicate whose request carries the row's move_id while the
//     row is leaving.

// Gate classes of task types: every task type the agent registers is in
// exactly one (V4's test fails for a type in none).
const (
	// classMove: the move's own tasks.
	classMove = "move"
	// classStop: a stop of the guest.
	classStop = "stop"
	// classReplicate: a copy of the guest.
	classReplicate = "replicate"
	// classGuest: any other task on the guest's resources: refused.
	classGuest = "guest"
	// classOther: a task on no guest's resource.
	classOther = "other"
)

// GateClasses names the gate's class of each task type the agent
// registers. Keep it complete: a new task type must be placed here.
var GateClasses = map[string]string{
	models.TaskGuestLeave:       classMove,
	models.TaskGuestLeaveCancel: classMove,
	models.TaskGuestActivate:    classMove,
	models.TaskGuestToReplica:   classMove,

	models.TaskVMStop:        classStop,
	models.TaskVMForceStop:   classStop,
	models.TaskContainerStop: classStop,

	models.TaskGuestReplicate: classReplicate,

	models.TaskVMCreate: classGuest, models.TaskVMUpdate: classGuest, models.TaskVMDelete: classGuest,
	models.TaskVMStart: classGuest, models.TaskVMRestart: classGuest, models.TaskVMSnapshotCreate: classGuest,
	models.TaskVMSnapshotRollback: classGuest, models.TaskVMSnapshotDelete: classGuest, models.TaskVMClone: classGuest,
	models.TaskContainerCreate: classGuest, models.TaskContainerUpdate: classGuest, models.TaskContainerDelete: classGuest,
	models.TaskContainerStart: classGuest, models.TaskContainerRestart: classGuest,
	models.TaskContainerSnapshotCreate: classGuest, models.TaskContainerSnapshotRollback: classGuest,
	models.TaskContainerSnapshotDelete: classGuest, models.TaskContainerClone: classGuest,
	models.TaskGuestBackup: classGuest, models.TaskGuestRestore: classGuest, models.TaskSetAsideDiscard: classGuest,
	models.TaskGuestReplicaDiscard: classGuest, models.TaskGuestReplicationClear: classGuest,
	models.TaskGuestHASet: classGuest, models.TaskGuestHAClear: classGuest,

	models.TaskTemplateCreate: classOther, models.TaskTemplateDelete: classOther, models.TaskNodeStateBackup: classOther,
	"discovery.refresh": classOther, "maintenance.retention": classOther,
}

// guestResources are the resource types whose ID is a guest's.
var guestResources = map[string]bool{
	models.VMResource: true, models.ContainerResource: true,
	"backup": true, "replication": true, "replication.clear": true, "replica": true,
}

// Gate is the engine's gate for a move (called beside the set-aside's).
func (s *Service) Gate(ctx context.Context, req tasks.Request) error {
	if !guestResources[req.ResourceType] {
		return nil
	}
	row, ok, err := s.o.Store.Get(ctx, req.ResourceID)
	if err != nil || !ok {
		return err
	}
	var p struct {
		MoveID string `json:"move_id"`
	}
	_ = json.Unmarshal(req.Payload, &p)
	switch GateClasses[req.Type] {
	case classMove:
		if p.MoveID == row.MoveID {
			return nil
		}
	case classStop:
		if row.State == models.MoveLeaving {
			return nil
		}
	case classReplicate:
		if row.State == models.MoveLeaving && p.MoveID == row.MoveID {
			return nil
		}
	}
	return models.MoveBusy(row.Kind, row.GuestID, row.State, row.MoveID)
}
