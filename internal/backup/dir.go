package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/greenbeanorg/skep/internal/hostops"
)

// The backup directory (B12.2, D3, D4). Every file operation is relative
// to a descriptor of the directory, opened component by component with
// O_DIRECTORY|O_NOFOLLOW, so a component replaced by a symbolic link after
// the check is never followed.

// Checker checks a backup directory. Top is where the walk starts (/ on a
// host; a test's own directory in tests), and Owner says which owner is
// allowed (root on a host).
type Checker struct {
	Top   string
	Owner func(uid uint32) bool
}

// HostChecker is the host's: from /, owned by root.
var HostChecker = Checker{Top: "/", Owner: func(uid uint32) bool { return uid == 0 }}

// Unsafe is a directory that failed the check: the plain text of what
// failed.
type Unsafe struct{ Text string }

func (e *Unsafe) Error() string { return e.Text }

func unsafe(format string, args ...any) error { return &Unsafe{Text: fmt.Sprintf(format, args...)} }

// Dir is a checked backup directory, held open.
type Dir struct {
	path string
	fd   int
	c    Checker
}

const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// Open checks the directory and every parent up to Top (D3): owned by the
// allowed owner, not writable by group or others, a directory, not a
// symbolic link. It returns the directory held open.
func (c Checker) Open(path string) (*Dir, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, unsafe("the backup directory %s is not an absolute, clean path", path)
	}
	rel, err := filepath.Rel(c.Top, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, unsafe("the backup directory %s is not under %s", path, c.Top)
	}
	fd, err := unix.Open(c.Top, dirFlags, 0)
	if err != nil {
		return nil, unsafe("%s cannot be opened: %v", c.Top, err)
	}
	if err := c.checkFD(fd, c.Top); err != nil {
		unix.Close(fd)
		return nil, err
	}
	at := c.Top
	if rel != "." {
		for _, comp := range strings.Split(rel, "/") {
			at = filepath.Join(at, comp)
			next, err := c.openChild(fd, comp, at)
			unix.Close(fd)
			if err != nil {
				return nil, err
			}
			fd = next
		}
	}
	return &Dir{path: path, fd: fd, c: c}, nil
}

// openChild opens a directory below fd, saying plainly why it cannot.
func (c Checker) openChild(fd int, name, path string) (int, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return -1, unsafe("%s does not exist", path)
		}
		return -1, unsafe("%s cannot be read: %v", path, err)
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFLNK:
		return -1, unsafe("%s is a symbolic link", path)
	case unix.S_IFDIR:
	default:
		return -1, unsafe("%s is not a directory", path)
	}
	next, err := unix.Openat(fd, name, dirFlags, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EMLINK) {
			return -1, unsafe("%s is a symbolic link", path)
		}
		if errors.Is(err, unix.ENOTDIR) {
			return -1, unsafe("%s is not a directory", path)
		}
		return -1, unsafe("%s cannot be opened: %v", path, err)
	}
	if err := c.checkFD(next, path); err != nil {
		unix.Close(next)
		return -1, err
	}
	return next, nil
}

// checkFD checks an open directory's owner and mode.
func (c Checker) checkFD(fd int, path string) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return unsafe("%s cannot be read: %v", path, err)
	}
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFDIR:
		return unsafe("%s is not a directory", path)
	case !c.Owner(st.Uid):
		return unsafe("%s is owned by uid %d, not root", path, st.Uid)
	case st.Mode&0o022 != 0:
		return unsafe("%s is writable by group or others (mode %04o)", path, st.Mode&0o7777)
	}
	return nil
}

// Close closes the directory.
func (d *Dir) Close() error { return unix.Close(d.fd) }

// Path is the directory's path.
func (d *Dir) Path() string { return d.path }

// FreeBytes is the space free to the agent in the directory's file system.
func (d *Dir) FreeBytes() (int64, error) {
	var st unix.Statfs_t
	if err := unix.Fstatfs(d.fd, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

// GuestDir opens (creating it, mode 0700) the guest's subdirectory,
// checked as the directory is.
func (d *Dir) GuestDir(guestID string) (*Dir, error) {
	if !hostops.ValidID(guestID) {
		return nil, errors.New("backup: invalid guest ID")
	}
	if err := unix.Mkdirat(d.fd, guestID, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, fmt.Errorf("backup: create %s: %w", filepath.Join(d.path, guestID), err)
	}
	path := filepath.Join(d.path, guestID)
	fd, err := d.c.openChild(d.fd, guestID, path)
	if err != nil {
		return nil, err
	}
	return &Dir{path: path, fd: fd, c: d.c}, nil
}

// Create creates a new file, mode 0600, that must not exist.
func (d *Dir) Create(name string) (*os.File, error) {
	if err := plainName(name); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(d.fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("backup: create %s: %w", filepath.Join(d.path, name), err)
	}
	return os.NewFile(uintptr(fd), filepath.Join(d.path, name)), nil
}

// Rename renames a file within the directory; the new name must be free.
func (d *Dir) Rename(from, to string) error {
	if err := plainName(from); err != nil {
		return err
	}
	if err := plainName(to); err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, to, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return fmt.Errorf("backup: %s exists", filepath.Join(d.path, to))
	}
	return unix.Renameat(d.fd, from, d.fd, to)
}

// Sync makes the directory's entries durable.
func (d *Dir) Sync() error { return unix.Fsync(d.fd) }

// RemovePartial removes one of the agent's own .partial files: a regular
// file whose name is a backup file's with PartialSuffix (D4).
func (d *Dir) RemovePartial(name string) error {
	if !partialRE.MatchString(name) {
		return fmt.Errorf("backup: refusing to remove %s: not a .partial file", name)
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("backup: refusing to remove %s: not a regular file", name)
	}
	if err := unix.Unlinkat(d.fd, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

// RemoveBackup removes one backup file keep N chose (step 9a-3c, D8),
// made as RemovePartial is: the name must be a backup file's, the entry is
// stat'ed without following a link and must be a regular file, and it is
// unlinked relative to the directory's descriptor. A file already gone is
// success.
func (d *Dir) RemoveBackup(name string) error {
	if err := plainName(name); err != nil {
		return err
	}
	if !fileRE.MatchString(name) {
		return fmt.Errorf("backup: refusing to remove %s: not a backup file's name", name)
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("backup: refusing to remove %s: not a regular file", name)
	}
	if err := unix.Unlinkat(d.fd, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

// Entry is one entry of the directory.
type Entry struct {
	Name     string
	Dir      bool
	Regular  bool
	Size     int64
	Modified time.Time
}

// Entries lists the directory, each entry stat'ed without following a
// link.
func (d *Dir) Entries() ([]Entry, error) {
	fd, err := unix.Openat(d.fd, ".", dirFlags, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), d.path)
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, n := range names {
		var st unix.Stat_t
		if err := unix.Fstatat(d.fd, n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			continue
		}
		out = append(out, Entry{Name: n, Dir: st.Mode&unix.S_IFMT == unix.S_IFDIR, Regular: st.Mode&unix.S_IFMT == unix.S_IFREG,
			Size: st.Size, Modified: time.Unix(st.Mtim.Unix()).UTC()})
	}
	return out, nil
}

// Sub opens a subdirectory for reading, checked as the directory is.
func (d *Dir) Sub(name string) (*Dir, error) {
	if err := plainName(name); err != nil {
		return nil, err
	}
	path := filepath.Join(d.path, name)
	fd, err := d.c.openChild(d.fd, name, path)
	if err != nil {
		return nil, err
	}
	return &Dir{path: path, fd: fd, c: d.c}, nil
}

// OpenFile opens a file for reading: O_NOFOLLOW|O_NONBLOCK, and it must be
// a regular file (D12, D15).
func (d *Dir) OpenFile(name string) (*os.File, int64, error) {
	if err := plainName(name); err != nil {
		return nil, 0, err
	}
	fd, err := unix.Openat(d.fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, 0, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		unix.Close(fd)
		return nil, 0, fmt.Errorf("backup: %s is not a regular file", filepath.Join(d.path, name))
	}
	return os.NewFile(uintptr(fd), filepath.Join(d.path, name)), st.Size, nil
}

func plainName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return fmt.Errorf("backup: %q is not a plain file name", name)
	}
	return nil
}

var partialRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*-[0-9]{8}T[0-9]{6}Z-[0-9a-f-]{36}` + regexp.QuoteMeta(FileSuffix+PartialSuffix) + `$`)

// fileRE is a backup file's name as FileName makes it.
var fileRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*-[0-9]{8}T[0-9]{6}Z-[0-9a-f-]{36}` + regexp.QuoteMeta(FileSuffix) + `$`)

// FileName is D6's name: <guest-name>-<UTC time>-<backup-id>.skepbak.
func FileName(name string, at time.Time, backupID string) string {
	return name + "-" + at.UTC().Format("20060102T150405Z") + "-" + backupID + FileSuffix
}
