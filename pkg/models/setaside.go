package models

import (
	"encoding/json"
	"time"
)

// Set-aside copies (ADR 0014 A13, amendment 6): a guest's datasets as they
// were before a restore over the original, kept under
// <pool>/<root>/setaside/<guest-id>-<UTC> until an administrator discards
// them. Skep never destroys one on its own.

// TaskSetAsideDiscard destroys one set-aside copy, on an explicit request.
const TaskSetAsideDiscard = "guest.set_aside.discard"

// CheckSetAside is the agent's health check of set-aside copies: degraded
// while one waits to be discarded. Not critical.
const CheckSetAside = "set_aside"

// CodeSetAsideRefused: a discard refused before anything was destroyed.
// It carries details.reason.
const CodeSetAsideRefused = "set_aside_refused"

// Reasons of restore over the original and of a discard, beside the
// shared ones (busy, not_found, not_owner, kind).
const (
	ReasonRunning   = "running"
	ReasonHasClones = "has_clones"
	ReasonHeld      = "held"
)

// Set-aside states and reasons.
const (
	SetAsidePending = "pending"
	SetAsideKept    = "kept"
	// SetAsideRestore is a copy a restore over the original made.
	SetAsideRestore = "restore"
)

// SetAsideRefused is a set_aside_refused error.
func SetAsideRefused(reason, message string, details map[string]any) *Error {
	return refusedError(CodeSetAsideRefused, reason, message, details)
}

// SetAsideRecord is one row of the agent's set_aside table.
type SetAsideRecord struct {
	ID        string `json:"id"`
	GuestID   string `json:"guest_id"`
	Kind      string `json:"kind"`
	GuestName string `json:"guest_name"`
	Pool      string `json:"pool"`
	Dataset   string `json:"dataset"`
	// Definition is the guest's definition as it was (as a backup's header
	// holds it); NewRows is what the restore writes, emptied once kept.
	Definition json.RawMessage `json:"definition,omitempty"`
	NewRows    json.RawMessage `json:"new_rows,omitempty"`
	Reason     string          `json:"reason"`
	BackupID   string          `json:"backup_id,omitempty"`
	TaskID     string          `json:"task_id"`
	State      string          `json:"state"`
	SetAsideAt time.Time       `json:"set_aside_at"`
}

// SetAsideCopy is one copy in a node's list.
type SetAsideCopy struct {
	ID         string    `json:"id"`
	GuestID    string    `json:"guest_id"`
	GuestName  string    `json:"guest_name"`
	Kind       string    `json:"kind"`
	Reason     string    `json:"reason"`
	BackupID   string    `json:"backup_id,omitempty"`
	TaskID     string    `json:"task_id"`
	SetAsideAt time.Time `json:"set_aside_at"`
	Pool       string    `json:"pool"`
	Dataset    string    `json:"dataset"`
	// UsedBytes is the dataset's used, absent when ZFS did not answer.
	UsedBytes *int64 `json:"used_bytes,omitempty"`
	// GuestExists says whether the guest still exists on this node.
	GuestExists bool `json:"guest_exists"`
}

// SetAsideList is a node's set-aside copies; unfinished are rows of a
// restore over that has not settled.
type SetAsideList struct {
	NodeID     string         `json:"node_id,omitempty"`
	NodeName   string         `json:"node_name,omitempty"`
	Items      []SetAsideCopy `json:"items"`
	Unfinished []SetAsideCopy `json:"unfinished"`
}

// SetAsideDiscardRequest is the body of a discard: the copy's guest ID,
// typed back.
type SetAsideDiscardRequest struct {
	GuestID string `json:"guest_id"`
}

// SetAsideDiscardResult is guest.set_aside.discard's result.
type SetAsideDiscardResult struct {
	ID        string `json:"id"`
	GuestID   string `json:"guest_id"`
	GuestName string `json:"guest_name"`
	Dataset   string `json:"dataset"`
	Reason    string `json:"reason"`
	// Released are the snapshots whose Skep hold was released first.
	Released []string `json:"released"`
}

// AuditDetails implements the task engine's Audited: the copy stays on
// the record.
func (r SetAsideDiscardResult) AuditDetails() map[string]any {
	return map[string]any{"set_aside_id": r.ID, "guest_id": r.GuestID, "guest_name": r.GuestName, "dataset": r.Dataset,
		"reason": r.Reason, "released": r.Released}
}

// SnapshotClonesMessage is snapshot_has_clones's text: a set-aside copy
// among the clones is named, with the command that discards it.
func SnapshotClonesMessage(clones []SnapshotClone) string {
	for _, c := range clones {
		if c.SetAside {
			return "the set-aside copy " + c.ID + " of the guest " + c.Name + " depends on the snapshot; it is kept until an " +
				"administrator discards it (skepctl ha set-aside discard " + c.ID + " --node <this node>)"
		}
	}
	return "a linked clone depends on the snapshot; delete the clone first"
}
