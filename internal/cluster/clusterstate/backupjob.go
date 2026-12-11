package clusterstate

// guest.backup_job (ADR 0014 B9; step 9a-3c, D1 to D3): a guest's daily
// backup job with keep N, a feature level 2 entry written by the guest's
// owner. It follows the guest: a guest that leaves the inventory takes it
// with it (forgetSettings), and the removal of a member that is not its
// owner leaves it (forgetTarget does not touch it).

// TypeGuestBackupJob sets or clears a guest's daily backup job.
const TypeGuestBackupJob = "guest.backup_job"

// The bounds of a job's keep N (D1).
const (
	MinBackupKeep = 1
	MaxBackupKeep = 365
)

// GuestBackupJob is the data of guest.backup_job, version 1. Enabled
// false turns the job off; then Keep is 0.
type GuestBackupJob struct {
	GuestID string `json:"guest_id"`
	Enabled bool   `json:"enabled"`
	Keep    int64  `json:"keep"`
}

// BackupJob is a guest's daily backup job: how many of its backup files
// keep N leaves.
type BackupJob struct {
	Keep int64 `json:"keep"`
}

// applyBackupJob applies guest.backup_job version 1 (D1): refused unless
// the guest exists and the entry's origin is its owner; enabled needs keep
// 1 to 365, off needs keep 0 and removes the job. An equal value is
// unchanged. Nothing else in the state changes.
func (s *state) applyBackupJob(e Entry) (change, error) {
	var d GuestBackupJob
	if err := decodeOrStall(e, &d); err != nil {
		return change{}, err
	}
	g, ok := s.guests[d.GuestID]
	if !ok {
		return change{}, refuse(CodeInvalid, "guest %s does not exist", d.GuestID)
	}
	if g.Owner != e.Origin {
		return change{}, refuse(CodeNotOwner, "the guest %s belongs to node %s, not to the writer %s", d.GuestID, s.holderName(g.Owner), e.Origin)
	}
	var next *BackupJob
	switch {
	case d.Enabled && (d.Keep < MinBackupKeep || d.Keep > MaxBackupKeep):
		return change{}, refuse(CodeInvalid, "a daily backup job keeps %d to %d backups, not %d", MinBackupKeep, MaxBackupKeep, d.Keep)
	case !d.Enabled && d.Keep != 0:
		return change{}, refuse(CodeInvalid, "turning a daily backup job off takes no keep")
	case d.Enabled:
		next = &BackupJob{Keep: d.Keep}
	}
	cur := s.settings[d.GuestID]
	if equalBackupJob(cur.BackupJob, next) {
		return change{unchanged: true}, nil
	}
	out := GuestSettings{GuestID: d.GuestID, Replication: cur.Replication, ReplicaReady: cur.ReplicaReady, BackupJob: next}
	s.setSettings(out)
	return change{}, nil
}

func equalBackupJob(a, b *BackupJob) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
