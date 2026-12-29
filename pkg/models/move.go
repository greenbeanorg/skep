package models

import "time"

// A planned move of a guest to its replication target (ADR 0014 B11,
// amendment 9).

// States of an agent's move row (D9).
const (
	// MoveLeaving: the guest is still this node's and may run; it cannot
	// be started, changed, backed up, snapshotted or deleted.
	MoveLeaving = "leaving"
	// MoveActivating: the replica is being made the guest (on the new
	// owner).
	MoveActivating = "activating"
	// MoveConverting: the guest is being made a replica (on the old owner).
	MoveConverting = "converting"
)

// Task types of a move (D11).
const (
	TaskGuestLeave       = "guest.leave"
	TaskGuestLeaveCancel = "guest.leave.cancel"
	TaskGuestActivate    = "guest.activate"
	TaskGuestToReplica   = "guest.to_replica"
)

// GuestMoving is what a guest's list and read say while the agent holds a
// move row of it.
type GuestMoving struct {
	State  string `json:"state"`
	MoveID string `json:"move_id"`
}

// Error codes of a move (D29, D17).
const (
	CodeMoveRefused       = "move_refused"
	CodeActivationRefused = "activation_refused"
	// CodeClusterStateUnknown: the agent could not read a confirmed state
	// of the cluster from its node's skep-cluster, and does nothing on a
	// guess (503; amendment 12). It passes by itself.
	CodeClusterStateUnknown = "cluster_state_unknown"
)

// Reasons of move_refused, activation_refused and of a gate's
// resource_busy (D10, D12, D17, D23, D29).
const (
	ReasonMoving          = "moving"
	ReasonActivating      = "activating"
	ReasonReplicaPool     = "replica_pool"
	ReasonHasSnapshots    = "has_snapshots"
	ReasonNotTarget       = "not_target"
	ReasonFullCopyNeeded  = "full_copy_needed"
	ReasonTooLate         = "too_late"
	ReasonNoMove          = "no_move"
	ReasonNotReady        = "not_ready"
	ReasonInterfaceInUse  = "interface_in_use"
	ReasonNameInUse       = "name_in_use"
	ReasonPlaceTaken      = "place_taken"
	ReasonFirmwareMissing = "firmware_missing"
	ReasonBhyve           = "bhyve_unavailable"
	ReasonQuarantined     = "quarantined"
	ReasonFailed          = "failed"
	ReasonReplicaPresent  = "replica_present"
	ReasonWrongBase       = "wrong_base"
	ReasonConverting      = "converting"
	ReasonQuorum          = "no_quorum"
	ReasonNotCurrent      = "not_current"
	// ReasonParentUnusable: the dataset the guest would go under exists and
	// cannot take it; ReasonQuotaBelowUsage: the jail's disk quota is below
	// what the copy uses (review fixes F1, F2).
	ReasonParentUnusable  = "parent_unusable"
	ReasonQuotaBelowUsage = "quota_below_usage"
	// What the agent saw for itself in the cluster's state (amendment 12):
	// no activation of the move pending here, the move still under way, or
	// this node still the owner.
	ReasonNotPending = "not_pending"
	ReasonMoveOpen   = "move_open"
	ReasonStillOwner = "still_owner"
	// ReasonNotConfirmed is cluster_state_unknown's.
	ReasonNotConfirmed = "not_confirmed"
)

// MoveRefused is a move_refused refusal (409).
func MoveRefused(reason, msg string, details map[string]any) *Error {
	d := map[string]any{"reason": reason}
	for k, v := range details {
		d[k] = v
	}
	return &Error{Code: CodeMoveRefused, Message: msg, Details: d}
}

// ActivationRefused is an activation_refused refusal (409).
func ActivationRefused(reason, msg string, details map[string]any) *Error {
	d := map[string]any{"reason": reason}
	for k, v := range details {
		d[k] = v
	}
	return &Error{Code: CodeActivationRefused, Message: msg, Details: d}
}

// ClusterStateUnknown is a cluster_state_unknown refusal (503): why says
// what was missing.
func ClusterStateUnknown(why string) *Error {
	return &Error{Code: CodeClusterStateUnknown,
		Message: "the cluster's state is not known on this node, so nothing was changed; it is tried again: " + why,
		Details: map[string]any{"reason": ReasonNotConfirmed}}
}

// MoveBusy is the gate's resource_busy refusal of a task on a moving
// guest (D10).
func MoveBusy(kind, id, state, moveID string) *Error {
	return &Error{Code: CodeResourceBusy,
		Message: "the " + kind + " " + id + " is moving (" + state + "); it cannot be started, changed, backed up, snapshotted or deleted until the move has ended",
		Details: map[string]any{"reason": ReasonMoving, "move_id": moveID, "state": state}}
}

// MoveCheck is the answer of a move's check on the old owner (D12).
type MoveCheck struct {
	GuestID            string   `json:"guest_id"`
	Kind               string   `json:"kind"`
	Running            bool     `json:"running"`
	MediaDropped       []string `json:"media_dropped"`
	SnapshotsDiscarded int      `json:"snapshots_discarded"`
	Snapshots          []string `json:"snapshots"`
}

// GuestMoveRequest is the body of a move's agent tasks and checks (D11).
type GuestMoveRequest struct {
	Kind    string `json:"kind"`
	GuestID string `json:"guest_id"`
	MoveID  string `json:"move_id"`
	// ClusterID is the cluster the move belongs to (guest.leave, D27).
	ClusterID string `json:"cluster_id,omitempty"`
	// DiscardSnapshots: the operator agreed that the guest's snapshots
	// other than Skep's replication snapshots are destroyed (D12).
	DiscardSnapshots bool `json:"discard_snapshots,omitempty"`
	// Base is the final replication snapshot's name (guest.to_replica,
	// guest.activate, the activation check).
	Base string `json:"base,omitempty"`
}

// GuestMoveResult is a move task's result.
type GuestMoveResult struct {
	GuestID      string   `json:"guest_id"`
	Kind         string   `json:"kind"`
	MoveID       string   `json:"move_id"`
	State        string   `json:"state,omitempty"`
	WasRunning   bool     `json:"was_running"`
	Changed      bool     `json:"changed"`
	MediaDropped []string `json:"media_dropped,omitempty"`
	// TemplateID and ClonedFrom are what the guest came from on its old
	// owner; neither is kept on the new one (D16).
	TemplateID         string `json:"template_id,omitempty"`
	ClonedFrom         string `json:"cloned_from,omitempty"`
	SnapshotsDiscarded int    `json:"snapshots_discarded,omitempty"`
	// StartDue is guest.leave.cancel's: the guest ran before the move and
	// did not run when the row went (review fix F5), or still ran with a
	// stop begun (amendment 10).
	StartDue bool `json:"start_due,omitempty"`
	// Stopping is guest.leave.cancel's: the start is due once that stop is
	// over.
	Stopping bool `json:"stopping,omitempty"`
	// QuotaNotSet is guest.activate's: the jail's disk quota is below what
	// its copy uses, and the guest has none now (review fix F2).
	QuotaNotSet bool `json:"quota_not_set,omitempty"`
}

// GuestMoveRow is an agent's move row as its list gives it (health, D33).
type GuestMoveRow struct {
	GuestID   string `json:"guest_id"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	MoveID    string `json:"move_id"`
	ClusterID string `json:"cluster_id"`
	// WasRunning is whether the guest ran when the move began; Base is the
	// snapshot of the move's last copy, "" before one.
	WasRunning bool      `json:"was_running"`
	Base       string    `json:"base,omitempty"`
	Since      time.Time `json:"since"`
	// Running says whether a task of the move is running now.
	Running bool `json:"running"`
	// Problem names why the start sweep could not finish it, or "".
	Problem string `json:"problem,omitempty"`
}

// Steps of a move as GET …/move names them (D29).
const (
	MoveStepMarking       = "marking"
	MoveStepCopying       = "copying"
	MoveStepStopping      = "stopping"
	MoveStepLastCopy      = "last_copy"
	MoveStepConfirming    = "confirming"
	MoveStepChangingOwner = "changing_owner"
	MoveStepActivating    = "activating"
	MoveStepStarting      = "starting"
	MoveStepConverting    = "converting"
	MoveStepAborting      = "aborting"
)

// MoveRequest is POST …/move's body (D29): the node to move to, by ID or
// name, and whether the guest's own snapshots may be discarded.
type MoveRequest struct {
	To               string `json:"to"`
	DiscardSnapshots bool   `json:"discard_snapshots,omitempty"`
}

// MoveStarted is POST …/move's answer (202).
type MoveStarted struct {
	MoveID             string   `json:"move_id"`
	GuestID            string   `json:"guest_id"`
	From               string   `json:"from"`
	To                 string   `json:"to"`
	WasRunning         bool     `json:"was_running"`
	MediaDropped       []string `json:"media_dropped"`
	SnapshotsDiscarded int      `json:"snapshots_discarded"`
}

// MoveAbortRequest is POST …/move/abort's body.
type MoveAbortRequest struct {
	MoveID string `json:"move_id"`
}

// MoveAbortStarted is POST …/move/abort's answer (202).
type MoveAbortStarted struct {
	MoveID  string `json:"move_id"`
	GuestID string `json:"guest_id"`
}

// LastMove is the last move of a guest as the cluster state records it.
type LastMove struct {
	MoveID string `json:"move_id"`
	From   string `json:"from"`
	To     string `json:"to"`
	Result string `json:"result"`
	Detail string `json:"detail,omitempty"`
}

// MoveView is GET …/move's answer (D29).
type MoveView struct {
	GuestID string `json:"guest_id"`
	Moving  bool   `json:"moving"`
	MoveID  string `json:"move_id,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	// Step and Message say what the move does now; Since is when the
	// step began. Empty when this node runs no step of it.
	Step              string     `json:"step,omitempty"`
	Message           string     `json:"message,omitempty"`
	Since             *time.Time `json:"since,omitempty"`
	ActivationPending bool       `json:"activation_pending"`
	LastMove          *LastMove  `json:"last_move"`
	// StartFailed says the last move completed but the guest did not
	// start on its new node.
	StartFailed bool `json:"start_failed"`
}

// MoveDetailStartFailed is a completed move's detail when the start on
// the new node failed (D24).
const MoveDetailStartFailed = "start_failed"
