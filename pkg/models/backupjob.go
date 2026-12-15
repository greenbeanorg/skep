package models

import "time"

// The daily backup job, keep N and the copy of Skep's own state (ADR 0014
// B12.3; step 9a-3c).

// TaskNodeStateBackup is the agent's own daily copy of Skep's state (D11,
// D12): the three databases' backups copied into the backup directory.
const TaskNodeStateBackup = "node.state_backup"

// Bounds and defaults of keep N (D1, D7) and of the state copies (D12).
const (
	MinBackupKeep     = 1
	MaxBackupKeep     = 365
	DefaultBackupKeep = 7
	StateBackupKeep   = 14
)

// CheckBackupJobs is skep-api's health check of the guests' daily backup
// jobs (D22). Not critical.
const CheckBackupJobs = "backup_jobs"

// BackupKeep is what keep N did after a backup (D8): the number asked, the
// files removed, how many entries of the guest's subdirectory were left
// alone because they are not keep N's candidates, and the files that could
// not be removed. Problem is set when the subdirectory could not be listed
// (then nothing was removed).
type BackupKeep struct {
	Keep       int                 `json:"keep"`
	Removed    []BackupKeepRemoved `json:"removed"`
	LeftAlone  int                 `json:"left_alone"`
	NotRemoved []BackupKeepFailed  `json:"not_removed,omitempty"`
	Problem    string              `json:"problem,omitempty"`
}

// BackupKeepRemoved is one file keep N removed.
type BackupKeepRemoved struct {
	File     string `json:"file"`
	BackupID string `json:"backup_id"`
	Bytes    int64  `json:"bytes"`
}

// BackupKeepFailed is one file keep N could not remove, with why.
type BackupKeepFailed struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

// AuditDetails is guest.backup's audit entry (tasks.Audited): the backup
// and every removal keep N made (D8).
func (r BackupResult) AuditDetails() map[string]any {
	d := map[string]any{"backup_id": r.BackupID, "guest_id": r.GuestID, "file": r.File, "size_bytes": r.SizeBytes}
	if r.Keep != nil {
		d["keep"] = r.Keep.Keep
		d["keep_removed"] = r.Keep.Removed
		if len(r.Keep.NotRemoved) > 0 {
			d["keep_not_removed"] = r.Keep.NotRemoved
		}
	}
	return d
}

// BackupStatusRequest asks the agent's status read of a guest (D9).
type BackupStatusRequest struct {
	Kind    string `json:"kind"`
	GuestID string `json:"guest_id"`
}

// BackupRun is one finished guest.backup: its task, status, times and,
// when it did not succeed, its error code and reason.
type BackupRun struct {
	TaskID     string     `json:"task_id"`
	Status     TaskStatus `json:"status"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	ErrorCode  string     `json:"error_code,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

// BackupStatus is the agent's status read of a guest it holds (POST
// /internal/v1/backups/status, D9). It makes no file-system read: the
// directory's state is its last check.
type BackupStatus struct {
	GuestID string `json:"guest_id"`
	// DailyHour is backup.daily_hour (UTC).
	DailyHour int `json:"daily_hour"`
	// Configured says a backup directory is named; Directory is its last
	// check.
	Configured bool            `json:"configured"`
	Directory  *DirectoryCheck `json:"directory,omitempty"`
	// CanBackUp is false, with Reason and Message, when a backup of the
	// guest would be refused by a check that needs no snapshot.
	CanBackUp bool   `json:"can_back_up"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message,omitempty"`
	// RunningTaskID is an unfinished guest.backup of the guest, by anyone.
	RunningTaskID string `json:"running_task_id,omitempty"`
	// LastDaily is the newest finished guest.backup of the guest whose
	// actor is skep:backup; DailyFailuresInARow the failed daily backups
	// since the newest succeeded one (cancelled and interrupted are not
	// failures; counting stops at MaxFailuresCounted).
	LastDaily           *BackupRun `json:"last_daily"`
	DailyFailuresInARow int        `json:"daily_failures_in_a_row"`
}

// BackupJobSetting is a guest's daily backup job.
type BackupJobSetting struct {
	Keep int `json:"keep"`
}

// BackupJobSchedule is the owner's schedule of a guest's daily backup
// (D23): the last daily backup, when the next is due (null while one runs
// or the guest waits), why it waits and in words, and the failures in a
// row; and the last daily backup refused before a task existed (step
// 9a-4, D1).
type BackupJobSchedule struct {
	LastDaily      *BackupRun     `json:"last_daily"`
	NextRunAt      *time.Time     `json:"next_run_at"`
	Waiting        string         `json:"waiting"`
	WaitingMessage string         `json:"waiting_message"`
	FailuresInARow int            `json:"failures_in_a_row"`
	LastRefusal    *BackupRefusal `json:"last_refusal"`
}

// BackupRefusal is a daily backup refused before a task existed (step
// 9a-4, D1): when, details.reason (or the error's code when it has
// none), and the refusal's words as the agent gave them, at most
// MaxRefusalMessage bytes. Kept in skep-api's memory only.
type BackupRefusal struct {
	At      time.Time `json:"at"`
	Reason  string    `json:"reason"`
	Message string    `json:"message"`
}

// MaxRefusalMessage is how many characters of a refusal's words
// BackupRefusal keeps.
const MaxRefusalMessage = 300

// BackupJobView is GET …/backup-job (D23), and PUT's answer with its
// outcome (D24).
type BackupJobView struct {
	GuestID   string             `json:"guest_id"`
	Job       *BackupJobSetting  `json:"job"`
	DailyHour int                `json:"daily_hour"`
	Schedule  *BackupJobSchedule `json:"schedule"`
	// Outcome is PUT's: applied or unchanged.
	Outcome string `json:"outcome,omitempty"`
}

// BackupJobSetRequest is PUT …/backup-job's body (D24): enabled, and keep
// 1 to 365 with enabled true.
type BackupJobSetRequest struct {
	Enabled *bool `json:"enabled"`
	Keep    *int  `json:"keep"`
}

// BackupStarted is the answer to a backup by hand (D21): the task, with
// keep N as it was asked of the agent, or why it was not applied.
type BackupStarted struct {
	Task
	Keep           int    `json:"keep,omitempty"`
	KeepNotApplied string `json:"keep_not_applied,omitempty"`
}

// StateBackupFile is one file of a copy of Skep's own state.
type StateBackupFile struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

// StateBackupPart is a part of a copy that is missing, with why.
type StateBackupPart struct {
	Part   string `json:"part"`
	Reason string `json:"reason"`
}

// StateBackupResult is node.state_backup's result (D12): the source
// directory, the copy's path, its files, the parts missing and why, the
// copies removed by keep 14 and the older incomplete sets, a note when this
// host has no cluster, and whether the copy is incomplete.
type StateBackupResult struct {
	Source    string            `json:"source"`
	Copy      string            `json:"copy"`
	Files     []StateBackupFile `json:"files"`
	Missing   []StateBackupPart `json:"missing"`
	Removed   []string          `json:"removed"`
	NoCluster bool              `json:"no_cluster,omitempty"`
	// Incomplete says Copy is a <UTC>.incomplete set: a part is missing
	// and the set is not one of the 14 copies (the review's F3).
	Incomplete bool    `json:"incomplete,omitempty"`
	Seconds    float64 `json:"seconds"`
}
