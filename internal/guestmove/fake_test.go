package guestmove

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/migrations"
	"github.com/greenbeanorg/skep/pkg/models"
)

const pool = "tank"

var conf = hostops.Confinement{Pools: []string{pool}, DatasetRoot: "skep"}

// errCrash is the error of an injected crash.
var errCrash = errors.New("injected crash")

// fsnap is one snapshot on every dataset of a fake tree.
type fsnap struct {
	short   string
	guids   map[string]string // rel → GUID
	repl    bool              // carries skep:replication of the guest
	user    bool              // a snapshot of the guest's own (skep:snapshot_id)
	clones  []string
	foreign string // a hold Skep did not take
	held    bool
}

// ftree is a guest's datasets on a fake node: where they are, their
// snapshots and the properties a move changes. written says the tree was
// written after its newest snapshot (a rollback clears it).
type ftree struct {
	place     string // "guest", "replica" or ""
	rels      []string
	snaps     []fsnap
	replicaOf bool
	owner     bool
	protected bool
	written   bool
	mounted   bool
	quota     int64
	used      int64 // what the top references
	next, old bool
}

// fakeDisk is ZFS, jails and files of one fake node: what a move uses.
type fakeDisk struct {
	mu    sync.Mutex
	trees map[string]*ftree
	// parents are the datasets guests go under (<root>/vm, <root>/jail),
	// by kind; parentBad names one that exists and cannot be used.
	parents   map[string]bool
	parentBad string
	// crash names a step after which the next call fails once.
	crash string
	// destroyed lists every dataset destroyed: a move destroys none.
	destroyed  []string
	dropped    []string
	runDirs    map[string]bool
	vars       map[string][]byte
	varsDir    string
	interfaces map[string]bool
	hostops.Replication
}

func newDisk(t *testing.T) *fakeDisk {
	return &fakeDisk{trees: map[string]*ftree{}, parents: map[string]bool{hostops.OwnerVM: true, hostops.OwnerContainer: true}, runDirs: map[string]bool{}, vars: map[string][]byte{}, varsDir: t.TempDir(),
		interfaces: map[string]bool{}}
}

func (f *fakeDisk) step(name string) error {
	if f.crash == name {
		f.crash = ""
		return errCrash
	}
	return nil
}

func (f *fakeDisk) top(o hostops.Owner, place string) string {
	if place == "replica" {
		top, _ := conf.ReplicaDataset(pool, o.ID, hostops.ReplicaMain)
		return top
	}
	top, _ := conf.OwnerDataset(pool, o)
	return top
}

func join(top, rel string) string {
	if rel == "" {
		return top
	}
	return top + "/" + rel
}

func (f *fakeDisk) tree(o hostops.Owner, place string) hostops.Tree {
	t := f.trees[o.ID]
	top := f.top(o, place)
	out := hostops.Tree{Top: top}
	if t == nil || t.place != place {
		return out
	}
	for _, rel := range t.rels {
		d := hostops.Dataset{Name: join(top, rel), Type: "filesystem"}
		if rel != "" {
			d.Type = "volume"
		} else {
			d.ReferencedBytes = t.used
		}
		if t.owner {
			if o.Kind == hostops.OwnerVM {
				d.VMID = o.ID
			} else {
				d.ContainerID = o.ID
			}
		}
		if t.replicaOf {
			d.ReplicaOf = o.ID
		}
		out.Datasets = append(out.Datasets, d)
	}
	for _, s := range t.snaps {
		for _, rel := range t.rels {
			d := hostops.Dataset{Name: join(top, rel) + "@" + s.short, Type: "snapshot", GUID: s.guids[rel], Clones: s.clones}
			if s.repl {
				d.Replication = o.ID
			}
			if s.user {
				d.SnapshotID = "user"
			}
			if s.held || s.foreign != "" {
				d.UserRefs = 1
			}
			out.Snapshots = append(out.Snapshots, d)
		}
	}
	return out
}

func (f *fakeDisk) ReplicationTree(_ context.Context, _ string, o hostops.Owner) (hostops.Tree, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.trees[o.ID]
	if t == nil || t.place != "guest" {
		return hostops.Tree{}, fmt.Errorf("the datasets of %s: %w", o.ID, models.ErrNotFound)
	}
	if !t.owner {
		return hostops.Tree{}, errors.New("its owner property does not name the guest")
	}
	return f.tree(o, "guest"), nil
}

func (f *fakeDisk) ReplicaTree(_ context.Context, _ string, id string, slot hostops.ReplicaSlot) (hostops.Tree, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.trees[id]
	kind := hostops.OwnerContainer
	if t != nil && len(t.rels) > 1 {
		kind = hostops.OwnerVM
	}
	if slot != hostops.ReplicaMain {
		top, _ := conf.ReplicaDataset(pool, id, slot)
		return hostops.Tree{Top: top}, nil
	}
	if t != nil && t.place == "replica" && !t.replicaOf {
		return hostops.Tree{}, errors.New("its skep:replica_of does not name the guest")
	}
	return f.tree(hostops.Owner{Kind: kind, ID: id}, "replica"), nil
}

func (f *fakeDisk) MovePlaces(_ context.Context, _ string, o hostops.Owner) (hostops.MovePlaces, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.trees[o.ID]
	if t == nil {
		return hostops.MovePlaces{}, nil
	}
	return hostops.MovePlaces{Guest: t.place == "guest", Replica: t.place == "replica", Next: t.next, Old: t.old}, nil
}

func (f *fakeDisk) MoveSnapshots(_ context.Context, _ string, o hostops.Owner) ([]hostops.MoveSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.trees[o.ID]
	if t == nil || t.place != "guest" {
		return nil, models.ErrNotFound
	}
	out := []hostops.MoveSnapshot{}
	for _, s := range t.snaps {
		if !s.repl {
			for _, rel := range t.rels {
				out = append(out, hostops.MoveSnapshot{Name: join(f.top(o, "guest"), rel) + "@" + s.short, Clones: s.clones, ForeignHold: s.foreign})
			}
		}
	}
	return out, nil
}

// GuestToReplica follows hostops's order, each part a step a crash can
// follow.
func (f *fakeDisk) GuestToReplica(_ context.Context, _ string, o hostops.Owner, base int64, discard bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	short := fmt.Sprintf("skep-repl-%d", base)
	t := f.trees[o.ID]
	if t == nil || t.place == "" {
		return models.ErrNotFound
	}
	if t.place == "guest" {
		if !slices.ContainsFunc(t.snaps, func(s fsnap) bool { return s.short == short }) {
			return errors.New("no base")
		}
		t.mounted = false
		var keep []fsnap
		for _, s := range t.snaps {
			switch {
			case s.short == short:
				keep = append(keep, s)
			case s.repl:
				f.dropped = append(f.dropped, s.short)
			case !discard:
				return models.MoveRefused(models.ReasonHasSnapshots, "has snapshots", nil)
			case len(s.clones) > 0 || s.foreign != "":
				return models.MoveRefused(models.ReasonHeld, "held", nil)
			default:
				f.dropped = append(f.dropped, s.short)
			}
		}
		t.snaps = keep
		if err := f.step("drop"); err != nil {
			return err
		}
		t.protected, t.replicaOf, t.quota = true, true, 0
		if err := f.step("protect"); err != nil {
			return err
		}
		t.place = "replica"
		if err := f.step("rename"); err != nil {
			return err
		}
	}
	t.owner = false
	if err := f.step("owner"); err != nil {
		return err
	}
	t.written = false
	return f.step("rollback")
}

var errNoParent = errors.New("zfs rename: parent does not exist")

// CheckGuestParent is hostops's: a parent that exists and cannot be used.
func (f *fakeDisk) CheckGuestParent(_ context.Context, _ string, o hostops.Owner) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.parents[o.Kind] && f.parentBad == o.Kind {
		return models.ActivationRefused("parent_unusable", "its key is not loaded", nil)
	}
	return nil
}

func (f *fakeDisk) ReplicaToGuest(_ context.Context, _ string, o hostops.Owner, base int64, disks map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	short := fmt.Sprintf("skep-repl-%d", base)
	t := f.trees[o.ID]
	if t == nil || t.place == "" {
		return models.ErrNotFound
	}
	if t.place == "replica" {
		var keep []fsnap
		for _, s := range t.snaps {
			if s.short == short {
				s.repl = true
				keep = append(keep, s)
			} else {
				f.dropped = append(f.dropped, s.short)
			}
		}
		t.snaps = keep
		if err := f.step("a-drop"); err != nil {
			return err
		}
		for _, rel := range t.rels {
			if rel != "" && disks[rel] == "" {
				return errors.New("no disk ID for " + rel)
			}
		}
		t.owner, t.protected = true, false
		if err := f.step("a-props"); err != nil {
			return err
		}
		// zfs rename makes no parent: "cannot create ...: parent does not
		// exist".
		if !f.parents[o.Kind] {
			return errNoParent
		}
		t.place = "guest"
		if err := f.step("a-rename"); err != nil {
			return err
		}
	}
	t.replicaOf = false
	if err := f.step("a-inherit"); err != nil {
		return err
	}
	t.mounted = o.Kind == hostops.OwnerContainer
	return f.step("a-mount")
}

// The jails, files and backup parts a move uses.

type fakeJails struct {
	hostops.Jails
	d *fakeDisk
}

func (j fakeJails) DestroyJailInterfaces(_ context.Context, id string) ([]string, error) {
	j.d.mu.Lock()
	defer j.d.mu.Unlock()
	delete(j.d.interfaces, id)
	return nil, j.d.step("interfaces")
}

func (j fakeJails) RemoveJailRun(id string) error {
	j.d.mu.Lock()
	defer j.d.mu.Unlock()
	delete(j.d.runDirs, id)
	return j.d.step("rundir")
}

func (j fakeJails) SetJailQuota(_ context.Context, _, id string, bytes int64) error {
	j.d.mu.Lock()
	defer j.d.mu.Unlock()
	if used := j.d.trees[id].used; used > bytes {
		return models.DiskQuotaBelowUsage(id, bytes, used)
	}
	j.d.trees[id].quota = bytes
	return j.d.step("a-quota")
}

type fakeFiles struct {
	hostops.Files
	d *fakeDisk
}

func (f fakeFiles) RemoveVM(_ context.Context, id string) error {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	delete(f.d.runDirs, id)
	_ = os.RemoveAll(filepath.Join(f.d.varsDir, id))
	return f.d.step("rundir")
}

func (f fakeFiles) StateFilePath(id, name string) (string, error) {
	return filepath.Join(f.d.varsDir, id, name), nil
}

type fakeBackup struct {
	hostops.Backup
	d *fakeDisk
}

// PrepareRestore makes a missing parent; one that cannot be used is refused.
func (b fakeBackup) PrepareRestore(_ context.Context, _, kind string) error {
	b.d.mu.Lock()
	defer b.d.mu.Unlock()
	if b.d.parents[kind] && b.d.parentBad == kind {
		return &models.Error{Code: models.CodeStorageLocked, Message: "its key is not loaded"}
	}
	b.d.parents[kind] = true
	return b.d.step("a-parent")
}

func (b fakeBackup) WriteVMVars(id string, data []byte) error {
	b.d.mu.Lock()
	defer b.d.mu.Unlock()
	b.d.vars[id] = slices.Clone(data)
	return b.d.step("a-vars")
}

func (f *fakeDisk) ops() hostops.Ops {
	return hostops.Ops{Conf: conf, Repl: f, Moves: f, Jails: fakeJails{d: f}, Files: fakeFiles{d: f}, Backup: fakeBackup{d: f}}
}

// fakeGuests is a node's guest rows (Guests and Rows): the transaction
// writes them when it commits. running is the host's truth, as guestActive
// reads it: bhyve or the jail is alive. state is the state the agent has
// recorded, which can be any of the real ones while the guest is alive;
// without an entry it is running or stopped, by running. desired is
// desired_state.
type fakeGuests struct {
	mu      sync.Mutex
	vms     map[string]models.VM
	cts     map[string]models.Container
	running map[string]bool
	state   map[string]string
	desired map[string]string
	db      *sql.DB
	fail    string
}

// observed is the guest's recorded state; the caller holds g.mu.
func (g *fakeGuests) observed(id string) string {
	switch {
	case g.state[id] != "":
		return g.state[id]
	case g.running[id]:
		return models.VMRunning
	}
	return models.VMStopped
}

// set records what the host shows and what was asked; an empty state or
// desired leaves that to running, or as it is.
func (g *fakeGuests) set(id string, active bool, state, desired string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running[id], g.state[id] = active, state
	if desired != "" {
		g.desired[id] = desired
	}
}

func (g *fakeGuests) VM(_ context.Context, id string) (models.VM, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	v, ok := g.vms[id]
	if !ok {
		return v, models.ErrNotFound
	}
	v.Observed.State, v.DesiredState = g.observed(id), g.desired[id]
	return v, nil
}

func (g *fakeGuests) Container(_ context.Context, id string) (models.Container, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.cts[id]
	if !ok {
		return c, models.ErrNotFound
	}
	c.State, c.DesiredState = g.observed(id), g.desired[id]
	return c, nil
}

// The fake rows mirror the real ones in a table of the same database, so
// that they commit or roll back with the move row.
func (g *fakeGuests) InsertVM(ctx context.Context, tx *sql.Tx, vm models.VM) error {
	if g.fail == "insert" {
		g.fail = ""
		return errCrash
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO fake_guests (id, kind) VALUES (?, 'vm')`, vm.ID); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	vm.Provisioned = true
	g.vms[vm.ID] = vm
	return nil
}

func (g *fakeGuests) InsertContainer(ctx context.Context, tx *sql.Tx, c models.Container) error {
	if g.fail == "insert" {
		g.fail = ""
		return errCrash
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO fake_guests (id, kind) VALUES (?, 'container')`, c.ID); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	c.Provisioned = true
	g.cts[c.ID] = c
	return nil
}

func (g *fakeGuests) DeleteGuest(ctx context.Context, tx *sql.Tx, _, id string) error {
	if g.fail == "delete" {
		g.fail = ""
		return errCrash
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fake_guests WHERE id = ?`, id); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.vms, id)
	delete(g.cts, id)
	return nil
}

func (g *fakeGuests) NameTaken(_ context.Context, kind, name string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, v := range g.vms {
		if kind == hostops.OwnerVM && v.Name == name {
			return true, nil
		}
	}
	for _, c := range g.cts {
		if kind == hostops.OwnerContainer && c.Name == name {
			return true, nil
		}
	}
	return false, nil
}

func (g *fakeGuests) InterfacePrefixTaken(_ context.Context, prefix string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for id := range g.cts {
		if hostops.JailInterfacePrefix(id) == prefix {
			return true, nil
		}
	}
	return false, nil
}

// fakeReplicas is the real replica store, with GuestExists and MACHeld
// answered from the fake guests.
type fakeReplicas struct {
	*database.ReplicaStore
	g *fakeGuests
}

func (r fakeReplicas) GuestExists(_ context.Context, id string) (bool, error) {
	r.g.mu.Lock()
	defer r.g.mu.Unlock()
	_, v := r.g.vms[id]
	_, c := r.g.cts[id]
	return v || c, nil
}

func (r fakeReplicas) MACHeld(_ context.Context, mac string) error {
	r.g.mu.Lock()
	defer r.g.mu.Unlock()
	for _, v := range r.g.vms {
		for _, n := range v.NICs {
			if strings.EqualFold(n.MACAddress, mac) {
				return &models.Error{Code: "vm_mac_in_use", Message: "held"}
			}
		}
	}
	for _, c := range r.g.cts {
		for _, n := range c.NICs {
			if strings.EqualFold(n.MACAddress, mac) {
				return &models.Error{Code: "container_mac_in_use", Message: "held"}
			}
		}
	}
	return nil
}

// node is one fake agent: a real database for the move rows and the
// replica records, fake guests and a fake disk.
type node struct {
	t      *testing.T
	id     string
	db     *sql.DB
	disk   *fakeDisk
	guests *fakeGuests
	moves  *database.MoveStore
	recs   *database.ReplicaStore
	svc    *Service
	opts   Options
	// look answers the agent's own read of the cluster (amendment 12); nil
	// is a cluster that allows whatever is asked.
	look func() (haapi.Answer, error)
	// quick makes a task's look give up soon (the model).
	quick bool
	// converts: another node owns the leaving guests.
	converts bool
}

func newNode(t *testing.T, name string) *node {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), name+".db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := database.Migrate(ctx, db, migrations.Agent()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE fake_guests (id TEXT PRIMARY KEY, kind TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	n := nodeOn(t, name, db)
	// The fake rows have real ones beside them, as few columns as the schema
	// allows, for what reads them (guest_ha's store). The rows of a guest's
	// HA go with them, as the real stores delete them.
	for _, q := range []string{
		`INSERT INTO storage_pools (id, node_id, name, type) VALUES ('p1', (SELECT id FROM nodes), 'tank', 'zfs')`,
		`INSERT INTO container_templates (id, node_id, storage_pool_id, name, source, packages) VALUES ('t1', (SELECT id FROM nodes), 'p1', 'base', 'pkgbase', '["x"]')`,
		`CREATE TRIGGER fake_vm AFTER INSERT ON fake_guests WHEN NEW.kind = 'vm' BEGIN
			INSERT INTO virtual_machines (id, node_id, name, engine, cpu_count, memory_bytes)
			VALUES (NEW.id, (SELECT id FROM nodes), NEW.id, 'bhyve', 1, 536870912); END`,
		`CREATE TRIGGER fake_jail AFTER INSERT ON fake_guests WHEN NEW.kind = 'container' BEGIN
			INSERT INTO containers (id, node_id, name, template_id, storage_pool_id)
			VALUES (NEW.id, (SELECT id FROM nodes), NEW.id, 't1', 'p1'); END`,
		`CREATE TRIGGER fake_gone AFTER DELETE ON fake_guests BEGIN
			DELETE FROM virtual_machines WHERE id = OLD.id; DELETE FROM containers WHERE id = OLD.id;
			DELETE FROM guest_ha WHERE guest_id = OLD.id; DELETE FROM guest_elsewhere WHERE guest_id = OLD.id; END`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

// nodeOn is a node on an open database whose rows of a move, replicas and
// guests are wiped: a fresh disk and service, the same node ID.
func nodeOn(t *testing.T, name string, db *sql.DB) *node {
	ctx := context.Background()
	for _, table := range []string{"guest_moves", "replicas", "fake_guests", "guest_ha", "guest_elsewhere"} {
		if _, err := db.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			t.Fatal(err)
		}
	}
	nodeID, err := database.EnsureLocalNode(ctx, db, name)
	if err != nil {
		t.Fatal(err)
	}
	n := &node{t: t, id: nodeID, db: db, disk: newDisk(t), moves: database.NewMoveStore(db), recs: database.NewReplicaStore(db)}
	n.guests = &fakeGuests{vms: map[string]models.VM{}, cts: map[string]models.Container{}, running: map[string]bool{},
		state: map[string]string{}, desired: map[string]string{}, db: db}
	clock := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	n.opts = Options{Ops: n.disk.ops(), Store: n.moves, Replicas: fakeReplicas{ReplicaStore: n.recs, g: n.guests}, Rows: n.guests,
		Guests: n.guests, NodeID: nodeID, Pool: pool, Bridges: []string{"bridge0"},
		Running: func(_ context.Context, _, id string) (bool, error) {
			n.guests.mu.Lock()
			defer n.guests.mu.Unlock()
			return n.guests.running[id], nil
		},
		Busy:     func(context.Context, string, string) error { return nil },
		Firmware: func(context.Context, models.VM) error { return nil },
		Bhyve:    func(context.Context) error { return nil },
		Cluster:  lookOf{n},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return clock }}
	n.svc = newSvc(n.opts)
	return n
}

// restart is the agent after a crash: a new service, the same database
// and disk.
func (n *node) restart() {
	n.svc = newSvc(n.opts)
	if n.quick {
		n.svc.lookEvery, n.svc.lookFor = 100*time.Microsecond, time.Millisecond
	}
}

// lookOf is a node's Cluster.
type lookOf struct{ n *node }

func (l lookOf) Read(ctx context.Context) (haapi.Answer, error) {
	if l.n.look != nil {
		return l.n.look()
	}
	return l.n.allowing(ctx)
}

// allowing is a confirmed answer that allows what the node's rows and
// replicas ask for: an activation pending of the test's move at the
// replica's base, this node the owner of its leaving guests until the
// conversion (converts), and of none that is converting. The tests of the
// agent halves do not test the look; look_test.go does.
func (n *node) allowing(ctx context.Context) (haapi.Answer, error) {
	a := haapi.Answer{ClusterID: clusterID, NodeID: n.id, FeatureLevel: 2, Current: true, Confirmed: true}
	recs, err := n.recs.Replicas(ctx)
	if err != nil {
		return a, err
	}
	for _, r := range recs {
		if r.Base != nil {
			a.Guests = append(a.Guests, haapi.Guest{ID: r.GuestID, Kind: r.Kind, Owner: n.id,
				Activation: &clusterstate.Activation{MoveID: moveID, Base: r.Base.Snapshot}})
		}
	}
	rows, err := n.moves.List(ctx)
	for _, r := range rows {
		if r.State == models.MoveLeaving && !n.converts {
			a.Guests = append(a.Guests, haapi.Guest{ID: r.GuestID, Kind: r.Kind, Owner: n.id})
		}
	}
	return a, err
}

// toReplica is guest.to_replica after another node became the owner.
func (n *node) toReplica(ctx context.Context, r models.GuestMoveRequest) (any, error) {
	n.converts = true
	defer func() { n.converts = false }()
	return n.svc.runToReplica(ctx, task(r), nil)
}
