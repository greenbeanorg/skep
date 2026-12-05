package backupdir

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func opts(parent string) Options {
	return Options{Parent: parent, Label: "0.1.0+abc", Keep: 3, Now: func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }}
}

func TestFile(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "backup")
	r, err := File(opts(parent), "x.json", []byte("content"))
	if err != nil || r.File != filepath.Join(parent, "0.1.0+abc-20261201T120000Z", "x.json") {
		t.Fatalf("%+v %v", r, err)
	}
	sum := sha256.Sum256([]byte("content"))
	line, _ := os.ReadFile(r.File + ".sha256")
	if r.SHA256 != hex.EncodeToString(sum[:]) || string(line) != r.SHA256+"  x.json\n" {
		t.Fatalf("%q %q", r.SHA256, line)
	}
	for p, mode := range map[string]os.FileMode{r.File: 0o600, r.File + ".sha256": 0o600, filepath.Dir(r.File): 0o700, parent: 0o700} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != mode {
			t.Errorf("%s: %v %v", p, st, err)
		}
	}
	// Never over an existing file, nor through a symbolic link.
	if _, err := File(opts(parent), "x.json", []byte("other")); err == nil {
		t.Fatal("overwritten")
	}
	target := filepath.Join(t.TempDir(), "target")
	os.Symlink(target, filepath.Join(filepath.Dir(r.File), "y.json"))
	if _, err := File(opts(parent), "y.json", []byte("other")); err == nil {
		t.Fatal("written through a symbolic link")
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("the link's target was made")
	}
	// Only the .sha256 file exists: refused, and nothing is left behind.
	os.WriteFile(filepath.Join(filepath.Dir(r.File), "z.json.sha256"), []byte("mine"), 0o600)
	if _, err := File(opts(parent), "z.json", []byte("other")); err == nil {
		t.Fatal("a .sha256 file was overwritten")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(r.File), "z.json")); err == nil {
		t.Fatal("half a backup was left")
	}
	if b, _ := os.ReadFile(r.File); !bytes.Equal(b, []byte("content")) {
		t.Fatal("changed")
	}
}

func TestDirRules(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "backup")
	for _, dir := range []string{"/tmp/0.1.0-20261201T120000Z", parent + "/a/0.1.0-20261201T120000Z", parent + "/../0.1.0-20261201T120000Z",
		parent, parent + "/x", "0.1.0-20261201T120000Z"} {
		o := opts(parent)
		o.Dir = dir
		if _, err := File(o, "x.json", nil); err == nil {
			t.Errorf("%s accepted", dir)
		}
	}
	o := opts(parent)
	o.Keep = 0
	if _, err := File(o, "x.json", nil); err == nil {
		t.Error("keep 0 accepted")
	}
	for _, n := range []string{"", ".", "..", "a/b", "../x"} {
		if _, err := File(opts(parent), n, nil); err == nil {
			t.Errorf("name %q accepted", n)
		}
	}
	if _, err := os.Stat(parent); err == nil {
		t.Error("a refusal made the parent directory")
	}
}

// F9: three programs write into one directory, each pruning: every
// directory kept holds all three files.
func TestThreeFilesInOneDirectoryAndPruning(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "backup")
	for i := range 5 {
		o := opts(parent)
		o.Dir = filepath.Join(parent, fmt.Sprintf("0.1.0+%d-2026120%dT120000Z", 9-i, i+1))
		for _, n := range []string{"agent.db", "api.db", "cluster-store.json"} {
			r, err := File(o, n, []byte(n))
			if err != nil {
				t.Fatal(err)
			}
			if (len(r.Pruned) == 1) != (i >= 3 && n == "agent.db") {
				t.Fatalf("round %d %s pruned %v", i, n, r.Pruned)
			}
		}
	}
	dirs, _ := os.ReadDir(parent)
	if len(dirs) != 3 || !strings.HasSuffix(dirs[2].Name(), "20261203T120000Z") {
		t.Fatalf("%v", dirs)
	}
	for _, d := range dirs {
		if files, _ := os.ReadDir(filepath.Join(parent, d.Name())); len(files) != 7 { // three, three .sha256, the marker
			t.Errorf("%s: %v", d.Name(), files)
		}
	}
}

// KeepAll prunes nothing and needs no Keep (skep-cluster db backup without
// -keep, decision A2 of 2026-12-04).
func TestKeepAllPrunesNothing(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "backup")
	for i := range 5 {
		o := opts(parent)
		o.Keep, o.KeepAll = 0, true
		o.Dir = filepath.Join(parent, fmt.Sprintf("0.1.0+x-2026120%dT120000Z", i+1))
		r, err := File(o, "cluster-store.json", []byte("x"))
		if err != nil || len(r.Pruned) != 0 {
			t.Fatalf("round %d: %v %v", i, err, r.Pruned)
		}
	}
	if dirs, _ := os.ReadDir(parent); len(dirs) != 5 {
		t.Fatalf("%v", dirs)
	}
}
