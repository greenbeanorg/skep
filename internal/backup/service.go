package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Resources and limits (D11).
const (
	// ResourceBackup is guest.backup's resource, by guest: a start or a
	// stop of the guest is never held up by a backup.
	ResourceBackup = "backup"
	// ResourceRestore is guest.restore's, by the new guest's ID.
	ResourceRestore = "restore"
	MaxBackups      = 2
	MaxRestores     = 1
	// CheckEvery is the directory check's period in the background (D3).
	CheckEvery = 10 * time.Minute
	// SettleEvery is how often the pending set-aside rows are settled
	// again (review fix F1).
	SettleEvery    = time.Minute
	endTimeout     = 2 * time.Minute
	cleanupTimeout = 2 * time.Minute
)

// VMRows and ContainerRows are the guest stores a restore writes
// (database.VMStore, database.ContainerStore).
type VMRows interface {
	InsertTx(ctx context.Context, tx *sql.Tx, vm models.VM, datasetRoot string) error
	ReplaceTx(ctx context.Context, tx *sql.Tx, vm models.VM, datasetRoot string) error
	SetProvisioned(ctx context.Context, id string, at time.Time) error
	Delete(ctx context.Context, id string) error
}

// ContainerRows is the container store a restore writes.
type ContainerRows interface {
	InsertTx(ctx context.Context, tx *sql.Tx, nodeID string, c models.Container) error
	ReplaceTx(ctx context.Context, tx *sql.Tx, nodeID string, c models.Container) error
	SetProvisioned(ctx context.Context, id string, at time.Time) error
	Delete(ctx context.Context, id string) error
}

// Options configures the service.
type Options struct {
	Engine     *tasks.Engine
	Ops        hostops.Ops
	Guests     replication.Guests
	VMs        VMRows
	Containers ContainerRows
	// NewContainerID is an ID whose interface prefix is free
	// (containers.Service.NewContainerID).
	NewContainerID func(ctx context.Context) (string, error)
	NodeID         string
	NodeName       string
	// Directory is backup.directory; empty refuses every backup and
	// restore (D2).
	Directory string
	// Bridges is network.bridges, for missing_bridges.
	Bridges []string
	// StateProblem is the daily copy of Skep's own state's text for the
	// backup check (step 9a-3c, D13), "" while the last copy succeeded.
	StateProblem func() string
	// DailyHour is backup.daily_hour, reported by the status read (step
	// 9a-3c, D9).
	DailyHour int
	// Checker checks the directory; the zero value is HostChecker.
	Checker Checker
	// Restore over the original (amendment 6). SetAsides is the set_aside
	// table; Snapshots the guests' snapshot rows; Guard the agent's guard
	// of a guest (it ends and keeps off its replication and backups, as
	// for a delete); Active says whether a guest runs; History reads a
	// guest's guest.replicate tasks. Without SetAsides or Guard a restore
	// over is refused.
	SetAsides SetAsideRows
	Snapshots SnapshotRows
	// HAOn refuses a restore over the original while HA is on for the guest
	// (ADR 0014 amendment 13). Without it a restore over is refused.
	HAOn    func(ctx context.Context, guestID, what string) error
	Guard   func(ctx context.Context, guestID string, actor models.TaskActor) (release func(), err error)
	Active  func(ctx context.Context, kind, id string) (running bool, state string, err error)
	History replication.History
	// SettleEvery is how often CheckLoop settles the pending set-aside
	// rows (review fix F1); zero is SettleEvery.
	SettleEvery time.Duration
	Now         func() time.Time
	Logger      *slog.Logger
}

// Caller is who asked, for the task and the audit log.
type Caller = replication.Caller

// Service is guest backups on one agent.
type Service struct {
	o   Options
	log *slog.Logger

	mu sync.Mutex
	// backups and restores are the submitted tasks, until they finish:
	// backups by guest ID, restores by the new guest's ID.
	backups, restores map[string]string
	// sessions are the running tasks by guest ID; exclusive counts the
	// delete, rollback and disk change of a guest in progress (D11).
	sessions  map[string]*session
	exclusive map[string]int
	// settling marks the guests whose pending set-aside row a pass is
	// settling; logged keeps each pending row's last logged outcome.
	settling map[string]bool
	logged   map[string]string
	last     models.DirectoryCheck
}

type session struct {
	taskID   string
	finished chan struct{}
}

// New returns the service.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Checker.Owner == nil {
		o.Checker = HostChecker
	}
	return &Service{o: o, log: o.Logger, backups: map[string]string{}, restores: map[string]string{},
		sessions: map[string]*session{}, exclusive: map[string]int{}, settling: map[string]bool{}, logged: map[string]string{},
		last: models.DirectoryCheck{Directory: o.Directory, OK: o.Directory == ""}}
}

// Definitions are the two task types.
func (s *Service) Definitions() []tasks.Definition {
	return []tasks.Definition{
		{Type: models.TaskGuestBackup, Cancellable: true, Timeout: 24 * time.Hour, Validate: validateBackup, Run: s.runBackup},
		{Type: models.TaskGuestRestore, Cancellable: true, Timeout: 24 * time.Hour, Validate: validateRestore, Run: s.runRestore},
		{Type: models.TaskSetAsideDiscard, Timeout: time.Hour, Validate: validateDiscard, Run: s.runDiscard},
	}
}

var refuseBackup = replication.Refusals{Verb: "backed up", Err: models.BackupRefused}

func checkBackup(p models.BackupRequest) error {
	if p.Kind != hostops.OwnerVM && p.Kind != hostops.OwnerContainer {
		return errors.New("kind must be vm or container")
	}
	if !hostops.ValidID(p.GuestID) {
		return errors.New("invalid guest ID")
	}
	if p.Keep != 0 && (p.Keep < models.MinBackupKeep || p.Keep > models.MaxBackupKeep) {
		return fmt.Errorf("keep must be from %d to %d, or absent", models.MinBackupKeep, models.MaxBackupKeep)
	}
	return nil
}

func validateBackup(raw json.RawMessage) error {
	var p models.BackupRequest
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	return checkBackup(p)
}

// Check runs the directory check and keeps its outcome (D3).
func (s *Service) Check() {
	if d, err := s.open(); err == nil {
		d.Close()
	}
}

// CheckLoop runs the directory check every CheckEvery (when a directory
// is configured) and settles the pending set-aside rows every SettleEvery
// (review fix F1), until ctx ends.
func (s *Service) CheckLoop(ctx context.Context) {
	every := s.o.SettleEvery
	if every <= 0 {
		every = SettleEvery
	}
	settle := time.NewTicker(every)
	defer settle.Stop()
	var check <-chan time.Time
	if s.o.Directory != "" {
		t := time.NewTicker(CheckEvery)
		defer t.Stop()
		check = t.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-check:
			s.Check()
		case <-settle.C:
			s.SweepSetAside(ctx)
		}
	}
}

// LastCheck is the outcome of the directory's last check.
func (s *Service) LastCheck() models.DirectoryCheck {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// Probe is the health check backup (D19): it reads the last outcome
// only, never the file system.
func (s *Service) Probe(context.Context) string {
	var out []string
	if c := s.LastCheck(); c.Directory != "" && !c.OK && c.At != nil {
		out = append(out, "the backup directory "+c.Directory+" is not safe: "+c.Problem)
	}
	// The last copy of Skep's own state (step 9a-3c, D13): memory only.
	if s.o.StateProblem != nil {
		if p := s.o.StateProblem(); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "; ")
}

// errNotConfigured is the refusal of a node with no directory.
var errNotConfigured = errors.New("this node has no backup directory: set backup.directory in agent.json and restart skep_agent")

// open checks the directory, records the outcome, and returns it held
// open.
func (s *Service) open() (*Dir, error) {
	if s.o.Directory == "" {
		return nil, errNotConfigured
	}
	d, err := s.o.Checker.Open(s.o.Directory)
	at := s.o.Now().UTC()
	c := models.DirectoryCheck{Directory: s.o.Directory, OK: err == nil, At: &at}
	if err != nil {
		c.Problem = err.Error()
	}
	s.mu.Lock()
	changed := s.last.OK != c.OK || s.last.Problem != c.Problem
	s.last = c
	s.mu.Unlock()
	switch {
	case err != nil && changed:
		s.log.Error("the backup directory is not safe; backups and restores are refused", "directory", s.o.Directory, "problem", c.Problem)
	case err == nil && changed:
		s.log.Info("the backup directory passed its check", "directory", s.o.Directory)
	}
	return d, err
}

// dirRefusal turns a failed open into the refusal of a backup or a
// restore.
func dirRefusal(err error, refuse func(reason, message string, details map[string]any) *models.Error) error {
	var u *Unsafe
	switch {
	case errors.Is(err, errNotConfigured):
		return refuse(models.ReasonNotConfigured, err.Error(), nil)
	case errors.As(err, &u):
		return refuse(models.ReasonDirectoryUnsafe, "the backup directory is not safe: "+u.Text, nil)
	}
	return err
}

// EndBackup ends a running backup or restore of the guest as a cancel and
// keeps any backup of it from starting until release is called: a delete,
// a rollback or a disk change calls it first (D11).
func (s *Service) EndBackup(ctx context.Context, guestID string, actor models.TaskActor) (release func(), err error) {
	s.mu.Lock()
	s.exclusive[guestID]++
	sess := s.sessions[guestID]
	s.mu.Unlock()
	release = func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.exclusive[guestID]--; s.exclusive[guestID] <= 0 {
			delete(s.exclusive, guestID)
		}
	}
	if sess == nil {
		return release, nil
	}
	s.log.Info("ending a backup first", "guest_id", guestID, "task_id", sess.taskID)
	if _, err := s.o.Engine.Cancel(ctx, sess.taskID, tasks.CancelRequest{Actor: actor}); err != nil && !errors.Is(err, models.ErrNotFound) {
		var me *models.Error
		if !errors.As(err, &me) || me.Code != models.CodeNotCancellable {
			release()
			return nil, err
		}
	}
	select {
	case <-sess.finished:
		return release, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	case <-time.After(endTimeout):
		release()
		return nil, errors.New("backup: the running backup did not end")
	}
}

// register records a running task of the guest; a guest being deleted,
// rolled back or changed is refused busy.
func (s *Service) register(guestID, taskID string, refuse func(string, string, map[string]any) *models.Error) (*session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exclusive[guestID] > 0 {
		return nil, refuse(models.ReasonBusy, "the guest is being deleted, rolled back or changed; try again when that has finished", nil)
	}
	sess := &session{taskID: taskID, finished: make(chan struct{})}
	s.sessions[guestID] = sess
	return sess, nil
}

func (s *Service) unregister(guestID string, sess *session) {
	s.mu.Lock()
	if s.sessions[guestID] == sess {
		delete(s.sessions, guestID)
	}
	for _, m := range []map[string]string{s.backups, s.restores} {
		if m[guestID] == sess.taskID {
			delete(m, guestID)
		}
	}
	s.mu.Unlock()
	close(sess.finished)
}

// slot takes a slot in m (s.mu held): at most max unfinished tasks.
func (s *Service) slotFree(ctx context.Context, m map[string]string, id string, max int) bool {
	for k, taskID := range m {
		if t, err := s.o.Engine.Get(ctx, taskID); err != nil || t.Status.Terminal() {
			delete(m, k)
		}
	}
	_, mine := m[id]
	return mine || len(m) < max
}

// Backup submits guest.backup after the refusals that need no change
// (D8); the task checks them again.
func (s *Service) Backup(ctx context.Context, who Caller, req models.BackupRequest) (tasks.Task, error) {
	if err := checkBackup(req); err != nil {
		return tasks.Task{}, models.Invalid(err.Error())
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return tasks.Task{}, err
	}
	treq := tasks.Request{Type: models.TaskGuestBackup, ResourceType: ResourceBackup, ResourceID: req.GuestID, Payload: payload,
		Actor: who.Actor, PeerUID: who.PeerUID, RequestID: who.RequestID, OriginNode: who.OriginNode, Envelope: who.Envelope}
	refuse := func(err error) (tasks.Task, error) {
		var me *models.Error
		if errors.As(err, &me) {
			r := treq
			r.Payload = nil
			s.o.Engine.Refuse(ctx, r, audit.Denied, me)
		}
		return tasks.Task{}, err
	}
	if s.o.Ops.Backup == nil {
		return refuse(models.BackupRefused(models.ReasonInvalid, "backups are not available on this host", nil))
	}
	if _, _, err := s.backupable(ctx, req, refuseBackup); err != nil {
		return refuse(err)
	}
	d, err := s.open()
	if err != nil {
		return refuse(dirRefusal(err, models.BackupRefused))
	}
	d.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exclusive[req.GuestID] > 0 {
		return refuse(models.BackupRefused(models.ReasonBusy, "the guest is being deleted, rolled back or changed; back it up when that has finished", nil))
	}
	if !s.slotFree(ctx, s.backups, req.GuestID, MaxBackups) {
		return refuse(models.BackupRefused(models.ReasonBusy,
			fmt.Sprintf("this node already runs %d backups; try again when one has finished", MaxBackups), nil))
	}
	t, _, err := s.o.Engine.Submit(ctx, treq)
	if err == nil {
		s.backups[req.GuestID] = t.ID
	}
	return t, err
}

// backupable loads the guest and refuses it as replication does (A5,
// B7.1): a directory pool, no ZFS disk, several pools, encryption.
func (s *Service) backupable(ctx context.Context, req models.BackupRequest, r replication.Refusals) (replication.Definition, string, error) {
	def, pool, err := replication.Load(ctx, s.o.Ops, s.o.Guests, req.Kind, req.GuestID, r)
	if err != nil {
		return def, pool, err
	}
	tree, err := s.o.Ops.Backup.BackupTree(ctx, pool, hostops.Owner{Kind: req.Kind, ID: req.GuestID})
	if err != nil {
		return def, pool, err
	}
	return def, pool, replication.CheckUnencrypted(tree, r)
}

// failure turns a refusal into the task's failure.
func failure(err error) error {
	var me *models.Error
	if errors.As(err, &me) {
		return &tasks.Failure{Code: me.Code, Message: me.Message, Details: me.Details}
	}
	return err
}

// step names the step that failed; a cause that is not a refusal goes to
// the log, as the engine does with one.
func (s *Service) step(name string, err error) error {
	var me *models.Error
	if errors.As(err, &me) {
		d := map[string]any{"step": name}
		for k, v := range me.Details {
			d[k] = v
		}
		return &tasks.Failure{Code: me.Code, Message: name + ": " + me.Message, Details: d}
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	s.log.Error("backup: a step failed", "step", name, "error", err)
	return &tasks.Failure{Code: tasks.CodeFailed, Message: "the step \"" + name + "\" failed; see the agent log", Details: map[string]any{"step": name}}
}

// Sweep destroys Skep's own scratch of tasks that are not running (D10):
// backup snapshots and .restoring- datasets. It never deletes a file.
func (s *Service) Sweep(ctx context.Context) {
	if s.o.Ops.Backup == nil {
		return
	}
	// An unfinished restore over the original first (amendment 6, D7):
	// its rules decide from the datasets as the crash left them.
	s.SweepSetAside(ctx)
	live := func(id string) bool {
		t, err := s.o.Engine.Get(ctx, id)
		return err == nil && !t.Status.Terminal()
	}
	for _, pool := range s.o.Ops.Conf.Pools {
		if s.o.Ops.Conf.IsDirectory(pool) {
			continue
		}
		snaps, err := s.o.Ops.Backup.SweepBackupSnapshots(ctx, pool, live)
		if err != nil {
			s.log.Error("backup: could not sweep backup snapshots", "pool", pool, "error", err)
		}
		trees, err := s.o.Ops.Backup.SweepRestoring(ctx, pool, live)
		if err != nil {
			s.log.Error("backup: could not sweep the datasets of unfinished restores", "pool", pool, "error", err)
		}
		if len(snaps)+len(trees) > 0 {
			s.log.Info("backup: destroyed the scratch of tasks that ended", "pool", pool, "snapshots", snaps, "datasets", trees)
		}
	}
}
