package replication

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/greenbeanorg/skep/internal/hostops"
)

// fakeZFS is an in-memory model of the ZFS that replication uses: one per
// node. A stream is a JSON line naming the snapshot, then padding; a
// receive keeps nothing of a stream that ends early, skips a snapshot it
// already has (job 1L, Z4), refuses a full stream onto a dataset that
// exists, and refuses an increment onto a dataset changed since its newest
// snapshot (finish run, job 1L P2). It records every mutating call.
type fakeZFS struct {
	mu      sync.Mutex
	conf    hostops.Confinement
	ds      map[string]*fakeDS
	nextTxg int64
	nextID  int64
	calls   []string
	// payload is how many bytes of padding a stream carries.
	payload int
	// encryption is every dataset's encryption ("" means off).
	encryption string
	// fail makes the named operation fail once ("rename", "hold", ...),
	// at its first call; failAt at its n-th call.
	fail   map[string]bool
	failAt map[string]int
	// onReceive, when set, runs after each successful receive with the
	// lock held: a stream that brought more than the dataset named.
	onReceive func(slot hostops.ReplicaSlot, top, rel string)
	// onSnapshot, when set, runs after the replication snapshot is taken,
	// without the lock.
	onSnapshot func()
	// parentMount is the replicas' parent's mountpoint ("" before it exists).
	parentMount string
}

type fakeDS struct {
	typ       string
	replicaOf string
	snaps     []*fakeSnap
	// head is the transaction group of the dataset's contents: a received
	// snapshot's, or the one rolled back to. Destroying a snapshot leaves
	// it; above the newest snapshot's, the dataset has been modified.
	head int64
}

type fakeSnap struct {
	short, guid, repl string
	txg, refs         int64
}

type streamHead struct {
	Short, GUID, From string
}

func newFakeZFS(conf hostops.Confinement) *fakeZFS {
	return &fakeZFS{conf: conf, ds: map[string]*fakeDS{}, nextTxg: 100, nextID: 1000, payload: 3 << 20, fail: map[string]bool{}, failAt: map[string]int{}}
}

func (z *fakeZFS) step(op string) error {
	z.calls = append(z.calls, op)
	if z.fail[op] {
		delete(z.fail, op)
		return errors.New("injected failure: " + op)
	}
	if n, ok := z.failAt[op]; ok {
		if n <= 1 {
			delete(z.failAt, op)
			return errors.New("injected failure: " + op)
		}
		z.failAt[op] = n - 1
	}
	return nil
}

func (z *fakeZFS) guid() string { z.nextID++; return strconv.FormatInt(z.nextID*7919, 10) }
func (z *fakeZFS) txg() int64   { z.nextTxg++; return z.nextTxg }

// addGuest creates a guest's datasets: the top and, for a VM, its disks.
func (z *fakeZFS) addGuest(pool string, o hostops.Owner, disks ...string) {
	z.mu.Lock()
	defer z.mu.Unlock()
	top, _ := z.conf.OwnerDataset(pool, o)
	z.ds[top] = &fakeDS{typ: "filesystem"}
	for _, d := range disks {
		z.ds[top+"/"+d] = &fakeDS{typ: "volume"}
	}
}

func (z *fakeZFS) tree(top string, check func(string, *fakeDS) error) (hostops.Tree, error) {
	t := hostops.Tree{Top: top}
	var names []string
	for name := range z.ds {
		if name == top || strings.HasPrefix(name, top+"/") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		d := z.ds[name]
		if check != nil {
			if err := check(name, d); err != nil {
				return hostops.Tree{}, err
			}
		}
		t.Datasets = append(t.Datasets, hostops.Dataset{Name: name, Type: d.typ, Encryption: cmpOr(z.encryption, "off"), ReplicaOf: d.replicaOf})
		for _, s := range d.snaps {
			t.Snapshots = append(t.Snapshots, hostops.Dataset{Name: name + "@" + s.short, Type: "snapshot",
				GUID: s.guid, UserRefs: s.refs, Replication: s.repl, CreateTxg: s.txg})
		}
	}
	sort.SliceStable(t.Snapshots, func(i, j int) bool { return t.Snapshots[i].CreateTxg < t.Snapshots[j].CreateTxg })
	return t, nil
}

func (z *fakeZFS) ReplicationTree(_ context.Context, pool string, o hostops.Owner) (hostops.Tree, error) {
	z.mu.Lock()
	defer z.mu.Unlock()
	top, err := z.conf.OwnerDataset(pool, o)
	if err != nil {
		return hostops.Tree{}, err
	}
	t, err := z.tree(top, nil)
	if err == nil && len(t.Datasets) == 0 {
		err = errors.New("not found: " + top)
	}
	return t, err
}

func (z *fakeZFS) snapsNamed(top, short string) []*fakeSnap {
	var out []*fakeSnap
	for name, d := range z.ds {
		if name == top || strings.HasPrefix(name, top+"/") {
			for _, s := range d.snaps {
				if s.short == short {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func (z *fakeZFS) TakeReplicationSnapshot(ctx context.Context, pool string, o hostops.Owner, n int64) error {
	if err := z.takeSnapshot(pool, o, n); err != nil {
		return err
	}
	if z.onSnapshot != nil {
		z.onSnapshot()
	}
	return nil
}

func (z *fakeZFS) takeSnapshot(pool string, o hostops.Owner, n int64) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	if err := z.step("snapshot"); err != nil {
		return err
	}
	top, _ := z.conf.OwnerDataset(pool, o)
	short, _ := hostops.ReplicationSnapshotName(n)
	for name, d := range z.ds {
		if name == top || strings.HasPrefix(name, top+"/") {
			d.snaps = append(d.snaps, &fakeSnap{short: short, guid: z.guid(), txg: z.txg(), repl: o.ID})
		}
	}
	return nil
}

func (z *fakeZFS) stream(pool string, o hostops.Owner, rel string, from, to int64) (streamHead, error) {
	top, _ := z.conf.OwnerDataset(pool, o)
	name := top
	if rel != "" {
		name += "/" + rel
	}
	d := z.ds[name]
	if d == nil {
		return streamHead{}, errors.New("no dataset " + name)
	}
	toS, _ := hostops.ReplicationSnapshotName(to)
	h := streamHead{Short: toS}
	if from != 0 {
		h.From, _ = hostops.ReplicationSnapshotName(from)
	}
	for _, s := range d.snaps {
		if s.short == toS {
			h.GUID = s.guid
		}
	}
	if h.GUID == "" {
		return h, errors.New("no snapshot " + name + "@" + toS)
	}
	return h, nil
}

func (z *fakeZFS) SendSize(_ context.Context, pool string, o hostops.Owner, rel string, from, to int64) (int64, error) {
	z.mu.Lock()
	defer z.mu.Unlock()
	_, err := z.stream(pool, o, rel, from, to)
	return int64(z.payload), err
}

func (z *fakeZFS) Send(ctx context.Context, pool string, o hostops.Owner, rel string, from, to int64, w io.Writer) error {
	z.mu.Lock()
	h, err := z.stream(pool, o, rel, from, to)
	size := z.payload
	z.mu.Unlock()
	if err != nil {
		return err
	}
	line, _ := json.Marshal(h)
	if _, err := w.Write(append(line, '\n')); err != nil {
		return err
	}
	piece := make([]byte, 64<<10)
	for i := range piece {
		piece[i] = byte(i)
	}
	for left := size; left > 0; left -= len(piece) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := w.Write(piece[:min(left, len(piece))]); err != nil {
			return err
		}
	}
	return nil
}

func (z *fakeZFS) refs(top string, n int64, delta int64) error {
	short, _ := hostops.ReplicationSnapshotName(n)
	for _, s := range z.snapsNamed(top, short) {
		if delta > 0 && s.refs > 0 {
			continue
		}
		s.refs = max(0, s.refs+delta)
	}
	return nil
}

func (z *fakeZFS) drop(top string, n int64) {
	short, _ := hostops.ReplicationSnapshotName(n)
	for name, d := range z.ds {
		if name == top || strings.HasPrefix(name, top+"/") {
			d.snaps = slices.DeleteFunc(d.snaps, func(s *fakeSnap) bool { return s.short == short })
		}
	}
}

func (z *fakeZFS) HoldReplication(_ context.Context, pool string, o hostops.Owner, n int64) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	if err := z.step("hold-owner"); err != nil {
		return err
	}
	top, _ := z.conf.OwnerDataset(pool, o)
	return z.refs(top, n, 1)
}

func (z *fakeZFS) DropReplication(_ context.Context, pool string, o hostops.Owner, n int64) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	if err := z.step(fmt.Sprintf("drop-owner %d", n)); err != nil {
		return err
	}
	top, _ := z.conf.OwnerDataset(pool, o)
	z.drop(top, n)
	return nil
}

func (z *fakeZFS) EnsureReplicaParent(_ context.Context, pool string) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	p, err := z.conf.ReplicaParent(pool)
	if err == nil && z.ds[p] == nil {
		z.ds[p] = &fakeDS{typ: "filesystem"}
		z.parentMount = "none"
	}
	return err
}

func (z *fakeZFS) replicaTop(pool, id string, slot hostops.ReplicaSlot) (string, error) {
	return z.conf.ReplicaDataset(pool, id, slot)
}

func (z *fakeZFS) ReplicaTree(_ context.Context, pool, id string, slot hostops.ReplicaSlot) (hostops.Tree, error) {
	z.mu.Lock()
	defer z.mu.Unlock()
	top, err := z.replicaTop(pool, id, slot)
	if err != nil {
		return hostops.Tree{}, err
	}
	return z.tree(top, func(name string, d *fakeDS) error {
		if rel := strings.TrimPrefix(name, top+"/"); name != top && !hostops.ValidTreeName(hostops.OwnerVM, rel) {
			return fmt.Errorf("refusing %s: it is not a dataset of a replica", name)
		}
		if d.replicaOf != id {
			return fmt.Errorf("refusing %s: its skep:replica_of does not name %s", name, id)
		}
		return nil
	})
}

func (z *fakeZFS) Receive(ctx context.Context, pool, id string, slot hostops.ReplicaSlot, rel, kind string, r io.Reader) error {
	br := bufio.NewReader(r)
	line, err := br.ReadBytes('\n')
	if err != nil {
		return errors.New("cannot receive: incomplete stream")
	}
	var h streamHead
	if err := json.Unmarshal(line, &h); err != nil {
		return errors.New("cannot receive: invalid stream")
	}
	if _, err := io.Copy(io.Discard, br); err != nil {
		return errors.New("cannot receive: incomplete stream")
	}
	z.mu.Lock()
	defer z.mu.Unlock()
	if err := z.step("receive " + string(slot) + rel); err != nil {
		return err
	}
	top, err := z.replicaTop(pool, id, slot)
	if err != nil {
		return err
	}
	name := top
	if rel != "" {
		name += "/" + rel
	}
	d := z.ds[name]
	if h.From == "" {
		if d != nil {
			return errors.New("cannot receive new filesystem stream: destination exists")
		}
		txg := z.txg()
		z.ds[name] = &fakeDS{typ: kind, replicaOf: id, snaps: []*fakeSnap{{short: h.Short, guid: h.GUID, txg: txg}}, head: txg}
		z.received(slot, top, rel)
		return nil
	}
	if d == nil {
		return errors.New("cannot receive incremental stream: destination does not exist")
	}
	for _, s := range d.snaps {
		if s.guid == h.GUID {
			return nil // ZFS 2.4.2 skips it and exits 0
		}
	}
	var newest int64
	for _, s := range d.snaps {
		newest = max(newest, s.txg)
	}
	if d.head > newest {
		return errors.New("cannot receive incremental stream: destination " + name + " has been modified\nsince most recent snapshot")
	}
	if !slices.ContainsFunc(d.snaps, func(s *fakeSnap) bool { return s.short == h.From }) {
		return errors.New("cannot receive incremental stream: most recent snapshot does not match incremental source")
	}
	d.head = z.txg()
	d.snaps = append(d.snaps, &fakeSnap{short: h.Short, guid: h.GUID, txg: d.head})
	z.received(slot, top, rel)
	return nil
}

func (z *fakeZFS) received(slot hostops.ReplicaSlot, top, rel string) {
	if z.onReceive != nil {
		z.onReceive(slot, top, rel)
	}
}

func (z *fakeZFS) ReplicaContents(_ context.Context, pool, id string, slot hostops.ReplicaSlot) (hostops.Tree, error) {
	z.mu.Lock()
	defer z.mu.Unlock()
	top, err := z.replicaTop(pool, id, slot)
	if err != nil {
		return hostops.Tree{}, err
	}
	return z.tree(top, nil)
}

func (z *fakeZFS) DestroyReplicaDescendant(_ context.Context, pool, id, name string) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	top, _ := z.replicaTop(pool, id, hostops.ReplicaMain)
	if z.ds[top] == nil || z.ds[top].replicaOf != id || !strings.HasPrefix(name, top+"/") {
		return errors.New("refusing " + name)
	}
	if err := z.step("destroy-descendant " + strings.TrimPrefix(name, top+"/")); err != nil {
		return err
	}
	z.destroyUnder(name)
	return nil
}

func (z *fakeZFS) destroyUnder(name string) {
	for n := range z.ds {
		if n == name || strings.HasPrefix(n, name+"/") {
			delete(z.ds, n)
		}
	}
}

func (z *fakeZFS) ProtectReplicaParent(_ context.Context, pool string) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	p, err := z.conf.ReplicaParent(pool)
	if err != nil || z.ds[p] == nil || z.parentMount == "none" {
		return err
	}
	z.parentMount = "none"
	return z.step("protect-parent")
}

func (z *fakeZFS) RenameReplica(_ context.Context, pool, id string, from, to hostops.ReplicaSlot) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	if err := z.step("rename " + string(from) + ">" + string(to)); err != nil {
		return err
	}
	src, _ := z.replicaTop(pool, id, from)
	dst, _ := z.replicaTop(pool, id, to)
	if z.ds[dst] != nil {
		return errors.New("rename: destination exists")
	}
	for name, d := range z.ds {
		if name == src || strings.HasPrefix(name, src+"/") {
			delete(z.ds, name)
			z.ds[dst+strings.TrimPrefix(name, src)] = d
		}
	}
	return nil
}

func (z *fakeZFS) HoldReplica(_ context.Context, pool, id string, slot hostops.ReplicaSlot, n int64) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	if err := z.step("hold-replica"); err != nil {
		return err
	}
	top, _ := z.replicaTop(pool, id, slot)
	short, _ := hostops.ReplicationSnapshotName(n)
	if len(z.snapsNamed(top, short)) == 0 {
		return errors.New("not found: " + short)
	}
	return z.refs(top, n, 1)
}

func (z *fakeZFS) DropReplicaSnapshot(_ context.Context, pool, id string, slot hostops.ReplicaSlot, n int64) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	if err := z.step(fmt.Sprintf("drop-replica %d", n)); err != nil {
		return err
	}
	top, _ := z.replicaTop(pool, id, slot)
	z.drop(top, n)
	return nil
}

func (z *fakeZFS) RollbackReplica(_ context.Context, pool, id, rel string, n int64) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	if err := z.step("rollback " + rel); err != nil {
		return err
	}
	top, _ := z.replicaTop(pool, id, hostops.ReplicaMain)
	name := top
	if rel != "" {
		name += "/" + rel
	}
	d := z.ds[name]
	short, _ := hostops.ReplicationSnapshotName(n)
	i := slices.IndexFunc(d.snaps, func(s *fakeSnap) bool { return s.short == short })
	if i < 0 {
		return errors.New("rollback: not found")
	}
	d.snaps, d.head = d.snaps[:i+1], d.snaps[i].txg
	return nil
}

func (z *fakeZFS) DestroyReplica(_ context.Context, pool, id string, slot hostops.ReplicaSlot) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	top, _ := z.replicaTop(pool, id, slot)
	if z.ds[top] == nil {
		return nil
	}
	if z.ds[top].replicaOf != id {
		return errors.New("refusing " + top + ": its skep:replica_of does not name " + id)
	}
	if err := z.step("destroy " + string(slot)); err != nil {
		return err
	}
	z.destroyUnder(top)
	return nil
}

// names lists the datasets and snapshots under prefix, sorted, with holds.
func (z *fakeZFS) names(prefix string) []string {
	z.mu.Lock()
	defer z.mu.Unlock()
	var out []string
	for name, d := range z.ds {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		out = append(out, name)
		for _, s := range d.snaps {
			e := name + "@" + s.short
			if s.refs > 0 {
				e += " held"
			}
			out = append(out, e)
		}
	}
	sort.Strings(out)
	return out
}

var _ hostops.Replication = (*fakeZFS)(nil)

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
