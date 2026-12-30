package backup

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/migrations"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeHost is hostops.Backup in memory: each guest's datasets hold a
// stream; snapshots, temporary trees and placed guests are recorded.
type fakeHost struct {
	t  *testing.T
	mu sync.Mutex
	// streams by guest ID and role.
	streams map[string]map[string][]byte
	// encrypted marks a guest's datasets encrypted.
	encrypted map[string]bool
	snaps     map[string]bool // guest@backup
	restoring map[string]map[string][]byte
	props     map[string]string // restoring task/role -> disk ID
	placed    map[string]map[string][]byte
	// rsnaps are the snapshots each receive made, by restoring task and
	// role, as a full stream brings its snapshot; placedSnaps are those
	// the rename took into place, by guest and role.
	rsnaps      map[string]map[string]string
	placedSnaps map[string]map[string]string
	vars        map[string][]byte
	calls       []string
	// forbid fails the test at any call that changes something.
	forbid bool
	// hooks, by call name ("send disk0", "receive disk0", ...), run
	// before the call and may fail it.
	hooks    map[string]func(ctx context.Context) error
	sizeOver int64
	// Set-aside copies (amendment 6): their data by name, the guest each
	// is of, the clones GuestClones answers by guest, a copy's clones and
	// a foreign hold on it, and whether a jail's root is mounted.
	setaside    map[string]map[string][]byte
	setasideOf  map[string]string
	guestClones map[string][]string
	copyClones  map[string][]string
	foreignHold map[string]string
	mounted     map[string]bool
}

func newFakeHost(t *testing.T) *fakeHost {
	return &fakeHost{t: t, streams: map[string]map[string][]byte{}, encrypted: map[string]bool{}, snaps: map[string]bool{},
		restoring: map[string]map[string][]byte{}, props: map[string]string{}, placed: map[string]map[string][]byte{},
		rsnaps: map[string]map[string]string{}, placedSnaps: map[string]map[string]string{},
		vars: map[string][]byte{}, hooks: map[string]func(context.Context) error{},
		setaside: map[string]map[string][]byte{}, setasideOf: map[string]string{}, guestClones: map[string][]string{},
		copyClones: map[string][]string{}, foreignHold: map[string]string{}, mounted: map[string]bool{}}
}

// present is the guest's datasets in its place: placed by a restore, or
// as the test made them; the caller holds mu.
func (f *fakeHost) present(id string) map[string][]byte {
	if d, ok := f.placed[id]; ok {
		return d
	}
	return f.streams[id]
}

func (f *fakeHost) ReceiveOver(ctx context.Context, pool string, o hostops.Owner, taskID, rel, kind, diskID string, r io.Reader) error {
	f.mu.Lock()
	there := f.present(o.ID) != nil
	f.mu.Unlock()
	if !there {
		return errors.New("fake: a restore over needs the guest's datasets")
	}
	return f.ReceiveRestoring(ctx, pool, o, taskID, rel, kind, diskID, r)
}

func (f *fakeHost) SetAsidePlace(ctx context.Context, _ string, o hostops.Owner, name string) (bool, bool, error) {
	if err := f.call(ctx, "set-aside place", false); err != nil {
		return false, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_, copyThere := f.setaside[name]
	return f.present(o.ID) != nil, copyThere, nil
}

func (f *fakeHost) GuestClones(ctx context.Context, _ string, o hostops.Owner) ([]string, error) {
	if err := f.call(ctx, "guest clones", false); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.guestClones[o.ID]), nil
}

func (f *fakeHost) SetAsideGuest(ctx context.Context, pool string, o hostops.Owner, name string) (string, error) {
	if err := f.call(ctx, "set aside", true); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.setaside[name]; ok {
		return "", errors.New("fake: the copy exists")
	}
	d := f.present(o.ID)
	if d == nil {
		return "", errors.New("fake: no guest datasets")
	}
	f.setaside[name], f.setasideOf[name] = d, o.ID
	delete(f.placed, o.ID)
	delete(f.streams, o.ID)
	delete(f.mounted, o.ID)
	return pool + "/skep/setaside/" + name, nil
}

func (f *fakeHost) ProtectSetAside(ctx context.Context, _ string, _ hostops.Owner, _ string) error {
	return f.call(ctx, "protect set-aside", true)
}

func (f *fakeHost) UndoSetAside(ctx context.Context, _ string, o hostops.Owner, name string) error {
	if err := f.call(ctx, "undo set-aside", true); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.present(o.ID) != nil {
		return errors.New("fake: the guest's place is not empty")
	}
	d, ok := f.setaside[name]
	if !ok {
		return errors.New("fake: no copy")
	}
	f.streams[o.ID] = d
	delete(f.setaside, name)
	delete(f.setasideOf, name)
	if o.Kind == hostops.OwnerContainer {
		f.mounted[o.ID] = true
	}
	return nil
}

func (f *fakeHost) MountGuest(ctx context.Context, _ string, o hostops.Owner) error {
	if err := f.call(ctx, "mount", true); err != nil {
		return err
	}
	if o.Kind == hostops.OwnerContainer {
		f.mu.Lock()
		f.mounted[o.ID] = true
		f.mu.Unlock()
	}
	return nil
}

func (f *fakeHost) DiscardSetAside(ctx context.Context, _ string, o hostops.Owner, name string) ([]string, error) {
	if err := f.call(ctx, "discard", true); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.setaside[name]; !ok {
		return nil, models.ErrNotFound
	}
	if f.setasideOf[name] != o.ID {
		return nil, errors.New("fake: the copy is not the guest's")
	}
	if c := f.copyClones[name]; len(c) > 0 {
		return nil, models.SetAsideRefused(models.ReasonHasClones, "clones", map[string]any{"clones": c})
	}
	if tag := f.foreignHold[name]; tag != "" {
		return nil, models.SetAsideRefused(models.ReasonHeld, "held", map[string]any{"tag": tag})
	}
	delete(f.setaside, name)
	delete(f.setasideOf, name)
	return []string{}, nil
}

func (f *fakeHost) SetAsideUsed(ctx context.Context, _ string, name string) (int64, error) {
	if err := f.call(ctx, "used", false); err != nil {
		return 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.setaside[name]
	if !ok {
		return 0, models.ErrNotFound
	}
	var n int64
	for _, b := range d {
		n += int64(len(b))
	}
	return n, nil
}

func (f *fakeHost) call(ctx context.Context, name string, changes bool) error {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	forbid, hook := f.forbid, f.hooks[name]
	f.mu.Unlock()
	if forbid && changes {
		f.t.Errorf("a change reached ZFS: %s", name)
		return errors.New("forbidden")
	}
	if hook != nil {
		return hook(ctx)
	}
	return nil
}

func (f *fakeHost) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeHost) BackupTree(ctx context.Context, pool string, o hostops.Owner) (hostops.Tree, error) {
	if err := f.call(ctx, "tree", false); err != nil {
		return hostops.Tree{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	top := pool + "/skep/" + map[string]string{"vm": "vm", "container": "jail"}[o.Kind] + "/" + o.ID
	src := f.streams[o.ID]
	if src == nil {
		src = f.placed[o.ID]
	}
	if src == nil {
		return hostops.Tree{Top: top}, nil
	}
	enc := "off"
	if f.encrypted[o.ID] {
		enc = "aes-256-gcm"
	}
	t := hostops.Tree{Top: top}
	for role := range src {
		name := top
		if role != "root" {
			name += "/" + role
		}
		t.Datasets = append(t.Datasets, hostops.Dataset{Name: name, Encryption: enc})
	}
	return t, nil
}

func (f *fakeHost) TakeBackupSnapshot(ctx context.Context, _ string, o hostops.Owner, id string) error {
	if err := f.call(ctx, "snapshot", true); err != nil {
		return err
	}
	f.mu.Lock()
	f.snaps[o.ID+"@"+id] = true
	f.mu.Unlock()
	return nil
}

func (f *fakeHost) BackupSendSize(ctx context.Context, _ string, o hostops.Owner, rel, id string) (int64, error) {
	if err := f.call(ctx, "size "+RoleOf(rel), false); err != nil {
		return 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return int64(len(f.streams[o.ID][RoleOf(rel)])) + f.sizeOver, nil
}

func (f *fakeHost) BackupSend(ctx context.Context, _ string, o hostops.Owner, rel, id string, w io.Writer) error {
	if err := f.call(ctx, "send "+RoleOf(rel), false); err != nil {
		return err
	}
	f.mu.Lock()
	ok, data := f.snaps[o.ID+"@"+id], f.streams[o.ID][RoleOf(rel)]
	f.mu.Unlock()
	if !ok {
		return errors.New("no backup snapshot")
	}
	_, err := w.Write(data)
	return err
}

func (f *fakeHost) DropBackupSnapshot(ctx context.Context, _ string, o hostops.Owner, id string) error {
	if err := f.call(ctx, "drop", true); err != nil {
		return err
	}
	f.mu.Lock()
	delete(f.snaps, o.ID+"@"+id)
	f.mu.Unlock()
	return nil
}

func (f *fakeHost) SweepBackupSnapshots(ctx context.Context, _ string, keep func(string) bool) ([]string, error) {
	f.call(ctx, "sweep snapshots", true)
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.snaps {
		if _, id, _ := strings.Cut(k, "@"); !keep(id) {
			delete(f.snaps, k)
			out = append(out, k)
		}
	}
	return out, nil
}

func (f *fakeHost) PrepareRestore(ctx context.Context, _, _ string) error {
	return f.call(ctx, "prepare", true)
}

func (f *fakeHost) ReceiveRestoring(ctx context.Context, _ string, o hostops.Owner, taskID, rel, kind, diskID string, r io.Reader) error {
	if err := f.call(ctx, "receive "+RoleOf(rel), true); err != nil {
		return err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.restoring[taskID] == nil {
		f.restoring[taskID] = map[string][]byte{}
	}
	f.restoring[taskID][RoleOf(rel)] = b
	f.props[taskID+"/"+RoleOf(rel)] = o.ID + " " + kind + " " + diskID
	if f.rsnaps[taskID] == nil {
		f.rsnaps[taskID] = map[string]string{}
	}
	f.rsnaps[taskID][RoleOf(rel)] = "received"
	return nil
}

func (f *fakeHost) DropRestoringSnapshots(ctx context.Context, _ string, _ hostops.Owner, taskID, backupID string) error {
	if err := f.call(ctx, "drop restoring snapshots "+backupID, true); err != nil {
		return err
	}
	f.mu.Lock()
	delete(f.rsnaps, taskID)
	f.mu.Unlock()
	return nil
}

func (f *fakeHost) FinishRestore(ctx context.Context, _ string, o hostops.Owner, taskID string) ([]hostops.Dataset, error) {
	if err := f.call(ctx, "finish", true); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.placed[o.ID] = f.restoring[taskID]
	delete(f.restoring, taskID)
	if len(f.rsnaps[taskID]) > 0 {
		f.placedSnaps[o.ID] = f.rsnaps[taskID]
	}
	delete(f.rsnaps, taskID)
	return nil, nil
}

func (f *fakeHost) DestroyRestoring(ctx context.Context, _ string, _ hostops.Owner, taskID string) error {
	if err := f.call(ctx, "destroy restoring", true); err != nil {
		return err
	}
	f.mu.Lock()
	delete(f.restoring, taskID)
	delete(f.rsnaps, taskID)
	f.mu.Unlock()
	return nil
}

func (f *fakeHost) SweepRestoring(ctx context.Context, _ string, keep func(string) bool) ([]string, error) {
	f.call(ctx, "sweep restoring", true)
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for id := range f.restoring {
		if !keep(id) {
			delete(f.restoring, id)
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeHost) WriteVMVars(vmID string, data []byte) error {
	f.call(context.Background(), "vars", true)
	f.mu.Lock()
	f.vars[vmID] = data
	f.mu.Unlock()
	return nil
}

func (f *fakeHost) RootMounts(context.Context) ([]string, error) { return nil, nil }

// fakePools answers a pool's free space.
type fakePools struct {
	hostops.ZFS
	free int64
}

func (p fakePools) Pool(_ context.Context, name string) (hostops.Pool, error) {
	return hostops.Pool{Name: name, Kind: hostops.PoolKindZFS, AvailableBytes: p.free}, nil
}

type fakeGuests struct {
	vms        map[string]models.VM
	containers map[string]models.Container
}

func (g fakeGuests) VM(_ context.Context, id string) (models.VM, error) {
	if v, ok := g.vms[id]; ok {
		return v, nil
	}
	return models.VM{}, models.ErrNotFound
}

func (g fakeGuests) Container(_ context.Context, id string) (models.Container, error) {
	if c, ok := g.containers[id]; ok {
		return c, nil
	}
	return models.Container{}, models.ErrNotFound
}

const (
	vmA   = "aaaaaaaa-2222-4222-8333-444444444444"
	vmB   = "bbbbbbbb-2222-4222-8333-444444444444"
	vmC   = "cccccccc-2222-4222-8333-444444444444"
	jailA = "dddddddd-2222-4222-8333-444444444444"
)

var who = Caller{Actor: models.TaskActor{ID: "u-1", Name: "admin"}, RequestID: "req-1"}

type rig struct {
	haOn   bool
	t      *testing.T
	engine *tasks.Engine
	host   *fakeHost
	guests fakeGuests
	svc    *Service
	vms    *database.VMStore
	cts    *database.ContainerStore
	dir    string
	opts   Options
	db     *sql.DB
	sa     *recSetAsides
	snaps  *database.SnapshotStore
	// running answers Active; guarded counts the guards taken and
	// released (a restore over holds the guest as a delete does).
	gmu               sync.Mutex
	running           map[string]bool
	guarded, released int
}

// recSetAsides is the set_aside table, its writes recorded among the host
// calls ("intent row", "keep row", "delete row") so that the order of a
// restore over reads in one list, and a hook can stop it there.
type recSetAsides struct {
	*database.SetAsideStore
	host *fakeHost
}

func (s *recSetAsides) InsertPending(ctx context.Context, r models.SetAsideRecord) error {
	if err := s.host.call(ctx, "intent row", true); err != nil {
		return err
	}
	return s.SetAsideStore.InsertPending(ctx, r)
}

func (s *recSetAsides) Keep(ctx context.Context, id string, replace func(context.Context, *sql.Tx) error) error {
	if err := s.host.call(ctx, "keep row", true); err != nil {
		return err
	}
	return s.SetAsideStore.Keep(ctx, id, replace)
}

func (s *recSetAsides) Delete(ctx context.Context, id string) error {
	if err := s.host.call(ctx, "delete row", true); err != nil {
		return err
	}
	return s.SetAsideStore.Delete(ctx, id)
}

// newRig makes the rig; extra are task types registered beside the
// service's, before the engine starts.
func newRig(t *testing.T, extra ...tasks.Definition) *rig {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := database.Migrate(ctx, db, migrations.Agent()); err != nil {
		t.Fatal(err)
	}
	nodeID, err := database.EnsureLocalNode(ctx, db, "smith")
	if err != nil {
		t.Fatal(err)
	}
	var r *rig
	engine, err := tasks.New(tasks.Options{Store: database.NewTaskStore(db), Audit: database.NewAuditLog(db), NodeID: nodeID,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		// The agent's gate (review fix G2).
		Gate: func(ctx context.Context, req tasks.Request) error { return r.svc.Unsettled(ctx, req) }})
	if err != nil {
		t.Fatal(err)
	}
	c, top := testChecker(t, 0)
	dir := filepath.Join(top, "bk")
	mkdirs(t, dir, 0o700)
	r = &rig{t: t, engine: engine, host: newFakeHost(t), dir: dir, vms: database.NewVMStore(db), cts: database.NewContainerStore(db),
		guests: fakeGuests{vms: map[string]models.VM{}, containers: map[string]models.Container{}}, db: db,
		snaps: database.NewSnapshotStore(db), running: map[string]bool{}}
	r.sa = &recSetAsides{SetAsideStore: database.NewSetAsideStore(db), host: r.host}
	n := 0
	r.opts = Options{Engine: engine, Ops: hostops.Ops{Conf: hostops.Confinement{Pools: []string{"tank", "zroot"},
		DatasetRoot: "skep", Directories: []hostops.DirPool{{Name: "dirpool", Path: "/var/dirpool"}}},
		Backup: r.host, ZFS: fakePools{free: 1 << 40}},
		Guests: r.guests, VMs: r.vms, Containers: r.cts, NodeID: nodeID, NodeName: "smith", Directory: dir, Bridges: []string{"bridge1"},
		Checker: c, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		NewContainerID: func(context.Context) (string, error) {
			n++
			return fmt.Sprintf("eeeeeeee-%04d-4222-8333-444444444444", n), nil
		},
		SetAsides: r.sa, Snapshots: r.snaps, History: database.NewTaskStore(db),
		Active: func(_ context.Context, _, id string) (bool, string, error) {
			r.gmu.Lock()
			defer r.gmu.Unlock()
			if r.running[id] {
				return true, "running", nil
			}
			return false, "stopped", nil
		},
		// The agent's guard, its backup half: the replication half is
		// replication.EndReplication's, tested there.
		HAOn: func(_ context.Context, id, what string) error {
			if r.haOn {
				return models.HAOn(id, what)
			}
			return nil
		},
		Guard: func(ctx context.Context, id string, actor models.TaskActor) (func(), error) {
			release, err := r.svc.EndBackup(ctx, id, actor)
			if err != nil {
				return nil, err
			}
			r.gmu.Lock()
			r.guarded++
			r.gmu.Unlock()
			return func() {
				release()
				r.gmu.Lock()
				r.released++
				r.gmu.Unlock()
			}, nil
		}}
	r.svc = New(r.opts)
	for _, d := range append(r.svc.Definitions(), extra...) {
		if err := engine.Register(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = engine.Shutdown(sctx)
	})
	return r
}

// addVM gives the node a VM with a disk in slot 0 and slot 2, a NIC, and
// an install medium in slot 3.
func (r *rig) addVM(id, name string) {
	r.guests.vms[id] = models.VM{ID: id, Name: name, Engine: "bhyve", CPUCount: 1, MemoryBytes: 1 << 28, Firmware: "uefi",
		Disks: []models.VMDisk{{ID: "d0", Slot: 0, Bus: "virtio-blk", Pool: "tank", PoolType: "zfs", SizeBytes: 1 << 26},
			{ID: "d2", Slot: 2, Bus: "virtio-blk", Pool: "tank", PoolType: "zfs", SizeBytes: 1 << 30},
			{ID: "m3", Slot: 3, Bus: "ahci-cd", ReadOnly: true, Media: "install.iso"}},
		NICs: []models.VMNIC{{ID: "n0", Slot: 0, Model: "virtio-net", MACAddress: "02:00:00:00:00:01", Bridge: "bridge1"}}}
	big := bytes.Repeat([]byte{7}, MaxChunk+100)
	r.host.streams[id] = map[string][]byte{"root": []byte("root of " + name), "disk0": []byte("disk0 of " + name), "disk2": big}
}

func (r *rig) wait(id string) tasks.Task {
	r.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		task, err := r.engine.Get(context.Background(), id)
		if err != nil {
			r.t.Fatal(err)
		}
		if task.Status.Terminal() {
			return task
		}
	}
	r.t.Fatalf("task %s did not finish", id)
	return tasks.Task{}
}

// backup backs a guest up and returns the task, finished.
func (r *rig) backup(kind, id string) tasks.Task {
	r.t.Helper()
	t, err := r.svc.Backup(context.Background(), who, models.BackupRequest{Kind: kind, GuestID: id})
	if err != nil {
		r.t.Fatal(err)
	}
	return r.wait(t.ID)
}

func wantCode(t *testing.T, err error, code, reason string) {
	t.Helper()
	var me *models.Error
	if !errors.As(err, &me) || me.Code != code || me.Details["reason"] != reason {
		t.Errorf("got %v, want %s %s", err, code, reason)
	}
}

func wantFailed(t *testing.T, task tasks.Task, code, reason string) {
	t.Helper()
	if task.Status != models.TaskFailed || task.ErrorCode != code || (reason != "" && task.ErrorDetails["reason"] != reason) {
		t.Errorf("task %s %s %s %v, want %s %s", task.Status, task.ErrorCode, task.ErrorMessage, task.ErrorDetails, code, reason)
	}
}
