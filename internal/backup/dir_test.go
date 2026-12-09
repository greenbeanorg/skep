package backup

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// testChecker walks from a directory the test owns, with the test's user
// as the allowed owner; refuseAt makes the owner check fail on that call
// (1 is Top, 2 its first component, ...), as another owner would.
func testChecker(t *testing.T, refuseAt int) (Checker, string) {
	t.Helper()
	top := t.TempDir()
	if err := os.Chmod(top, 0o755); err != nil {
		t.Fatal(err)
	}
	me := uint32(os.Getuid())
	// The checker runs from a task and its caller at once: the count is
	// atomic.
	var n atomic.Int64
	return Checker{Top: top, Owner: func(uid uint32) bool {
		return uid == me && n.Add(1) != int64(refuseAt)
	}}, top
}

func mkdirs(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(path, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func wantUnsafe(t *testing.T, err error, text string) {
	t.Helper()
	u, ok := err.(*Unsafe)
	if !ok || !strings.Contains(u.Text, text) {
		t.Errorf("got %v, want a refusal with %q", err, text)
	}
}

// V2 (D3): each refused shape, with its text.
func TestDirCheckRefusals(t *testing.T) {
	c, top := testChecker(t, 0)
	mkdirs(t, filepath.Join(top, "var", "bk"), 0o700)
	os.Chmod(filepath.Join(top, "var"), 0o755)
	d, err := c.Open(filepath.Join(top, "var", "bk"))
	if err != nil {
		t.Fatal(err)
	}
	d.Close()

	c2, top2 := testChecker(t, 2)
	mkdirs(t, filepath.Join(top2, "var", "bk"), 0o700)
	os.Chmod(filepath.Join(top2, "var"), 0o755)
	_, err = c2.Open(filepath.Join(top2, "var", "bk"))
	wantUnsafe(t, err, filepath.Join(top2, "var")+" is owned by uid")

	os.Chmod(filepath.Join(top, "var"), 0o775)
	_, err = c.Open(filepath.Join(top, "var", "bk"))
	wantUnsafe(t, err, filepath.Join(top, "var")+" is writable by group or others (mode 0775)")
	os.Chmod(filepath.Join(top, "var"), 0o757)
	_, err = c.Open(filepath.Join(top, "var", "bk"))
	wantUnsafe(t, err, "is writable by group or others (mode 0757)")
	os.Chmod(filepath.Join(top, "var"), 0o755)

	mkdirs(t, filepath.Join(top, "real"), 0o700)
	os.Symlink(filepath.Join(top, "real"), filepath.Join(top, "var", "link"))
	_, err = c.Open(filepath.Join(top, "var", "link"))
	wantUnsafe(t, err, filepath.Join(top, "var", "link")+" is a symbolic link")
	mkdirs(t, filepath.Join(top, "real", "bk"), 0o700)
	_, err = c.Open(filepath.Join(top, "var", "link", "bk"))
	wantUnsafe(t, err, filepath.Join(top, "var", "link")+" is a symbolic link")

	os.WriteFile(filepath.Join(top, "var", "file"), nil, 0o600)
	_, err = c.Open(filepath.Join(top, "var", "file"))
	wantUnsafe(t, err, filepath.Join(top, "var", "file")+" is not a directory")
	_, err = c.Open(filepath.Join(top, "var", "none"))
	wantUnsafe(t, err, "does not exist")
	_, err = c.Open("relative/bk")
	wantUnsafe(t, err, "not an absolute, clean path")
}

// V2: a directory replaced by a symbolic link between the check and the
// write is not followed: the file lands in the directory that was checked.
func TestDirReplacedAfterCheck(t *testing.T) {
	c, top := testChecker(t, 0)
	bk := filepath.Join(top, "bk")
	mkdirs(t, bk, 0o700)
	mkdirs(t, filepath.Join(top, "elsewhere"), 0o700)
	d, err := c.Open(bk)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := os.Rename(bk, filepath.Join(top, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(top, "elsewhere"), bk); err != nil {
		t.Fatal(err)
	}
	f, err := d.Create("x.skepbak.partial")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := os.Stat(filepath.Join(top, "moved", "x.skepbak.partial")); err != nil {
		t.Errorf("the file is not in the checked directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(top, "elsewhere", "x.skepbak.partial")); err == nil {
		t.Error("the file followed the symbolic link")
	}
	// A guest subdirectory replaced by a link is refused.
	os.Symlink(filepath.Join(top, "elsewhere"), filepath.Join(top, "moved", "aaaaaaaa-1111-4222-8333-444444444444"))
	_, err = d.GuestDir("aaaaaaaa-1111-4222-8333-444444444444")
	wantUnsafe(t, err, "is a symbolic link")
}

// V4 (D4): files 0600 in a 0700 subdirectory; only the agent's own
// .partial files are removed; a rename never replaces a file.
func TestDirFiles(t *testing.T) {
	c, top := testChecker(t, 0)
	mkdirs(t, filepath.Join(top, "bk"), 0o700)
	d, err := c.Open(filepath.Join(top, "bk"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	g, err := d.GuestDir(testGuest)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	name := FileName("web", time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC), testBackup)
	if name != "web-20261209T160000Z-"+testBackup+".skepbak" {
		t.Fatalf("name %s", name)
	}
	f, err := g.Create(name + PartialSuffix)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := g.Create(name + PartialSuffix); err == nil {
		t.Error("an existing file was opened for writing")
	}
	st, _ := os.Stat(filepath.Join(top, "bk", testGuest, name+PartialSuffix))
	sd, _ := os.Stat(filepath.Join(top, "bk", testGuest))
	if st.Mode().Perm() != 0o600 || sd.Mode().Perm() != 0o700 {
		t.Errorf("modes %v %v", st.Mode(), sd.Mode())
	}
	os.WriteFile(filepath.Join(top, "bk", testGuest, "mine.skepbak"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(top, "bk", testGuest, "notes.txt.partial"), []byte("x"), 0o600)
	if err := g.RemovePartial("mine.skepbak"); err == nil {
		t.Error("a backup file was removed")
	}
	if err := g.RemovePartial("notes.txt.partial"); err == nil {
		t.Error("a file the agent did not write was removed")
	}
	if err := g.Rename(name+PartialSuffix, "mine.skepbak"); err == nil {
		t.Error("a rename replaced a file")
	}
	if err := g.Rename(name+PartialSuffix, name); err != nil {
		t.Fatal(err)
	}
	f, _ = g.Create(name + PartialSuffix)
	f.Close()
	if err := g.RemovePartial(name + PartialSuffix); err != nil {
		t.Fatal(err)
	}
	ents, _ := g.Entries()
	if len(ents) != 3 {
		t.Errorf("entries %+v", ents)
	}
	if n, err := d.FreeBytes(); err != nil || n <= 0 {
		t.Errorf("free %d %v", n, err)
	}
}
