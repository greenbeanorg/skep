// Package backupdir is the rules of a backup directory that every backup
// command shares ("skep-agent db backup", "skep-api db backup" and, since
// step 8f-1, "skep-cluster db backup"): its name and place, the rule that
// a backup is never overwritten, the .sha256 file, the marker and the
// pruning. It links no database driver, so skep-cluster can use it.
package backupdir

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// DefaultKeep is how many backups are kept (ADR 0012, answer 10).
const DefaultKeep = 3

// Marker is in every backup directory; only such directories are pruned.
const Marker = ".skep-backup"

// dirRE is a backup directory's name: <label>-<UTC timestamp>.
var dirRE = regexp.MustCompile(`^[A-Za-z0-9._+]+(-[A-Za-z0-9._+]+)*-([0-9]{8}T[0-9]{6}Z)$`)

// labelRE limits the label to characters safe in a file name.
var labelRE = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)

var unsafeLabelRE = regexp.MustCompile(`[^A-Za-z0-9._+-]`)

// Label is a backup directory's label for a build: <version>+<commit>,
// the form skep-setup upgrade uses for the build it backs up, with any
// character unsafe in a file name replaced by "_".
func Label(version, commit string) string { return CleanLabel(version + "+" + commit) }

// CleanLabel replaces every character unsafe in a file name by "_".
func CleanLabel(label string) string { return unsafeLabelRE.ReplaceAllString(label, "_") }

// Options says where a backup goes.
type Options struct {
	// Parent holds the backup directories (<data dir>/backup).
	Parent string
	// Dir is the backup directory. Empty means Parent/<Label>-<timestamp>.
	// Given, it must be directly inside Parent, so pruning sees it.
	Dir   string
	Label string
	// Keep is how many backup directories to keep, this one included.
	Keep int
	// KeepAll prunes nothing; Keep is then not used (skep-cluster db
	// backup without -keep, decision A2 of 2026-12-04).
	KeepAll bool
	Now     func() time.Time
}

// Path checks o and returns the backup directory's path. It creates
// nothing.
func (o Options) Path() (string, error) {
	if o.Keep < 1 && !o.KeepAll {
		return "", errors.New("keep must be at least 1")
	}
	dir := o.Dir
	if dir == "" {
		if !labelRE.MatchString(o.Label) {
			return "", fmt.Errorf("label %q: use letters, digits, . _ + -", o.Label)
		}
		now := o.Now
		if now == nil {
			now = time.Now
		}
		dir = filepath.Join(o.Parent, o.Label+"-"+now().UTC().Format("20060102T150405Z"))
	}
	if filepath.Dir(filepath.Clean(dir)) != filepath.Clean(o.Parent) || !dirRE.MatchString(filepath.Base(dir)) {
		return "", fmt.Errorf("backup directory %s: must be %s/<label>-<UTC timestamp>", dir, o.Parent)
	}
	return dir, nil
}

// Make creates the backup directory dir (a Path) and its parent, both 0700.
func (o Options) Make(dir string) error {
	if err := os.MkdirAll(o.Parent, 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// Free refuses a file that exists: a backup is never overwritten.
func Free(file string) error {
	if _, err := os.Lstat(file); err == nil {
		return fmt.Errorf("%s exists; a backup is never overwritten", file)
	}
	return nil
}

// WriteSum writes file's .sha256 file.
func WriteSum(file, sum string) error {
	return os.WriteFile(file+".sha256", []byte(sum+"  "+filepath.Base(file)+"\n"), 0o600)
}

// Finish writes the marker, which comes last, and prunes. A directory with
// the marker holds a finished backup, and only such directories are
// counted and pruned. One that failed half way is left for the operator,
// never pruned as if it were complete. It returns the removed directories.
func (o Options) Finish(dir string) ([]string, error) {
	if err := os.WriteFile(filepath.Join(dir, Marker), nil, 0o600); err != nil {
		return nil, err
	}
	if o.KeepAll {
		return nil, nil
	}
	return Prune(o.Parent, o.Keep)
}

// Result is what File wrote.
type Result struct {
	File   string
	SHA256 string
	Pruned []string // backup directories removed
}

// File writes content as dir/name (0600, never over an existing file) with
// its .sha256 file, then the marker, and prunes. When writing fails, what
// it wrote is removed, and the directory too if it made it. An error after
// the files are written (the marker, the pruning) comes with the result.
func File(o Options, name string, content []byte) (Result, error) {
	dir, err := o.Path()
	if err != nil {
		return Result{}, err
	}
	if filepath.Base(name) != name || name == "." || name == ".." {
		return Result{}, fmt.Errorf("backup file name %q", name)
	}
	_, serr := os.Lstat(dir)
	fresh := errors.Is(serr, fs.ErrNotExist)
	if err := o.Make(dir); err != nil {
		return Result{}, err
	}
	fail := func(err error) (Result, error) {
		if fresh {
			_ = os.Remove(dir) // only when it is empty
		}
		return Result{}, err
	}
	file := filepath.Join(dir, name)
	for _, f := range []string{file, file + ".sha256"} {
		if err := Free(f); err != nil {
			return fail(err)
		}
	}
	if err := writeNew(file, content); err != nil {
		return fail(err)
	}
	s := sha256.Sum256(content)
	sum := hex.EncodeToString(s[:])
	if err := writeNew(file+".sha256", []byte(sum+"  "+name+"\n")); err != nil {
		_ = os.Remove(file)
		return fail(err)
	}
	r := Result{File: file, SHA256: sum}
	r.Pruned, err = o.Finish(dir)
	return r, err
}

// writeNew creates file (0600, an existing one is an error), writes it and
// syncs it. A file it could not finish is removed.
func writeNew(file string, content []byte) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(file)
	}
	return err
}

// Prune removes the oldest backup directories beyond keep. Only
// directories with the marker and a backup name are counted or removed.
func Prune(parent string, keep int) ([]string, error) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil, err
	}
	type bdir struct{ name, stamp string }
	var dirs []bdir
	for _, e := range entries {
		m := dirRE.FindStringSubmatch(e.Name())
		if !e.IsDir() || m == nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(parent, e.Name(), Marker)); err != nil {
			continue
		}
		dirs = append(dirs, bdir{e.Name(), m[2]})
	}
	sort.Slice(dirs, func(a, b int) bool {
		if dirs[a].stamp != dirs[b].stamp {
			return dirs[a].stamp < dirs[b].stamp
		}
		return dirs[a].name < dirs[b].name
	})
	var pruned []string
	for len(dirs) > keep {
		p := filepath.Join(parent, dirs[0].name)
		if err := os.RemoveAll(p); err != nil {
			return pruned, err
		}
		pruned = append(pruned, p)
		dirs = dirs[1:]
	}
	return pruned, nil
}
