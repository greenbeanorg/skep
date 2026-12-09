package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// D17 (step 9a-2c): replica list prints the role and the missing
// bridges; discard asks for the guest ID typed back, sends nothing on a
// mismatch or without a terminal, and takes --guest-id instead.
func TestReplicaCommands(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	out, errOut, err := skepctl(stateDir, nil, "", "replica", "list")
	if err != nil || !strings.Contains(out, leftOverID) || !strings.Contains(out, "left_over") || !strings.Contains(out, "langrishe") ||
		!strings.Contains(out, "lacks the bridges bridge7") {
		t.Fatalf("list: %v\n%s%s", err, out, errOut)
	}
	fake := s.repl
	term := &terminal{lines: []string{"not-the-id"}}
	out, _, err = skepctl(stateDir, term, "", "replica", "discard", leftOverID)
	if err == nil || !strings.Contains(err.Error(), "nothing was sent") || !strings.Contains(out, "may be its only copy") ||
		!slices.Equal(term.prompts, []string{"Type the guest ID to confirm: "}) {
		t.Fatalf("mismatch: %v\n%s", err, out)
	}
	if _, _, err := skepctl(stateDir, &terminal{}, "", "replica", "discard", leftOverID); err == nil || !strings.Contains(err.Error(), "--guest-id") {
		t.Fatalf("no terminal: %v", err)
	}
	if len(fake.taken()) != 0 {
		t.Fatal("a discard was sent")
	}
	term = &terminal{lines: []string{leftOverID}}
	if out, _, err := skepctl(stateDir, term, "", "replica", "discard", leftOverID); err != nil || !strings.Contains(out, "task task-d") {
		t.Fatalf("typed: %v\n%s", err, out)
	}
	if out, _, err := skepctl(stateDir, nil, "", "replica", "discard", leftOverID, "--guest-id", leftOverID); err != nil || !strings.Contains(out, "task task-d") {
		t.Fatalf("--guest-id: %v\n%s", err, out)
	}
	if !slices.Equal(fake.taken(), []string{leftOverID, leftOverID}) {
		t.Fatal("the discards sent")
	}
}

// D14 (step 9a-2c): show prints the age, late, the next copy or why it
// waits, the last failed run, and the full-copy note word for word.
func TestPrintSchedule(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	age, next := int64(400), now.Add(50*time.Second)
	v := models.ReplicationView{
		Setting: &models.ReplicationSetting{Target: "t-1", TargetName: "star", IntervalS: 60},
		Replica: &models.TargetReplica{State: models.ReplicaReady},
		Schedule: &models.ReplicationSchedule{AgeS: &age, Late: true, NextRunAt: &next, FailuresInARow: 2, NextMode: "full",
			LastRun: &models.ReplicationRun{TaskID: "task-f", Status: models.TaskFailed, ErrorCode: "replication_refused", Reason: "no_space"}},
	}
	var b bytes.Buffer
	printSchedule(&b, v, now)
	for _, want := range []string{"last accepted copy: 6m40s ago (late)\n", "next copy: in 50s\n",
		"last run failed: task task-f: replication_refused (no_space)\n", "failures in a row: 2\n", fullCopyNote + "\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in\n%s", want, b.String())
		}
	}
	if fullCopyNote != "the next copy will be a full copy: this node no longer holds the snapshot the replica is at (after a rollback of the guest, for one); until then the replica can hold newer data than the guest. A full copy needs room for two copies on the target." {
		t.Error("the note's text")
	}
	v.Schedule.NextRunAt, v.Schedule.Waiting, v.Schedule.NextMode = nil, "maintenance", "incremental"
	v.Schedule.LastRun.Status = models.TaskCancelled
	b.Reset()
	printSchedule(&b, v, now)
	if !strings.Contains(b.String(), "next copy: waiting (maintenance)") || strings.Contains(b.String(), "failed") || strings.Contains(b.String(), "full copy") {
		t.Errorf("waiting:\n%s", b.String())
	}
	v.RunTaskID = "task-9"
	b.Reset()
	printSchedule(&b, v, now)
	if strings.Contains(b.String(), "next copy") {
		t.Errorf("running:\n%s", b.String())
	}
}
