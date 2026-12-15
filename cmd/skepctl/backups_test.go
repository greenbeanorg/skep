package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// D21: restore needs --node and a backup ID; the commands are dispatched.
func TestBackupCommandsParse(t *testing.T) {
	var out, errOut bytes.Buffer
	e := env{stdout: &out, stderr: &errOut}
	for args, want := range map[string]string{
		"backup":          "missing backup command",
		"backup sideways": `unknown backup command "sideways"`,
		"backup restore 0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22": "--node is required",
		"backup restore x --node star":                        "is not a backup ID",
		"vm backup":                                           "missing vm backup command",
		"jail backup destroy j1":                              `unknown jail backup command "destroy"`,
	} {
		err := run(context.Background(), strings.Fields(args), e)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}
	out.Reset()
	if err := run(context.Background(), []string{"backup", "help"}, e); err != nil || !strings.Contains(out.String(), "not destroyed") {
		t.Errorf("help: %v %q", err, out.String())
	}
}

// fakeJobs is skep-api's daily backup job service in these tests.
type fakeJobs struct {
	mu   sync.Mutex
	sets []models.BackupJobSetRequest
	job  *models.BackupJobSetting
}

func (f *fakeJobs) View(_ context.Context, kind, id string) (models.BackupJobView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	started := time.Date(2026, 12, 11, 2, 0, 4, 0, time.UTC)
	next := time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)
	return models.BackupJobView{GuestID: id, Job: f.job, DailyHour: 2, Schedule: &models.BackupJobSchedule{
		LastDaily: &models.BackupRun{TaskID: "task-d", Status: models.TaskSucceeded, StartedAt: &started}, NextRunAt: &next}}, nil
}

func (f *fakeJobs) Set(ctx context.Context, kind, id string, req models.BackupJobSetRequest) (models.BackupJobView, error) {
	f.mu.Lock()
	f.sets = append(f.sets, req)
	f.job = nil
	if *req.Enabled {
		f.job = &models.BackupJobSetting{Keep: *req.Keep}
	}
	f.mu.Unlock()
	v, err := f.View(ctx, kind, id)
	v.Outcome = "applied"
	return v, err
}

func (f *fakeJobs) KeepFor(context.Context, string) (int, string) {
	return 0, "keep N is not applied: the guest has no backup job"
}

// D25 (step 9a-3c): backup job set (default keep 7, or --keep), show and
// off, through the public API; --keep out of bounds is refused before the
// server is asked.
func TestBackupJobCommands(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	if _, _, err := skepctl(stateDir, nil, `{"name":"jail1","template_id":"`+fakeTemplateID+`"}`, "jail", "create", "-f", "-"); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := skepctl(stateDir, nil, "", "jail", "backup", "job", "set", "jail1")
	if err != nil || !strings.Contains(out, "jail1 is backed up daily at 02:00 UTC, keeping its newest 7 backup files") ||
		!strings.Contains(out, "next daily backup: 2026-12-12T02:00:00Z") {
		t.Fatalf("set: %v\n%s%s", err, out, errOut)
	}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "backup", "job", "set", "jail1", "--keep", "2"); err != nil {
		t.Fatal(err)
	}
	out, _, err = skepctl(stateDir, nil, "", "jail", "backup", "job", "show", "jail1")
	if err != nil || !strings.Contains(out, "keeping its newest 2 backup files") ||
		!strings.Contains(out, "last daily backup: task task-d started 2026-12-11T02:00:04Z, succeeded") {
		t.Fatalf("show: %v\n%s", err, out)
	}
	out, _, err = skepctl(stateDir, nil, "", "jail", "backup", "job", "off", "jail1")
	if err != nil || !strings.Contains(out, "jail1 has no daily backup job") || !strings.Contains(out, "no backup file was removed") {
		t.Fatalf("off: %v\n%s", err, out)
	}
	s.jobs.mu.Lock()
	sets := s.jobs.sets
	s.jobs.mu.Unlock()
	if len(sets) != 3 || *sets[0].Keep != 7 || *sets[1].Keep != 2 || *sets[2].Enabled || sets[2].Keep != nil {
		t.Fatalf("sets %+v", sets)
	}
	for _, args := range [][]string{
		{"jail", "backup", "job", "set", "jail1", "--keep", "0"},
		{"jail", "backup", "job", "set", "jail1", "--keep", "366"},
		{"jail", "backup", "job", "pause", "jail1"},
		{"jail", "backup", "job"},
	} {
		if _, _, err := skepctl(stateDir, nil, "", args...); err == nil {
			t.Fatalf("%v: no error", args)
		}
	}
}

// D25: create --wait prints what keep N removed, what it left alone and
// what it could not remove.
func TestPrintKeep(t *testing.T) {
	var b strings.Builder
	printKeep(&b, &models.BackupKeep{Keep: 2, Removed: []models.BackupKeepRemoved{{File: "g/web-1.skepbak", BackupID: "b-1", Bytes: 10}},
		LeftAlone: 1, NotRemoved: []models.BackupKeepFailed{{File: "g/web-0.skepbak", Error: "permission denied"}}})
	want := "keep 2: removed 1 older backup file(s):\n  g/web-1.skepbak (backup b-1, 10 bytes)\n" +
		"left alone: 1 entr(ies) of the guest's subdirectory that are not its backup files as Skep names them\n" +
		"not removed: g/web-0.skepbak: permission denied\n"
	if b.String() != want {
		t.Fatalf("printed %q", b.String())
	}
	b.Reset()
	printKeep(&b, &models.BackupKeep{Keep: 7, Removed: []models.BackupKeepRemoved{}})
	if b.String() != "keep 7: nothing removed\n" {
		t.Fatalf("printed %q", b.String())
	}
}

// Step 9a-4, D2: backup job show prints the last refused daily backup as
// one line when the view has one, and --json carries it as the API does.
// A view without the field (a server of an earlier build) prints as before.
func TestPrintBackupJobLastRefusal(t *testing.T) {
	at := time.Date(2026, 12, 15, 2, 0, 0, 0, time.UTC)
	v := models.BackupJobView{GuestID: "g1", Job: &models.BackupJobSetting{Keep: 2}, DailyHour: 2,
		Schedule: &models.BackupJobSchedule{FailuresInARow: 1, LastRefusal: &models.BackupRefusal{At: at,
			Reason: "directory_unsafe", Message: "the backup directory is not safe"}}}
	var b strings.Builder
	if err := printBackupJob(&b, guest{"g1", "web1"}, v, "show", at); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "last refused: 2026-12-15T02:00:00Z directory_unsafe: the backup directory is not safe\n") {
		t.Fatalf("printed %q", b.String())
	}
	var j bytes.Buffer
	if err := output(env{stdout: &j}, true, v, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(j.String(), `"last_refusal": {`) || !strings.Contains(j.String(), `"reason": "directory_unsafe"`) {
		t.Fatalf("json %s", j.String())
	}
	var old models.BackupJobView
	if err := json.Unmarshal([]byte(`{"guest_id":"g1","job":{"keep":2},"daily_hour":2,"schedule":{"last_daily":null,"next_run_at":null,"waiting":"","waiting_message":"","failures_in_a_row":0}}`), &old); err != nil {
		t.Fatal(err)
	}
	b.Reset()
	if err := printBackupJob(&b, guest{"g1", "web1"}, old, "show", at); err != nil || strings.Contains(b.String(), "last refused") {
		t.Fatalf("an earlier server's view: %v %q", err, b.String())
	}
}
