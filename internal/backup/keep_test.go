package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/pkg/models"
)

// placeBackup writes a header-only backup file of guest named as FileName
// names it (or as name says), with the given header time and backup ID,
// and gives it the modification time mtime.
func placeBackup(t *testing.T, dir, guest, gname, name string, created time.Time, backupID string, mtime time.Time) string {
	t.Helper()
	h := testHeader(t)
	h.GuestID, h.Name, h.Created, h.BackupID, h.Snapshot = guest, gname, created, backupID, "skep-backup-"+backupID
	def, err := json.Marshal(replication.Definition{Kind: "vm", MACAddresses: []string{}, Bridges: []string{},
		VM: &models.VM{ID: guest, Name: gname, Disks: []models.VMDisk{{Slot: 0, Pool: "tank", PoolType: "zfs", SizeBytes: 1 << 24}}}})
	if err != nil {
		t.Fatal(err)
	}
	h.Definition = def
	if name == "" {
		name = FileName(gname, created, backupID)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, writeFile(t, h, []byte("root"), []byte("disk0")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return name
}

func backupID(n int) string { return fmt.Sprintf("bbbbbbbb-%04d-4222-8333-444444444444", n) }

func names(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// keepSvc is a service on a test directory, and the guest's subdirectory
// opened as a backup opens it.
func keepSvc(t *testing.T) (*Service, *Dir, string, string) {
	t.Helper()
	c, top := testChecker(t, 0)
	dir := filepath.Join(top, "bk")
	mkdirs(t, dir, 0o700)
	s := New(Options{Directory: dir, Checker: c, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	d, err := s.open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	g, err := d.GuestDir(testGuest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	return s, g, dir, filepath.Join(dir, testGuest)
}

var day = time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)

// V3 (step 9a-3c, D8), real files: keep 2 of five leaves the two newest by
// the header's time, when the names' order (the guest was renamed) and the
// modification times say otherwise.
func TestKeepByTheHeadersTime(t *testing.T) {
	s, g, _, gdir := keepSvc(t)
	var all []string
	// Header times day+0 .. day+4; names z, y, x, w, v (reverse order);
	// modification times reverse too.
	for i, gname := range []string{"zeta", "yak", "xray", "web", "vole"} {
		all = append(all, placeBackup(t, gdir, testGuest, gname, "", day.Add(time.Duration(i)*24*time.Hour), backupID(i), day.Add(-time.Duration(i)*time.Hour)))
	}
	res := s.applyKeep(g, testGuest, all[4], 2)
	if got, want := names(t, gdir), []string{all[4], all[3]}; !slices.Equal(got, sorted(want)) {
		t.Fatalf("left %v, want %v", got, want)
	}
	if len(res.Removed) != 3 || res.Removed[0].BackupID != backupID(2) || res.Removed[2].BackupID != backupID(0) ||
		res.Removed[0].File != testGuest+"/"+all[2] || res.Removed[0].Bytes == 0 || res.LeftAlone != 0 || res.Keep != 2 || res.Problem != "" {
		t.Fatalf("result %+v", res)
	}
}

func sorted(s []string) []string { s = slices.Clone(s); sort.Strings(s); return s }

// V3 (D8): the file the task has just written stays when its header's time
// is the oldest.
func TestKeepLeavesTheFileJustWritten(t *testing.T) {
	s, g, _, gdir := keepSvc(t)
	old := placeBackup(t, gdir, testGuest, "web", "", day, backupID(0), day)
	var newer []string
	for i := 1; i <= 3; i++ {
		newer = append(newer, placeBackup(t, gdir, testGuest, "web", "", day.Add(time.Duration(i)*time.Hour), backupID(i), day))
	}
	res := s.applyKeep(g, testGuest, old, 2)
	if got := names(t, gdir); !slices.Equal(got, sorted([]string{old, newer[1], newer[2]})) || len(res.Removed) != 1 || res.Removed[0].BackupID != backupID(1) {
		t.Fatalf("left %v, result %+v", got, res)
	}
}

// V3 (D8): nothing that is not a candidate is counted or removed: a file at
// the top level, another guest's subdirectory, a renamed copy, a copy whose
// name does not match its header, a file whose header is cut short, a
// symbolic link named as a backup (and its target outside), a directory
// named as a backup, a .partial.
func TestKeepLeavesWhatIsNotACandidate(t *testing.T) {
	s, g, dir, gdir := keepSvc(t)
	const other = "dddddddd-1111-4222-8333-444444444444"
	top := placeBackup(t, dir, testGuest, "web", "", day, backupID(90), day)
	odir := filepath.Join(dir, other)
	mkdirs(t, odir, 0o700)
	oth := placeBackup(t, odir, other, "db", "", day, backupID(91), day)
	renamed := placeBackup(t, gdir, testGuest, "web", "kept-copy.skepbak", day, backupID(92), day)
	misnamed := placeBackup(t, gdir, testGuest, "web", FileName("web", day.Add(-time.Hour), backupID(93)), day, backupID(93), day)
	short := FileName("web", day, backupID(94))
	full := writeFile(t, testHeader(t), []byte("root"), []byte("disk0"))
	if err := os.WriteFile(filepath.Join(gdir, short), full[:30], 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "target.skepbak")
	if err := os.WriteFile(outside, full, 0o600); err != nil {
		t.Fatal(err)
	}
	link := FileName("web", day, backupID(95))
	if err := os.Symlink(outside, filepath.Join(gdir, link)); err != nil {
		t.Fatal(err)
	}
	dirNamed := FileName("web", day, backupID(96))
	mkdirs(t, filepath.Join(gdir, dirNamed), 0o700)
	partial := FileName("web", day, backupID(97)) + PartialSuffix
	if err := os.WriteFile(filepath.Join(gdir, partial), full, 0o600); err != nil {
		t.Fatal(err)
	}
	// Two candidates, the newer written now: keep 1 removes the older.
	cand := placeBackup(t, gdir, testGuest, "web", "", day.Add(time.Hour), backupID(1), day)
	now := placeBackup(t, gdir, testGuest, "web", "", day.Add(2*time.Hour), backupID(2), day)
	before := names(t, gdir)
	res := s.applyKeep(g, testGuest, now, 1)
	want := slices.DeleteFunc(slices.Clone(before), func(n string) bool { return n == cand })
	if got := names(t, gdir); !slices.Equal(got, want) || len(res.Removed) != 1 || res.Removed[0].BackupID != backupID(1) || res.LeftAlone != 6 {
		t.Fatalf("left %v (want %v), result %+v", got, want, res)
	}
	for _, p := range []string{filepath.Join(dir, top), filepath.Join(odir, oth), filepath.Join(gdir, renamed), filepath.Join(gdir, misnamed), outside} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	if fi, err := os.Lstat(filepath.Join(gdir, link)); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link: %v %v", fi, err)
	}
}

// V3 (D8): a subdirectory that cannot be listed removes nothing, and the
// result says so.
func TestKeepCannotList(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory of mode 0000")
	}
	s, g, _, gdir := keepSvc(t)
	for i := 0; i < 3; i++ {
		placeBackup(t, gdir, testGuest, "web", "", day.Add(time.Duration(i)*time.Hour), backupID(i), day)
	}
	if err := os.Chmod(gdir, 0); err != nil {
		t.Fatal(err)
	}
	res := s.applyKeep(g, testGuest, "", 1)
	os.Chmod(gdir, 0o700)
	if len(res.Removed) != 0 || !strings.Contains(res.Problem, "nothing was removed") || len(names(t, gdir)) != 3 {
		t.Fatalf("result %+v, left %v", res, names(t, gdir))
	}
}

// V3 (D8): the remove function refuses a name that is not a backup file's
// and a path with a slash, and a directory; it removes a backup file.
func TestRemoveBackupRefusals(t *testing.T) {
	_, g, _, gdir := keepSvc(t)
	f := placeBackup(t, gdir, testGuest, "web", "", day, backupID(1), day)
	mkdirs(t, filepath.Join(gdir, FileName("web", day, backupID(2))), 0o700)
	for _, n := range []string{"kept-copy.skepbak", "../" + f, testGuest + "/" + f, f + PartialSuffix, "", "..", FileName("web", day, backupID(2))} {
		if err := g.RemoveBackup(n); err == nil {
			t.Errorf("removed %q", n)
		}
	}
	if err := g.RemoveBackup(f); err != nil || len(names(t, gdir)) != 1 {
		t.Fatalf("remove %s: %v, left %v", f, err, names(t, gdir))
	}
}

// V3 (D7, D8) through the task: without keep nothing is removed; with keep
// 1 the older files go, named in the result and in the audit entry; keep
// out of bounds is invalid.
func TestBackupWithKeep(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	for i := 0; i < 2; i++ {
		if task := r.backup("vm", vmA); task.Status != models.TaskSucceeded {
			t.Fatalf("%s %s", task.Status, task.ErrorMessage)
		}
		time.Sleep(1100 * time.Millisecond) // a new second for each name
	}
	if fs := r.files(); len(fs) != 2 {
		t.Fatalf("files without keep: %v", fs)
	}
	ctx := context.Background()
	for _, k := range []int{-1, 366} {
		if _, err := r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmA, Keep: k}); err == nil {
			t.Fatalf("keep %d accepted", k)
		}
	}
	tk, err := r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmA, Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	task := r.wait(tk.ID)
	var res models.BackupResult
	json.Unmarshal(task.Result, &res)
	if task.Status != models.TaskSucceeded || res.Keep == nil || len(res.Keep.Removed) != 2 || res.Keep.Keep != 1 {
		t.Fatalf("%s %+v", task.Status, res.Keep)
	}
	if fs := r.files(); len(fs) != 1 || fs[0] != res.File {
		t.Fatalf("files after keep 1: %v (result %s)", fs, res.File)
	}
	var details string
	r.db.QueryRow(`SELECT details FROM audit_log WHERE task_id = ? AND task_status = 'succeeded'`, task.ID).Scan(&details)
	if !strings.Contains(details, `"keep_removed"`) || !strings.Contains(details, res.Keep.Removed[1].BackupID) {
		t.Fatalf("audit details %s", details)
	}
}

// D32: one path with real-size data: keep 1 removes 364 files of a guest
// with the longest name, and the result goes through the real engine and
// its 256 KiB limit.
func TestBackupKeepRealSize(t *testing.T) {
	r := newRig(t)
	long := "v" + strings.Repeat("x", 62)
	r.addVM(vmA, long)
	gdir := filepath.Join(r.dir, vmA)
	mkdirs(t, gdir, 0o700)
	start := time.Now().UTC().Add(-400 * 24 * time.Hour).Truncate(time.Second)
	for i := 0; i < 364; i++ {
		placeBackup(t, gdir, vmA, long, "", start.Add(time.Duration(i)*time.Hour), backupID(i), start)
	}
	tk, err := r.svc.Backup(context.Background(), who, models.BackupRequest{Kind: "vm", GuestID: vmA, Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	task := r.wait(tk.ID)
	var res models.BackupResult
	if err := json.Unmarshal(task.Result, &res); err != nil || task.Status != models.TaskSucceeded || res.Keep == nil || len(res.Keep.Removed) != 364 {
		t.Fatalf("%s %s %v %d", task.Status, task.ErrorMessage, err, len(task.Result))
	}
	if fs := r.files(); len(fs) != 1 {
		t.Fatalf("%d files left", len(fs))
	}
	t.Logf("the result of a keep that removed 364 files is %d bytes", len(task.Result))
}
