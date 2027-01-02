package models

import (
	"encoding/json"
	"time"
)

// Replication's agent half (ADR 0014 B7, amendment 2; step 9a-2a).

// Task types of replication.
const (
	TaskGuestReplicate      = "guest.replicate"
	TaskGuestReplicaDiscard = "guest.replica.discard"
	// TaskGuestReplicationClear ends a running replication of a guest the
	// agent holds and destroys its replication snapshots (step 9a-2b, D15).
	TaskGuestReplicationClear = "guest.replication.clear"
)

// ReplicationGuest names a guest the agent holds: the body of the check and
// of the clear (step 9a-2b, D15, D16).
type ReplicationGuest struct {
	Kind    string `json:"kind"`
	GuestID string `json:"guest_id"`
}

// ReplicationCheck is the check's answer: whether guest.replicate would
// accept the guest, and if not, its refusal's reason and text.
type ReplicationCheck struct {
	Replicable bool   `json:"replicable"`
	Reason     string `json:"reason,omitempty"`
	Message    string `json:"message,omitempty"`
}

// ReplicationClearResult is guest.replication.clear's result.
type ReplicationClearResult struct {
	GuestID   string   `json:"guest_id"`
	Destroyed []string `json:"replication_snapshots_destroyed"`
}

// Error codes of replication. Each carries details.reason.
const (
	// CodeReplicationRefused: a replication refused before it changed
	// anything, or refused by the receiver (B7.1, B17.6).
	CodeReplicationRefused = "replication_refused"
	// CodeReplicationFailed: a replication that failed after it started:
	// the stream was not attached, ended, or its outcome is unknown.
	CodeReplicationFailed = "replication_failed"
)

// Reasons (details.reason) of the two codes.
const (
	ReasonDirectoryPool = "directory_pool"
	ReasonEncrypted     = "encrypted"
	ReasonBusy          = "busy"
	ReasonIsOwner       = "is_owner"
	ReasonNoReplicaPool = "no_replica_pool"
	ReasonBaseMismatch  = "base_mismatch"
	ReasonMACInUse      = "mac_in_use"
	ReasonChecksum      = "checksum"
	ReasonReceiveFailed = "receive_failed"
	ReasonNotAttached   = "not_attached"
	ReasonStreamEnded   = "stream_ended"
	ReasonOutcomeKnown  = "outcome_unknown"
	ReasonInvalid       = "invalid"
	// Review fixes F3 and F5 of amendment 2.
	ReasonGuestChanged = "guest_changed"
	ReasonSeveralPools = "several_pools"
	ReasonNoZFSDisk    = "no_zfs_disk"
	// ReasonNotFound is the check's answer for a guest the agent does not
	// hold (step 9a-2b, D16).
	ReasonNotFound = "not_found"
)

// ReplicationRefused is a replication_refused error.
func ReplicationRefused(reason, message string, details map[string]any) *Error {
	d := map[string]any{"reason": reason}
	for k, v := range details {
		d[k] = v
	}
	return &Error{Code: CodeReplicationRefused, Message: message, Details: d}
}

// Replica states (B17.1 as built).
const (
	ReplicaReceiving = "receiving"
	ReplicaReady     = "ready"
	ReplicaReplacing = "replacing"
	// ReplicaConverting is a node route's answer while this node's agent
	// still holds the guest or its move row (ADR 0014 amendment 9, D28):
	// the guest is being made a replica here; the new owner waits and never
	// takes it for "no replica".
	ReplicaConverting = "converting"
)

// ReplicaBase is a replication base: the snapshot's short name and, per
// dataset by its name relative to the guest's top ("" for the top,
// "disk<slot>" for a VM's disk), the snapshot's ZFS guid (D6).
type ReplicaBase struct {
	Snapshot string            `json:"snapshot"`
	GUIDs    map[string]string `json:"guids"`
}

// Same reports whether two bases are the same: the name, the dataset list
// and every GUID equal.
func (b ReplicaBase) Same(o ReplicaBase) bool {
	if b.Snapshot == "" || b.Snapshot != o.Snapshot || len(b.GUIDs) != len(o.GUIDs) {
		return false
	}
	for k, v := range b.GUIDs {
		if v == "" || o.GUIDs[k] != v {
			return false
		}
	}
	return true
}

// Replica is a replica record as the agent's internal API answers it
// (GET /internal/v1/replicas).
type Replica struct {
	GuestID string `json:"guest_id"`
	// Kind is "vm" or "container".
	Kind  string `json:"kind"`
	State string `json:"state"`
	// Base is the complete copy's base; nil while the first copy is
	// received.
	Base *ReplicaBase `json:"base,omitempty"`
	// Next is the base a replacement installs (state replacing).
	Next         *ReplicaBase    `json:"next,omitempty"`
	Definition   json.RawMessage `json:"definition,omitempty"`
	MACAddresses []string        `json:"mac_addresses"`
	// MissingBridges are the definition's bridges that this node's
	// network.bridges does not list.
	MissingBridges []string `json:"missing_bridges"`
	// OriginNode is the origin as the caller named it, not verified.
	OriginNode string     `json:"origin_node,omitempty"`
	ReceivedAt *time.Time `json:"received_at,omitempty"`
	Bytes      int64      `json:"bytes"`
}

// ReplicaList is the answer of GET /internal/v1/replicas.
type ReplicaList struct {
	Items []Replica `json:"items"`
}

// ReplicateRequest is the body of POST /internal/v1/replications: the
// guest and the base its target has (none for a first copy).
type ReplicateRequest struct {
	Kind    string       `json:"kind"`
	GuestID string       `json:"guest_id"`
	Base    *ReplicaBase `json:"base"`
	// MoveID is set for a move's copy (ADR 0014 amendment 9, D15): the
	// gate lets it through while the guest's move row of that move is
	// leaving, and its base is recorded in that row.
	MoveID string `json:"move_id,omitempty"`
	// LastCopy says that this is the move's last copy: the agent refuses it
	// (move_refused, running) unless the guest is stopped (amendment 10).
	LastCopy bool `json:"last_copy,omitempty"`
}

// ReplicateResult is a successful guest.replicate's result.
type ReplicateResult struct {
	GuestID string      `json:"guest_id"`
	Mode    string      `json:"mode"`
	Bytes   int64       `json:"bytes_sent"`
	Seconds float64     `json:"seconds"`
	Base    ReplicaBase `json:"base"`
	// Destroyed are the replication snapshots the run removed.
	Destroyed []string `json:"replication_snapshots_destroyed"`
}

// AuditDetails is the result in the task's "finished" audit entry.
func (r ReplicateResult) AuditDetails() map[string]any {
	return map[string]any{"guest_id": r.GuestID, "mode": r.Mode, "bytes_sent": r.Bytes,
		"base": r.Base.Snapshot, "replication_snapshots_destroyed": r.Destroyed}
}

// Replication between nodes, the public API (step 9a-2b, D17).

// Refusal reasons of a replication setting or run, besides the agent's.
const (
	ReasonNotConfigured   = "not_configured"
	ReasonLevel           = "level"
	ReasonNotOwner        = "not_owner"
	ReasonMaintenance     = "maintenance"
	ReasonTargetUnusable  = "target_unusable"
	ReasonTargetNotMember = "target_not_member"
	ReasonTargetIsOwner   = "target_is_owner"
)

// ReplicationSetting is a guest's replication setting: its target node and
// how often it is copied.
type ReplicationSetting struct {
	Target     string `json:"target"`
	TargetName string `json:"target_name"`
	IntervalS  int64  `json:"interval_s"`
}

// ReplicaReadiness is what the target last said of its replica.
type ReplicaReadiness struct {
	Ready          bool     `json:"ready"`
	Base           string   `json:"base,omitempty"`
	MissingBridges []string `json:"missing_bridges"`
}

// TargetReplica is the replica the target holds: state "none" when it
// holds none.
type TargetReplica struct {
	GuestID        string       `json:"guest_id"`
	State          string       `json:"state"`
	Base           *ReplicaBase `json:"base,omitempty"`
	ReceivedAt     *time.Time   `json:"received_at,omitempty"`
	Bytes          int64        `json:"bytes"`
	MissingBridges []string     `json:"missing_bridges"`
	// HAAllowed: the target's agent accepts HA guests (it has a watchdog or
	// the exception). A build before HA does not send it.
	HAAllowed bool `json:"ha_allowed,omitempty"`
}

// ReplicationView is GET /vms/{id}/replication and
// /containers/{id}/replication. Setting is null without a setting; Replica
// is null, with ReplicaError, when the target could not be asked.
type ReplicationView struct {
	GuestID      string              `json:"guest_id"`
	Setting      *ReplicationSetting `json:"setting"`
	ReplicaReady *ReplicaReadiness   `json:"replica_ready"`
	RunTaskID    string              `json:"run_task_id,omitempty"`
	Replica      *TargetReplica      `json:"replica"`
	ReplicaError *ErrorBody          `json:"replica_error,omitempty"`
	// Schedule is the owner's schedule of copies (step 9a-2c, D12); null
	// without a setting.
	Schedule *ReplicationSchedule `json:"schedule"`
}

// ReplicationRun is one finished guest.replicate on the owner: its task,
// status and times, the mode when it succeeded, and the error's code and
// reason when it failed.
type ReplicationRun struct {
	TaskID     string     `json:"task_id"`
	Status     TaskStatus `json:"status"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Mode       string     `json:"mode,omitempty"`
	ErrorCode  string     `json:"error_code,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

// ReplicationAccepted is the newest succeeded guest.replicate: its task,
// times, mode, bytes and the base it made.
type ReplicationAccepted struct {
	TaskID     string     `json:"task_id"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Mode       string     `json:"mode"`
	Bytes      int64      `json:"bytes"`
	Base       string     `json:"base"`
}

// ReplicationStatus is the agent's status read of a guest it holds
// (POST /internal/v1/replications/status, step 9a-2c, D1): its replication
// snapshots, the mode guest.replicate would use with the base asked about,
// the unfinished guest.replicate, the newest finished and the newest
// succeeded one, and the failed ones since that (counting stops at
// MaxFailuresCounted).
type ReplicationStatus struct {
	GuestID        string               `json:"guest_id"`
	Snapshots      []string             `json:"snapshots"`
	NextMode       string               `json:"next_mode"`
	RunningTaskID  string               `json:"running_task_id,omitempty"`
	Last           *ReplicationRun      `json:"last"`
	LastAccepted   *ReplicationAccepted `json:"last_accepted"`
	FailuresInARow int                  `json:"failures_in_a_row"`
}

// MaxFailuresCounted is where the status read stops counting failures.
const MaxFailuresCounted = 10

// ReplicationSchedule is the owner's schedule of a replicated guest (step
// 9a-2c, D12): the last run, when the last accepted copy's snapshot was
// taken and its age by this node's clock, whether the replica is late,
// when the next copy is due (null while one runs or the guest waits), why
// it waits and in words (empty when it does not wait), the failures in a
// row and the mode of the next copy.
type ReplicationSchedule struct {
	LastRun        *ReplicationRun `json:"last_run"`
	LastAcceptedAt *time.Time      `json:"last_accepted_at"`
	AgeS           *int64          `json:"age_s"`
	Late           bool            `json:"late"`
	NextRunAt      *time.Time      `json:"next_run_at"`
	Waiting        string          `json:"waiting"`
	WaitingMessage string          `json:"waiting_message"`
	FailuresInARow int             `json:"failures_in_a_row"`
	NextMode       string          `json:"next_mode"`
}

// Roles of a replica a node holds (GET /replicas, step 9a-2c, D15).
const (
	ReplicaRoleTarget   = "target"
	ReplicaRoleLeftOver = "left_over"
	ReplicaRoleUnknown  = "unknown"
)

// ReasonInUse refuses the discard of a replica whose node is its guest's
// replication target (D16).
const ReasonInUse = "in_use"

// NodeReplica is one replica a node holds (D15): never its stored
// definition.
type NodeReplica struct {
	GuestID        string     `json:"guest_id"`
	Kind           string     `json:"kind"`
	Name           string     `json:"name"`
	State          string     `json:"state"`
	Base           string     `json:"base,omitempty"`
	ReceivedAt     *time.Time `json:"received_at,omitempty"`
	Bytes          int64      `json:"bytes"`
	MissingBridges []string   `json:"missing_bridges"`
	OriginNode     string     `json:"origin_node,omitempty"`
	OriginName     string     `json:"origin_name,omitempty"`
	Role           string     `json:"role"`
}

// NodeReplicaList is GET /replicas.
type NodeReplicaList struct {
	NodeID string        `json:"node_id"`
	Items  []NodeReplica `json:"items"`
}

// ReplicationSetRequest is the body of PUT …/replication: a target (a node
// ID or name) and an interval, or a null target to turn replication off.
type ReplicationSetRequest struct {
	Target    *string `json:"target"`
	IntervalS *int64  `json:"interval_s,omitempty"`
}

// Interval bounds of a replication setting.
const (
	DefaultReplicationInterval = 900
	MinReplicationInterval     = 60
	MaxReplicationInterval     = 7 * 24 * 3600
)

// ReplicationSetResult is PUT …/replication's answer. Outcome is applied
// or unchanged. TaskID is the first copy's task for a new or changed
// target, or the clear's when replication was turned off;
// FirstRunRefused says why the first copy did not start (the setting
// stays); ClearRefused why the clear of replication snapshots was not
// submitted when replication was turned off (review fix G4); ReplicaLeft
// names the old target's replica when that node could not be asked to
// discard it, or refused (review fix G1).
type ReplicationSetResult struct {
	GuestID         string              `json:"guest_id"`
	Setting         *ReplicationSetting `json:"setting"`
	Outcome         string              `json:"outcome"`
	TaskID          string              `json:"task_id,omitempty"`
	FirstRunRefused *ErrorBody          `json:"first_run_refused,omitempty"`
	ClearRefused    *ErrorBody          `json:"clear_refused,omitempty"`
	ReplicaLeft     *ReplicaLeft        `json:"replica_left,omitempty"`
}

// ReplicaDiscard is the target's answer to its guest's owner when it holds
// no replica to discard: state none (review fix G1).
type ReplicaDiscard struct {
	GuestID string `json:"guest_id"`
	State   string `json:"state"`
}

// ReplicaLeft is a replica another node still holds because it could not
// be asked to discard it, or refused, when replication was turned off,
// its target changed or its guest deleted (review fix G1): the node, the
// reason (an error code or a refusal's reason) and a text saying the copy
// stays until it is discarded on that node.
type ReplicaLeft struct {
	Target     string `json:"target"`
	TargetName string `json:"target_name"`
	Reason     string `json:"reason"`
	Message    string `json:"message"`
}
