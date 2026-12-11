package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The daily copy of Skep's own state (ADR 0014 step 9a-3c, D11 to D13).
// Each agent, on its own, once per UTC day at or after backup.daily_hour,
// runs the three programs' "db backup" into one directory under
// /var/db/skep/backup and copies that directory's regular files into
// <backup.directory>/skep-state/<UTC>/, keeping 14 such copies. It needs
// no cluster, no quorum and no skep-api.
//
// The agent removes only its own directories here: a <UTC> directory
// marked .skep-state beyond the newest 14, and a <UTC>.partial a crash
// left, each only when it holds nothing but regular files, each file
// unlinked relative to the directory's descriptor, never through a link.

// StateDirName is the subdirectory of the backup directory that holds the
// copies.
const StateDirName = "skep-state"

// stateMarker marks a complete copy.
const stateMarker = ".skep-state"

// ResourceState is node.state_backup's resource type, by node ID.
const ResourceState = "node"

// stateRetry is how long after a failed copy ended the next is tried.
const stateRetry = time.Hour

// stateMissingPrefix starts a failed copy's message; what follows names
// the parts.
const stateMissingPrefix = "the copy of Skep's own state is missing parts: "

const stampLayout = "20060102T150405Z"

var (
	stateNameRE    = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z$`)
	statePartialRE = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z` + regexp.QuoteMeta(PartialSuffix) + `$`)
)

// StateEngine is what the copier needs of the task engine.
type StateEngine interface {
	Submit(ctx context.Context, req tasks.Request) (tasks.Task, bool, error)
	CurrentDrain(ctx context.Context) (tasks.Drain, bool, int)
	CurrentMaintenance(ctx context.Context) tasks.Maintenance
}

// StateOptions configures the copier.
type StateOptions struct {
	Engine  StateEngine
	History replication.History
	DB      hostops.StateDB
	// Directory is backup.directory, checked by Checker; an empty one
	// means no copy at all.
	Directory string
	Checker   Checker
	// Source checks the programs' directory under SourceParent
	// (hostops.StateBackupParent on a host).
	Source       Checker
	SourceParent string
	NodeID       string
	DailyHour    int
	PeerUID      uint32
	Now          func() time.Time
	// Sleep waits d or until ctx ends; tests replace it.
	Sleep  func(ctx context.Context, d time.Duration) error
	Logger *slog.Logger
}

// StateCopier is the daily copy's task and loop.
type StateCopier struct {
	o   StateOptions
	log *slog.Logger

	mu      sync.Mutex
	problem string
}

// NewStateCopier makes the copier.
func NewStateCopier(o StateOptions) *StateCopier {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.SourceParent == "" {
		o.SourceParent = hostops.StateBackupParent
	}
	if o.Sleep == nil {
		o.Sleep = sleep
	}
	return &StateCopier{o: o, log: o.Logger}
}

// sleep waits d or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Definition is node.state_backup's task definition.
func (c *StateCopier) Definition() tasks.Definition {
	return tasks.Definition{Type: models.TaskNodeStateBackup, Timeout: 30 * time.Minute, Run: c.run}
}

// Problem is the agent's backup check's text for the copy (D13): set
// while the newest finished copy failed.
func (c *StateCopier) Problem() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.problem
}

func (c *StateCopier) setProblem(p string) {
	c.mu.Lock()
	changed := c.problem != p
	c.problem = p
	c.mu.Unlock()
	if changed && p != "" {
		c.log.Warn("backup: " + p)
	}
}

// problemOf is the check's text for a failed copy's message.
func problemOf(msg string) string {
	return "the last copy of Skep's own state failed: " + strings.TrimPrefix(msg, stateMissingPrefix)
}

// Rebuild sets Problem from the newest finished copy, at the agent's start.
func (c *StateCopier) Rebuild(ctx context.Context) error {
	if c.o.History == nil {
		return nil
	}
	list, err := c.o.History.ResourceTasks(ctx, ResourceState, c.o.NodeID, models.TaskNodeStateBackup, 16)
	if err != nil {
		return err
	}
	for _, t := range list {
		if !t.Status.Terminal() {
			continue
		}
		if t.Status == models.TaskFailed {
			c.setProblem(problemOf(t.ErrorMessage))
		} else {
			c.setProblem("")
		}
		return nil
	}
	return nil
}

// Loop looks once per interval whether a copy is due (D11).
func (c *StateCopier) Loop(ctx context.Context, interval time.Duration) {
	if c.o.Directory == "" {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		c.Pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass submits node.state_backup when one is due: a directory is named,
// the UTC hour is at or after daily_hour, none has started this UTC day
// (a failed one is tried again an hour after it ended), and the node is
// neither draining nor in maintenance.
func (c *StateCopier) Pass(ctx context.Context) {
	now := c.o.Now().UTC()
	if c.o.Directory == "" || now.Hour() < c.o.DailyHour {
		return
	}
	if _, draining, _ := c.o.Engine.CurrentDrain(ctx); draining || c.o.Engine.CurrentMaintenance(ctx).Enabled {
		return
	}
	due, err := c.due(ctx, now)
	if err != nil {
		c.log.Error("backup: could not read the copies of Skep's own state", "error", err)
		return
	}
	if !due {
		return
	}
	actor := models.TaskActor{ID: audit.ActorBackup, Name: audit.ActorBackup}
	t, _, err := c.o.Engine.Submit(ctx, tasks.Request{Type: models.TaskNodeStateBackup, ResourceType: ResourceState,
		ResourceID: c.o.NodeID, Actor: actor, PeerUID: c.o.PeerUID})
	if err != nil {
		c.log.Warn("backup: could not start the copy of Skep's own state", "error", err)
		return
	}
	c.log.Info("backup: copying Skep's own state", "task_id", t.ID)
}

func (c *StateCopier) due(ctx context.Context, now time.Time) (bool, error) {
	list, err := c.o.History.ResourceTasks(ctx, ResourceState, c.o.NodeID, models.TaskNodeStateBackup, 1)
	if err != nil || len(list) == 0 {
		return err == nil, err
	}
	t := list[0]
	y, m, d := t.CreatedAt.UTC().Date()
	ny, nm, nd := now.Date()
	switch {
	case y != ny || m != nm || d != nd:
		return true, nil
	case !t.Status.Terminal() || t.Status == models.TaskSucceeded:
		return false, nil
	case t.FinishedAt == nil:
		return false, nil
	}
	return !now.Before(t.FinishedAt.Add(stateRetry)), nil
}

// run is node.state_backup (D12).
func (c *StateCopier) run(ctx context.Context, task tasks.Task, report tasks.Reporter) (any, error) {
	res, err := c.copyState(ctx, report)
	var f *tasks.Failure
	switch {
	case err == nil:
		c.setProblem("")
		return res, nil
	case errors.As(err, &f):
		c.setProblem(problemOf(f.Message))
	case errors.Is(err, context.Canceled):
	default:
		c.setProblem(problemOf("copy (" + err.Error() + ")"))
	}
	return nil, err
}

func (c *StateCopier) copyState(ctx context.Context, report tasks.Reporter) (models.StateBackupResult, error) {
	start := c.o.Now()
	stamp := start.UTC().Format(stampLayout)
	name := "daily-" + stamp
	res := models.StateBackupResult{Source: filepath.Join(c.o.SourceParent, name),
		Files: []models.StateBackupFile{}, Missing: []models.StateBackupPart{}, Removed: []string{}}
	// 1. The backup directory.
	if c.o.Directory == "" {
		return res, failure(models.BackupRefused(models.ReasonNotConfigured, errNotConfigured.Error(), nil))
	}
	d, err := c.o.Checker.Open(c.o.Directory)
	if err != nil {
		var u *Unsafe
		if errors.As(err, &u) {
			return res, failure(models.BackupRefused(models.ReasonDirectoryUnsafe, "the backup directory is not safe: "+u.Text, nil))
		}
		return res, err
	}
	defer d.Close()
	top, err := d.stateTop()
	if err != nil {
		return res, failure(models.BackupRefused(models.ReasonDirectoryUnsafe, "the backup directory is not safe: "+err.Error(), nil))
	}
	defer top.Close()
	// 2, 3. The three programs.
	missing := func(part string, err error) {
		res.Missing = append(res.Missing, models.StateBackupPart{Part: part, Reason: describe(err)})
		c.log.Warn("backup: a part of Skep's own state was not backed up", "part", part, "error", err)
	}
	for _, part := range []string{hostops.StatePartAgent, hostops.StatePartAPI} {
		report.Progress("db backup", map[string]any{"part": part})
		if _, err := c.o.DB.DBBackup(ctx, part, name); err != nil {
			missing(part, err)
		}
	}
	switch initialised, err := c.o.DB.ClusterInitialised(ctx); {
	case err != nil:
		missing(hostops.StatePartCluster, fmt.Errorf("skep-cluster init -check: %w", err))
	case !initialised:
		res.NoCluster = true
	default:
		report.Progress("db backup", map[string]any{"part": hostops.StatePartCluster})
		if _, err := c.o.DB.DBBackup(ctx, hostops.StatePartCluster, name); err != nil {
			missing(hostops.StatePartCluster, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	// 4. A copy a crash left part way, then the copy.
	res.Removed = append(res.Removed, c.removeStale(top, func(n string) bool { return statePartialRE.MatchString(n) })...)
	report.Progress("copy", nil)
	if err := c.copyInto(top, &res, stamp); err != nil {
		var me *models.Error
		if errors.As(err, &me) {
			return res, failure(me)
		}
		missing("copy", err)
	}
	// 5. Keep the newest StateBackupKeep copies.
	res.Removed = append(res.Removed, c.pruneCopies(top)...)
	res.Seconds = c.o.Now().Sub(start).Seconds()
	if len(res.Missing) > 0 {
		parts := make([]string, 0, len(res.Missing))
		for _, m := range res.Missing {
			parts = append(parts, m.Part+" ("+m.Reason+")")
		}
		return res, &tasks.Failure{Code: tasks.CodeFailed, Message: stateMissingPrefix + strings.Join(parts, "; "),
			Details: map[string]any{"copy": res.Copy, "files": res.Files, "missing": res.Missing, "removed": res.Removed}}
	}
	c.log.Info("backup: Skep's own state copied", "copy", res.Copy, "files", len(res.Files), "no_cluster", res.NoCluster)
	return res, nil
}

// describe is a part's reason: a command's exit code and first line of
// standard error, or the error.
func describe(err error) string {
	var ce *hostops.CommandError
	if errors.As(err, &ce) {
		s := fmt.Sprintf("%s exited %d", ce.Name, ce.ExitCode)
		if ce.Stderr != "" {
			s += ": " + ce.Stderr
		}
		return s
	}
	return err.Error()
}

// copyInto copies the source directory's regular files into
// skep-state/<stamp>.partial, marks it, renames it to <stamp> and syncs.
func (c *StateCopier) copyInto(top *Dir, res *models.StateBackupResult, stamp string) error {
	src, err := c.o.Source.Open(res.Source)
	if err != nil {
		return fmt.Errorf("the programs' directory cannot be opened: %w", err)
	}
	defer src.Close()
	ents, err := src.Entries()
	if err != nil {
		return fmt.Errorf("the programs' directory cannot be listed: %w", err)
	}
	var files []Entry
	var need int64
	for _, e := range ents {
		if e.Regular {
			files = append(files, e)
			need += e.Size
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	if free, err := top.FreeBytes(); err == nil && need > free {
		return models.BackupRefused(models.ReasonNoSpace, fmt.Sprintf("the copy needs %d bytes and %s has %d free", need, top.Path(), free),
			map[string]any{"needed_bytes": need, "free_bytes": free})
	}
	partial := stamp + PartialSuffix
	if err := unix.Mkdirat(top.fd, partial, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Join(top.Path(), partial), err)
	}
	dst, err := top.Sub(partial)
	if err != nil {
		return err
	}
	defer dst.Close()
	for _, e := range files {
		n, err := copyFile(src, dst, e.Name)
		if err != nil {
			return fmt.Errorf("copy %s: %w", e.Name, err)
		}
		res.Files = append(res.Files, models.StateBackupFile{Name: e.Name, Bytes: n})
	}
	m, err := dst.Create(stateMarker)
	if err != nil {
		return err
	}
	if err := errors.Join(m.Sync(), m.Close()); err != nil {
		return err
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	if err := top.Rename(partial, stamp); err != nil {
		return err
	}
	if err := top.Sync(); err != nil {
		return err
	}
	res.Copy = filepath.Join(top.Path(), stamp)
	return nil
}

// copyFile copies one regular file, never through a link, and syncs it.
func copyFile(src, dst *Dir, name string) (int64, error) {
	in, _, err := src.OpenFile(name)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := dst.Create(name)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	return n, errors.Join(err, out.Close())
}

// stateTop opens (creating it, mode 0700) skep-state, checked as the
// directory is.
func (d *Dir) stateTop() (*Dir, error) {
	if err := unix.Mkdirat(d.fd, StateDirName, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, fmt.Errorf("create %s: %w", filepath.Join(d.path, StateDirName), err)
	}
	return d.Sub(StateDirName)
}

// pruneCopies removes the marked <UTC> copies beyond the newest
// StateBackupKeep, by name.
func (c *StateCopier) pruneCopies(top *Dir) []string {
	ents, err := top.Entries()
	if err != nil {
		c.log.Warn("backup: skep-state cannot be listed; no copy was removed", "error", err)
		return nil
	}
	var marked []string
	for _, e := range ents {
		if e.Dir && stateNameRE.MatchString(e.Name) && top.marked(e.Name) {
			marked = append(marked, e.Name)
		}
	}
	if len(marked) <= models.StateBackupKeep {
		return nil
	}
	sort.Sort(sort.Reverse(sort.StringSlice(marked)))
	old := map[string]bool{}
	for _, n := range marked[models.StateBackupKeep:] {
		old[n] = true
	}
	return c.removeStale(top, func(n string) bool { return old[n] })
}

// marked says whether skep-state/<name> holds the marker, a regular file.
func (d *Dir) marked(name string) bool {
	sub, err := d.Sub(name)
	if err != nil {
		return false
	}
	defer sub.Close()
	var st unix.Stat_t
	return unix.Fstatat(sub.fd, stateMarker, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFREG
}

// removeStale removes each directory of skep-state that pick names and
// whose name has one of the two forms, when it holds nothing but regular
// files; any other is left and logged.
func (c *StateCopier) removeStale(top *Dir, pick func(string) bool) []string {
	ents, err := top.Entries()
	if err != nil {
		c.log.Warn("backup: skep-state cannot be listed; nothing was removed", "error", err)
		return nil
	}
	var out []string
	for _, e := range ents {
		if !e.Dir || !pick(e.Name) || !(stateNameRE.MatchString(e.Name) || statePartialRE.MatchString(e.Name)) {
			continue
		}
		if err := top.removeStateDir(e.Name); err != nil {
			c.log.Warn("backup: an old copy of Skep's own state was left", "directory", filepath.Join(top.Path(), e.Name), "error", err)
			continue
		}
		out = append(out, filepath.Join(top.Path(), e.Name))
	}
	return out
}

// removeStateDir unlinks each regular file of skep-state/<name>, relative
// to its descriptor, then the directory. Anything that is not a regular
// file leaves the directory in place.
func (d *Dir) removeStateDir(name string) error {
	if !stateNameRE.MatchString(name) && !statePartialRE.MatchString(name) {
		return fmt.Errorf("refusing to remove %s: not a copy's name", name)
	}
	sub, err := d.Sub(name)
	if err != nil {
		return err
	}
	defer sub.Close()
	ents, err := sub.Entries()
	if err != nil {
		return err
	}
	for _, e := range ents {
		if !e.Regular {
			return fmt.Errorf("%s holds %s, which is not a regular file", sub.Path(), e.Name)
		}
	}
	for _, e := range ents {
		if err := plainName(e.Name); err != nil {
			return err
		}
		var st unix.Stat_t
		if err := unix.Fstatat(sub.fd, e.Name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return fmt.Errorf("%s/%s is not a regular file", sub.Path(), e.Name)
		}
		if err := unix.Unlinkat(sub.fd, e.Name, 0); err != nil {
			return err
		}
	}
	return unix.Unlinkat(d.fd, name, unix.AT_REMOVEDIR)
}
