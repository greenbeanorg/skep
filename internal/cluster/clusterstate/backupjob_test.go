package clusterstate

import (
	"bytes"
	"strings"
	"testing"
)

func backupJob(t *testing.T, op, origin, guest string, enabled bool, keep int64) []byte {
	return writtenBy(t, TypeGuestBackupJob, op, origin, GuestBackupJob{GuestID: guest, Enabled: enabled, Keep: keep})
}

// V1 (step 9a-3c, D1): guest.backup_job's apply rule, each refusal, an
// equal value unchanged, off removing the job.
func TestGuestBackupJobRules(t *testing.T) {
	m, _ := levelTwoCluster(t)
	const other = "99999999-9999-4999-8999-999999999999"
	for _, c := range []struct {
		name string
		raw  []byte
		code string
	}{
		{"not the owner", backupJob(t, "b0", nodeB, guest1, true, 7), CodeNotOwner},
		{"no such guest", backupJob(t, "b1", nodeA, other, true, 7), CodeInvalid},
		{"keep 0 enabled", backupJob(t, "b2", nodeA, guest1, true, 0), CodeInvalid},
		{"keep 366 enabled", backupJob(t, "b3", nodeA, guest1, true, 366), CodeInvalid},
		{"keep 5 off", backupJob(t, "b4", nodeA, guest1, false, 5), CodeInvalid},
	} {
		wantRefused(t, m.Apply(20, c.raw), c.code)
		if _, ok := m.GuestSettings(guest1); ok {
			t.Fatalf("%s: a job was stored", c.name)
		}
	}
	wantApplied(t, m.Apply(21, backupJob(t, "b5", nodeA, guest1, true, 7)), false)
	if g := settingsOf(m, guest1); g.BackupJob == nil || g.BackupJob.Keep != 7 || g.Replication != nil {
		t.Fatalf("after the job: %+v", g)
	}
	wantApplied(t, m.Apply(22, backupJob(t, "b6", nodeA, guest1, true, 7)), true)
	wantApplied(t, m.Apply(23, backupJob(t, "b7", nodeA, guest1, true, 365)), false)
	wantApplied(t, m.Apply(24, backupJob(t, "b8", nodeA, guest1, true, 1)), false)
	wantApplied(t, m.Apply(25, backupJob(t, "b9", nodeA, guest1, false, 0)), false)
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatalf("off left settings: %+v", settingsOf(m, guest1))
	}
	wantApplied(t, m.Apply(26, backupJob(t, "b10", nodeA, guest1, false, 0)), true)
}

// V1 (D3): below level 2 the type is refused by MayWrite and at apply.
func TestGuestBackupJobBeforeTheRaise(t *testing.T) {
	m := threeMembers(t)
	m.Apply(11, add(t, "g1", guest1, KindContainer, "web1", nodeA))
	if m.MayWrite(TypeGuestBackupJob, 1) || !strings.Contains(m.WriteRefusal(TypeGuestBackupJob, 1).Error(),
		"feature level 1 does not allow guest.backup_job version 1; raise it first") {
		t.Fatal("guest.backup_job allowed at level 1")
	}
	wantRefused(t, m.Apply(12, backupJob(t, "b1", nodeA, guest1, true, 7)), CodeInvalid)
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatal("a job was stored at level 1")
	}
	if Levels[1][TypeGuestBackupJob] != 1 || Supported[TypeGuestBackupJob] != 1 {
		t.Fatal("guest.backup_job is not level 2's version 1")
	}
	if _, ok := Levels[0][TypeGuestBackupJob]; ok {
		t.Fatal("level 1 holds guest.backup_job")
	}
}

// V1 (D2): the job and the replication setting each keep the other; the
// settings index moves on a job's change and not on an unchanged one; the
// HA view carries the job.
func TestBackupJobBesideReplication(t *testing.T) {
	m, _ := levelTwoCluster(t)
	wantApplied(t, m.Apply(20, backupJob(t, "b1", nodeA, guest1, true, 7)), false)
	if v := m.HA(nodeA); v.Index != 20 || len(v.Guests) != 1 || v.Guests[0].Settings.BackupJob == nil || v.Guests[0].Settings.BackupJob.Keep != 7 {
		t.Fatalf("the HA view after the job: %+v", v)
	}
	wantApplied(t, m.Apply(21, replication(t, "r1", nodeA, guest1, nodeB, 300)), false)
	wantApplied(t, m.Apply(22, replicaReady(t, "rr1", nodeB, guest1, true, "s1")), false)
	g := settingsOf(m, guest1)
	if g.BackupJob == nil || g.BackupJob.Keep != 7 || g.Replication == nil || len(g.ReplicaReady) != 1 {
		t.Fatalf("the job did not survive the replication entries: %+v", g)
	}
	wantApplied(t, m.Apply(23, backupJob(t, "b2", nodeA, guest1, true, 3)), false)
	g = settingsOf(m, guest1)
	if g.BackupJob.Keep != 3 || g.Replication == nil || len(g.ReplicaReady) != 1 {
		t.Fatalf("the replication setting did not survive the job: %+v", g)
	}
	if m.HA(nodeA).Index != 23 {
		t.Fatalf("index after the job's change: %d", m.HA(nodeA).Index)
	}
	wantApplied(t, m.Apply(24, backupJob(t, "b3", nodeA, guest1, true, 3)), true)
	if m.HA(nodeA).Index != 23 {
		t.Fatal("an unchanged job moved the index")
	}
	// Replication off keeps the job.
	wantApplied(t, m.Apply(25, replication(t, "r2", nodeA, guest1, "", 0)), false)
	if g := settingsOf(m, guest1); g.BackupJob == nil || g.Replication != nil {
		t.Fatalf("replication off: %+v", g)
	}
}

// V1 (D2): a snapshot with a job is restored to an equal state, byte for
// byte; the job is in format 10's guest_settings.
func TestBackupJobInTheSnapshot(t *testing.T) {
	m, _ := levelTwoCluster(t)
	wantApplied(t, m.Apply(20, backupJob(t, "b1", nodeA, guest1, true, 14)), false)
	wantApplied(t, m.Apply(21, replication(t, "r1", nodeB, guest2, nodeA, 300)), false)
	snap := mustSnapshot(t, m)
	if !bytes.Contains(snap, []byte(`{"guest_id":"`+guest1+`","backup_job":{"keep":14}}`)) || !bytes.HasPrefix(snap, []byte(`{"format":10,`)) {
		t.Fatalf("snapshot: %s", snap)
	}
	n := New()
	if err := n.Restore(bytes.NewReader(snap)); err != nil {
		t.Fatal(err)
	}
	if back := mustSnapshot(t, n); !bytes.Equal(back, snap) {
		t.Fatalf("read back:\n%s\n%s", back, snap)
	}
	if g := settingsOf(n, guest1); g.BackupJob == nil || g.BackupJob.Keep != 14 {
		t.Fatalf("restored job: %+v", g)
	}
}

// V1 (D2): a guest's delete and its owner's removal with the guests
// forgotten take the job with them; the removal of a member that owns
// neither guest leaves both jobs (a removed member does not clear a job).
func TestBackupJobFollowsTheGuest(t *testing.T) {
	m, _ := levelTwoCluster(t)
	wantApplied(t, m.Apply(20, promotedEntry(t, "prc", nodeC)), false)
	wantApplied(t, m.Apply(21, backupJob(t, "b1", nodeA, guest1, true, 7)), false)
	wantApplied(t, m.Apply(22, backupJob(t, "b2", nodeB, guest2, true, 2)), false)
	wantApplied(t, m.Apply(23, replication(t, "r1", nodeA, guest1, nodeC, 300)), false)
	wantApplied(t, m.Apply(24, removingEntry(t, "rmc", nodeC)), false)
	wantApplied(t, m.Apply(25, removedEntry(t, "rdc", nodeC)), false)
	if g := settingsOf(m, guest1); g.BackupJob == nil || g.BackupJob.Keep != 7 || g.Replication != nil {
		t.Fatalf("guest1 after its target's removal: %+v", g)
	}
	if g := settingsOf(m, guest2); g.BackupJob == nil || g.BackupJob.Keep != 2 {
		t.Fatalf("guest2 after another member's removal: %+v", g)
	}
	wantApplied(t, m.Apply(26, encode(t, TypeGuestRemove, "rm1", GuestRemove{ID: guest1, Owner: nodeA})), false)
	if _, ok := m.GuestSettings(guest1); ok {
		t.Fatal("guest1's job survived its delete")
	}
	wantApplied(t, m.Apply(27, removingV2(t, "rmb", nodeB, 1, 0)), false)
	wantApplied(t, m.Apply(28, removedEntry(t, "rdb", nodeB)), false)
	if _, ok := m.GuestSettings(guest2); ok {
		t.Fatal("guest2's job survived its owner's removal")
	}
}

// V1 (D3, B19): a build whose level 2 does not know guest.backup_job stops
// its state machine at the entry, never skips it.
func TestOlderBuildStopsAtTheJob(t *testing.T) {
	m, _ := levelTwoCluster(t)
	old := New()
	before := withTypes(Levels[0], map[string]int{TypeGuestReplication: 1, TypeGuestReplicaReady: 1})
	old.levels = []map[string]int{Levels[0], before}
	if err := old.Restore(bytes.NewReader(mustSnapshot(t, m))); err != nil {
		t.Fatal(err)
	}
	r := old.Apply(20, backupJob(t, "b1", nodeA, guest1, true, 7))
	if v := old.View(); r.Err == nil || v.Stalled == nil || !strings.Contains(v.Stalled.Reason, `entry type "guest.backup_job" is unknown to this build`) {
		t.Fatalf("an older build applied the job: %+v %+v", r, v.Stalled)
	}
}
