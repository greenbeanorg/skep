package models

import "time"

// Guest backups (ADR 0014 B12, amendment 5; step 9a-3a): a backup is a
// file in the backup directory a node names in agent.json.

// Task types of backups.
const (
	TaskGuestBackup  = "guest.backup"
	TaskGuestRestore = "guest.restore"
)

// Error codes of backups. Each carries details.reason.
const (
	// CodeBackupRefused: a backup refused before it changed anything.
	CodeBackupRefused = "backup_refused"
	// CodeRestoreRefused: a restore refused before anything was received.
	CodeRestoreRefused = "restore_refused"
)

// Reasons (details.reason) of the two codes, beside the replication
// reasons they share (directory_pool, encrypted, several_pools,
// no_zfs_disk, busy, checksum, invalid, not_configured).
const (
	ReasonDirectoryUnsafe = "directory_unsafe"
	ReasonNoSpace         = "no_space"
	ReasonTruncated       = "truncated"
	ReasonDuplicate       = "duplicate"
	ReasonNotBuilt        = "not_built"
	ReasonNoPool          = "no_pool"
	ReasonMissingBridges  = "missing_bridges"
	ReasonKind            = "kind"
	ReasonFormat          = "format"
)

// BackupRefused is a backup_refused error.
func BackupRefused(reason, message string, details map[string]any) *Error {
	return refusedError(CodeBackupRefused, reason, message, details)
}

// RestoreRefused is a restore_refused error.
func RestoreRefused(reason, message string, details map[string]any) *Error {
	return refusedError(CodeRestoreRefused, reason, message, details)
}

func refusedError(code, reason, message string, details map[string]any) *Error {
	d := map[string]any{"reason": reason}
	for k, v := range details {
		d[k] = v
	}
	return &Error{Code: code, Message: message, Details: d}
}

// BackupRequest asks the agent for guest.backup.
type BackupRequest struct {
	Kind    string `json:"kind"`
	GuestID string `json:"guest_id"`
	// Keep, 1 to 365, applies keep N after the backup (step 9a-3c, D7);
	// 0 or absent applies none.
	Keep int `json:"keep,omitempty"`
}

// BackupDataset is one dataset of a backup: its role ("root" or
// "disk<slot>"), its type ("filesystem" or "volume"), its pool, and, in a
// task's result, the bytes of its stream.
type BackupDataset struct {
	Role  string `json:"role"`
	Type  string `json:"type"`
	Pool  string `json:"pool"`
	Bytes int64  `json:"bytes,omitempty"`
}

// BackupResult is guest.backup's result.
type BackupResult struct {
	BackupID  string          `json:"backup_id"`
	GuestID   string          `json:"guest_id"`
	File      string          `json:"file"`
	SizeBytes int64           `json:"size_bytes"`
	Datasets  []BackupDataset `json:"datasets"`
	Seconds   float64         `json:"seconds"`
	// Keep is what keep N did, when it was asked (step 9a-3c, D8).
	Keep *BackupKeep `json:"keep,omitempty"`
}

// DirectoryCheck is the outcome of the backup directory's last check.
type DirectoryCheck struct {
	Directory string     `json:"directory"`
	OK        bool       `json:"ok"`
	Problem   string     `json:"problem,omitempty"`
	At        *time.Time `json:"at,omitempty"`
}

// BackupFile is one backup file a node's directory holds: its header's
// fields without the definition, or the reader's error.
type BackupFile struct {
	Path      string    `json:"path"`
	SizeBytes int64     `json:"size_bytes"`
	Modified  time.Time `json:"modified"`
	// Error is set when the header does not parse; the fields below are
	// then empty.
	Error     string          `json:"error,omitempty"`
	Duplicate bool            `json:"duplicate,omitempty"`
	BackupID  string          `json:"backup_id,omitempty"`
	GuestID   string          `json:"guest_id,omitempty"`
	Kind      string          `json:"kind,omitempty"`
	Name      string          `json:"name,omitempty"`
	Created   *time.Time      `json:"created,omitempty"`
	NodeID    string          `json:"node_id,omitempty"`
	NodeName  string          `json:"node_name,omitempty"`
	Version   string          `json:"version,omitempty"`
	Snapshot  string          `json:"snapshot,omitempty"`
	Datasets  []BackupDataset `json:"datasets,omitempty"`
}

// UnfinishedBackup is a .partial file: a backup being written, or left by
// one that did not finish.
type UnfinishedBackup struct {
	Path      string    `json:"path"`
	SizeBytes int64     `json:"size_bytes"`
	Modified  time.Time `json:"modified"`
}

// BackupList is what a node's backup directory holds (GET /backups).
type BackupList struct {
	NodeID     string             `json:"node_id,omitempty"`
	NodeName   string             `json:"node_name,omitempty"`
	Configured bool               `json:"configured"`
	Directory  *DirectoryCheck    `json:"directory,omitempty"`
	Items      []BackupFile       `json:"items"`
	Unfinished []UnfinishedBackup `json:"unfinished"`
}

// Restore modes.
const (
	RestoreNew  = "new"
	RestoreOver = "over"
)

// RestoreRequest is POST /backups/restore's body.
type RestoreRequest struct {
	BackupID string `json:"backup_id"`
	Mode     string `json:"mode"`
	Name     string `json:"name,omitempty"`
	Pool     string `json:"pool,omitempty"`
}

// AgentRestoreRequest asks the agent for guest.restore: the public request
// with the kind skep-api's permission check allowed.
type AgentRestoreRequest struct {
	BackupID string `json:"backup_id"`
	Kind     string `json:"kind"`
	Name     string `json:"name,omitempty"`
	Pool     string `json:"pool,omitempty"`
	// Mode is RestoreNew (empty) or RestoreOver; over takes no name or
	// pool: the guest is the one the backup names, in its present pool.
	Mode string `json:"mode,omitempty"`
}

// RestoreStarted is the answer to a restore: its task and the guest it
// makes.
type RestoreStarted struct {
	Task    Task   `json:"task"`
	GuestID string `json:"guest_id"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Pool    string `json:"pool"`
	// Mode, and for over the set-aside copy's ID (the task's).
	Mode       string `json:"mode,omitempty"`
	SetAsideID string `json:"set_aside_id,omitempty"`
}

// RestoreResult is guest.restore's result.
type RestoreResult struct {
	GuestID         string          `json:"guest_id"`
	Name            string          `json:"name"`
	Kind            string          `json:"kind"`
	Pool            string          `json:"pool"`
	Datasets        []BackupDataset `json:"datasets"`
	BackupID        string          `json:"backup_id"`
	OriginalGuestID string          `json:"original_guest_id"`
	OriginalName    string          `json:"original_name"`
	MediaDropped    []string        `json:"media_dropped"`
	TemplateID      string          `json:"template_id,omitempty"`
	ClonedFrom      string          `json:"cloned_from_snapshot_id,omitempty"`
	Seconds         float64         `json:"seconds"`
	// Over the original: the mode, the set-aside copy, and the user
	// snapshots that went with it (their names).
	Mode              string   `json:"mode,omitempty"`
	SetAsideID        string   `json:"set_aside_id,omitempty"`
	SetAsideDataset   string   `json:"set_aside_dataset,omitempty"`
	SnapshotsSetAside []string `json:"snapshots_set_aside,omitempty"`
}
