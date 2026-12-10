package main

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	saBackupID = "0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22"
	saGuestID  = "abababab-1111-4222-8333-444444444444"
	saCopyID   = "cdcdcdcd-1111-4222-8333-444444444444"
)

// fakeBackups is the agent's backup side for the skepctl tests: one
// backup file of the VM web1, one set-aside copy of it; the restores and
// discards it is asked for are recorded.
type fakeBackups struct {
	mu       sync.Mutex
	restores []models.AgentRestoreRequest
	discards []string
}

func (f *fakeBackups) Backups(context.Context) (models.BackupList, error) {
	at := time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC)
	return models.BackupList{Configured: true, Items: []models.BackupFile{{Path: "x.skepbak", BackupID: saBackupID, GuestID: saGuestID,
		Kind: "vm", Name: "web1", Created: &at}}}, nil
}

func (f *fakeBackups) Backup(context.Context, models.BackupRequest) (models.Task, error) {
	return models.Task{ID: "task-b", Status: models.TaskPending}, nil
}

func (f *fakeBackups) Restore(_ context.Context, req models.AgentRestoreRequest) (models.RestoreStarted, error) {
	f.mu.Lock()
	f.restores = append(f.restores, req)
	f.mu.Unlock()
	return models.RestoreStarted{Task: models.Task{ID: "task-r", Status: models.TaskPending}, GuestID: saGuestID, Kind: "vm", Name: "web1",
		Mode: req.Mode, SetAsideID: "task-r"}, nil
}

func (f *fakeBackups) SetAsides(context.Context) (models.SetAsideList, error) {
	used := int64(4096)
	return models.SetAsideList{NodeID: "n-1", Items: []models.SetAsideCopy{{ID: saCopyID, GuestID: saGuestID, GuestName: "web1", Kind: "vm",
		Reason: models.SetAsideRestore, BackupID: saBackupID, SetAsideAt: time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC), UsedBytes: &used,
		Dataset: "tank/skep/setaside/" + saGuestID + "-20261210T160000Z", GuestExists: true}},
		Unfinished: []models.SetAsideCopy{{ID: "efefefef-1111-4222-8333-444444444444", GuestID: saGuestID, GuestName: "web1"}}}, nil
}

func (f *fakeBackups) DiscardSetAside(_ context.Context, id string, req models.SetAsideDiscardRequest) (models.Task, error) {
	f.mu.Lock()
	f.discards = append(f.discards, id+" "+req.GuestID)
	f.mu.Unlock()
	return models.Task{ID: "task-d", Status: models.TaskPending}, nil
}

func (f *fakeBackups) taken() ([]models.AgentRestoreRequest, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.restores), slices.Clone(f.discards)
}

// D19: restore --over with --name or --pool is refused before anything is
// sent; it prints what happens and asks for the guest's name typed back,
// sending nothing on a mismatch or without a terminal; --guest-name
// stands for the terminal. The request goes out with mode over (the
// one-node inventory does not have the guest, so skep-api refuses it
// not_found without asking the agent).
func TestBackupRestoreOver(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	for _, args := range [][]string{
		{"backup", "restore", saBackupID, "--node", "smith", "--over", "--name", "x"},
		{"backup", "restore", saBackupID, "--node", "smith", "--over", "--pool", "tank"},
	} {
		n := s.requests.Load()
		if _, _, err := skepctl(stateDir, nil, "", args...); err == nil || !strings.Contains(err.Error(), "nothing was sent") || s.requests.Load() != n {
			t.Fatalf("%v: %v, %d requests", args, err, s.requests.Load()-n)
		}
	}
	if _, _, err := skepctl(stateDir, nil, "", "backup", "restore", saBackupID, "--node", "smith", "--guest-name", "web1"); err == nil ||
		!strings.Contains(err.Error(), "--guest-name goes with --over") {
		t.Fatalf("--guest-name alone: %v", err)
	}
	term := &terminal{lines: []string{"web2"}}
	out, _, err := skepctl(stateDir, term, "", "backup", "restore", saBackupID, "--node", "smith", "--over")
	if err == nil || !strings.Contains(err.Error(), "nothing was sent") || !strings.Contains(out, "set aside, not destroyed") ||
		!strings.Contains(out, "over the vm web1 ("+saGuestID+") on smith") || !slices.Equal(term.prompts, []string{"Type the guest's name to confirm: "}) {
		t.Fatalf("mismatch: %v\n%s", err, out)
	}
	if _, _, err := skepctl(stateDir, &terminal{}, "", "backup", "restore", saBackupID, "--node", "smith", "--over"); err == nil ||
		!strings.Contains(err.Error(), "--guest-name") {
		t.Fatalf("no terminal: %v", err)
	}
	// Typed right: sent, and skep-api answers for the guest.
	term = &terminal{lines: []string{"web1"}}
	if _, _, err := skepctl(stateDir, term, "", "backup", "restore", saBackupID, "--node", "smith", "--over"); err == nil ||
		!strings.Contains(err.Error(), "restore it as a new guest") {
		t.Fatalf("typed: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "backup", "restore", saBackupID, "--node", "smith", "--over", "--guest-name", "web1"); err == nil ||
		!strings.Contains(err.Error(), "restore it as a new guest") {
		t.Fatalf("--guest-name: %v", err)
	}
	if r, _ := s.backups.taken(); len(r) != 0 {
		t.Fatalf("the agent was asked: %+v", r)
	}
}

// D19: ha set-aside list prints the copies and the unfinished ones;
// discard asks for the guest ID typed back, sends nothing on a mismatch
// or without a terminal, and takes --guest-id instead (which the agent
// checks).
func TestSetAsideCommands(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	out, errOut, err := skepctl(stateDir, nil, "", "ha", "set-aside", "list")
	if err != nil || !strings.Contains(out, saCopyID) || !strings.Contains(out, "web1") || !strings.Contains(out, "4096") ||
		!strings.Contains(out, "unfinished: efefefef-1111-4222-8333-444444444444 of web1") {
		t.Fatalf("list: %v\n%s%s", err, out, errOut)
	}
	if _, _, err := skepctl(stateDir, nil, "", "ha", "set-aside", "discard", saCopyID); err == nil || !strings.Contains(err.Error(), "--node is required") {
		t.Fatalf("no node: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "ha", "set-aside", "discard", "x", "--node", "smith"); err == nil || !strings.Contains(err.Error(), "not a set-aside") {
		t.Fatalf("bad ID: %v", err)
	}
	term := &terminal{lines: []string{"not-the-id"}}
	out, _, err = skepctl(stateDir, term, "", "ha", "set-aside", "discard", saCopyID, "--node", "smith")
	if err == nil || !strings.Contains(err.Error(), "nothing was sent") || !slices.Equal(term.prompts, []string{"Type the guest ID to confirm: "}) ||
		!strings.Contains(out, "Its datasets and snapshots are destroyed") {
		t.Fatalf("prompt: %v %v\n%s", err, term.prompts, out)
	}
	if _, _, err := skepctl(stateDir, &terminal{}, "", "ha", "set-aside", "discard", saCopyID, "--node", "smith"); err == nil ||
		!strings.Contains(err.Error(), "--guest-id") {
		t.Fatalf("no terminal: %v", err)
	}
	term = &terminal{lines: []string{saGuestID}}
	if out, _, err := skepctl(stateDir, term, "", "ha", "set-aside", "discard", saCopyID, "--node", "smith"); err != nil ||
		!strings.Contains(out, "task task-d") {
		t.Fatalf("typed: %v\n%s", err, out)
	}
	if out, _, err := skepctl(stateDir, nil, "", "ha", "set-aside", "discard", saCopyID, "--node", "smith", "--guest-id", saGuestID); err != nil ||
		!strings.Contains(out, "task task-d") {
		t.Fatalf("--guest-id: %v\n%s", err, out)
	}
	if _, d := s.backups.taken(); !slices.Equal(d, []string{saCopyID + " " + saGuestID, saCopyID + " " + saGuestID}) {
		t.Fatalf("discards sent %v", d)
	}
	var b bytes.Buffer
	if err := printSetAsides(&b, models.SetAsideList{}); err != nil || b.String() != "no set-aside copies\n" {
		t.Fatalf("empty: %q", b.String())
	}
}
