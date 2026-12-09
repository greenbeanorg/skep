package hostops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Replication (ADR 0014 B7, amendment 2; step 9a-2a). The rules, on top of
// the package's:
//
//   - The owner's commands take dataset names only from OwnerDataset, and
//     every dataset they touch carries the guest's owner property.
//   - The target's commands take dataset names only from ReplicaDataset, and
//     every dataset of a replica carries skep:replica_of naming the guest.
//   - A hold (tag skep-repl) is taken only on a replication snapshot or a
//     replica's snapshot, and released before the snapshot is destroyed.
//   - Never zfs receive -F or -s, never zfs send -R, -p or -c, never zfs
//     destroy -R, never zfs promote. The one rollback a replica gets is to
//     its base (RollbackReplica).

// HoldTag is the tag of every hold Skep takes.
const HoldTag = "skep-repl"

// Replication is the ZFS side of replication.
type Replication interface {
	// ReplicationTree lists the guest's datasets, parents first, and every
	// snapshot under them; each dataset carries the guest's owner property.
	ReplicationTree(ctx context.Context, pool string, o Owner) (Tree, error)
	// TakeReplicationSnapshot takes <dataset>@skep-repl-<n> recursively with
	// skep:replication=<guest>.
	TakeReplicationSnapshot(ctx context.Context, pool string, o Owner, n int64) error
	// SendSize is zfs send -nP of one dataset of the tree (rel "" or
	// "disk<slot>"): a full stream when from is 0, else -i @skep-repl-<from>.
	SendSize(ctx context.Context, pool string, o Owner, rel string, from, to int64) (int64, error)
	// Send writes that stream to w.
	Send(ctx context.Context, pool string, o Owner, rel string, from, to int64, w io.Writer) error
	// HoldReplication holds the guest's skep-repl-<n> on every dataset that
	// has it; one already held is left as it is.
	HoldReplication(ctx context.Context, pool string, o Owner, n int64) error
	// DropReplication releases and destroys the guest's skep-repl-<n>.
	DropReplication(ctx context.Context, pool string, o Owner, n int64) error

	// EnsureReplicaParent makes <pool>/<root>/replica, never mounted, with
	// mountpoint=none.
	EnsureReplicaParent(ctx context.Context, pool string) error
	// ProtectReplicaParent sets mountpoint=none on <pool>/<root>/replica
	// when it exists with another value (review fix F1 d).
	ProtectReplicaParent(ctx context.Context, pool string) error
	// ReplicaTree lists a replica's datasets, parents first, and its
	// snapshots; empty when the slot has no dataset.
	ReplicaTree(ctx context.Context, pool, guestID string, slot ReplicaSlot) (Tree, error)
	// ReplicaContents lists everything under a slot, parents first, each
	// name checked to be under the slot's top and nothing else: what a
	// stream brought, to be checked against the header (review fix F1 a).
	ReplicaContents(ctx context.Context, pool, guestID string, slot ReplicaSlot) (Tree, error)
	// DestroyReplicaDescendant destroys one dataset under the ready
	// replica's top, by its name from ReplicaContents (review fix F1 c).
	DestroyReplicaDescendant(ctx context.Context, pool, guestID, name string) error
	// Receive receives one dataset's stream from r into the slot, with the
	// properties of B7.3 set whatever the stream carries. kind is
	// "filesystem" or "volume".
	Receive(ctx context.Context, pool, guestID string, slot ReplicaSlot, rel, kind string, r io.Reader) error
	// RenameReplica renames a replica from one slot to another.
	RenameReplica(ctx context.Context, pool, guestID string, from, to ReplicaSlot) error
	// HoldReplica holds skep-repl-<n> on every dataset of the replica.
	HoldReplica(ctx context.Context, pool, guestID string, slot ReplicaSlot, n int64) error
	// DropReplicaSnapshot releases and destroys skep-repl-<n> of the replica.
	DropReplicaSnapshot(ctx context.Context, pool, guestID string, slot ReplicaSlot, n int64) error
	// RollbackReplica brings one dataset of the replica back to its
	// skep-repl-<n>, destroying only that dataset's newer snapshots.
	RollbackReplica(ctx context.Context, pool, guestID, rel string, n int64) error
	// DestroyReplica releases the holds of a replica's slot and destroys it,
	// whatever its top holds; only the top is checked (review fix F1 b). A
	// missing slot is not an error.
	DestroyReplica(ctx context.Context, pool, guestID string, slot ReplicaSlot) error
}

// Tree is a guest's or a replica's datasets, parents first, and their
// snapshots, oldest first.
type Tree struct {
	Top       string
	Datasets  []Dataset
	Snapshots []Dataset
}

// Rel is a dataset's name relative to the tree's top.
func (t Tree) Rel(name string) string {
	return strings.TrimPrefix(strings.TrimPrefix(name, t.Top), "/")
}

// SnapshotsNamed returns the snapshots @short of the tree, parents first.
func (t Tree) SnapshotsNamed(short string) []Dataset {
	var out []Dataset
	for _, d := range t.Datasets {
		for _, s := range t.Snapshots {
			if s.Name == d.Name+"@"+short {
				out = append(out, s)
			}
		}
	}
	return out
}

func (h *host) stream() (StreamRunner, error) {
	sr, ok := h.run.(StreamRunner)
	if !ok {
		return nil, errors.New("hostops: this runner cannot stream")
	}
	return sr, nil
}

func parentsFirst(list []Dataset) {
	sort.SliceStable(list, func(i, j int) bool { return list[i].Name < list[j].Name })
}

// ReplicationTree implements Replication.
func (h *host) ReplicationTree(ctx context.Context, pool string, o Owner) (Tree, error) {
	name, list, err := h.ownedTree(ctx, pool, o)
	if err != nil {
		return Tree{}, err
	}
	if len(list) == 0 {
		return Tree{}, notFound("the datasets of " + o.Kind + " " + o.ID)
	}
	for _, d := range list {
		if _, err := childName(name, o.Kind, strings.TrimPrefix(strings.TrimPrefix(d.Name, name), "/")); err != nil {
			return Tree{}, fmt.Errorf("hostops: refusing %s: %w", d.Name, err)
		}
	}
	snaps, err := h.listSnapshots(ctx, name, true)
	if err != nil {
		return Tree{}, err
	}
	parentsFirst(list)
	return Tree{Top: name, Datasets: list, Snapshots: snaps}, nil
}

// TakeReplicationSnapshot implements Replication.
func (h *host) TakeReplicationSnapshot(ctx context.Context, pool string, o Owner, n int64) error {
	short, err := ReplicationSnapshotName(n)
	if err != nil {
		return err
	}
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return err
	}
	if err := checkUnlocked(t.Datasets); err != nil {
		return err
	}
	_, err = h.run.Run(ctx, zfsBinary, "snapshot", "-r", "-o", propReplication+"="+o.ID, t.Top+"@"+short)
	return err
}

// sendArgs is the argument list of one dataset's zfs send.
func (h *host) sendArgs(ctx context.Context, pool string, o Owner, rel string, from, to int64, extra ...string) ([]string, error) {
	top, err := h.conf.OwnerDataset(pool, o)
	if err != nil {
		return nil, err
	}
	ds, err := childName(top, o.Kind, rel)
	if err != nil {
		return nil, err
	}
	toName, err := ReplicationSnapshotName(to)
	if err != nil {
		return nil, err
	}
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return nil, err
	}
	want := []string{toName}
	args := append([]string{"send"}, extra...)
	if from != 0 {
		fromName, err := ReplicationSnapshotName(from)
		if err != nil || from >= to {
			return nil, invalid("invalid increment")
		}
		want = append(want, fromName)
		args = append(args, "-i", "@"+fromName)
	}
	for _, short := range want {
		found := false
		for _, s := range t.Snapshots {
			if s.Name == ds+"@"+short {
				if !IsReplicationSnapshot(s, o.ID) {
					return nil, fmt.Errorf("hostops: refusing %s: it is not a replication snapshot of %s", s.Name, o.ID)
				}
				found = true
			}
		}
		if !found {
			return nil, notFound("snapshot " + ds + "@" + short)
		}
	}
	return append(args, ds+"@"+toName), nil
}

// SendSize implements Replication.
func (h *host) SendSize(ctx context.Context, pool string, o Owner, rel string, from, to int64) (int64, error) {
	args, err := h.sendArgs(ctx, pool, o, rel, from, to, "-n", "-P")
	if err != nil {
		return 0, err
	}
	out, err := h.run.Run(ctx, zfsBinary, args...)
	if err != nil {
		return 0, err
	}
	return parseSendSize(out)
}

// parseSendSize reads zfs send -nP's output: the last line is
// "size\t<bytes>".
func parseSendSize(out []byte) (int64, error) {
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "size" {
			return strconv.ParseInt(f[1], 10, 64)
		}
	}
	return 0, fmt.Errorf("zfs send -nP: no size in %q", firstLine(out))
}

// Send implements Replication.
func (h *host) Send(ctx context.Context, pool string, o Owner, rel string, from, to int64, w io.Writer) error {
	sr, err := h.stream()
	if err != nil {
		return err
	}
	args, err := h.sendArgs(ctx, pool, o, rel, from, to)
	if err != nil {
		return err
	}
	return sr.RunStream(ctx, nil, w, zfsBinary, args...)
}

// replicationSnapshots returns the tree's skep-repl-<n>, each checked to be
// a replication snapshot of the guest.
func replicationSnapshots(t Tree, guestID string, n int64) ([]Dataset, error) {
	short, err := ReplicationSnapshotName(n)
	if err != nil {
		return nil, err
	}
	list := t.SnapshotsNamed(short)
	for _, s := range list {
		if !IsReplicationSnapshot(s, guestID) {
			return nil, fmt.Errorf("hostops: refusing %s: it is not a replication snapshot of %s", s.Name, guestID)
		}
	}
	return list, nil
}

// hold holds every snapshot of list not yet held.
func (h *host) hold(ctx context.Context, list []Dataset) error {
	for _, s := range list {
		if s.UserRefs > 0 {
			continue
		}
		if _, err := h.run.Run(ctx, zfsBinary, "hold", HoldTag, s.Name); err != nil && !stderrContains(err, "tag already exists") {
			return err
		}
	}
	return nil
}

// release releases Skep's hold of every held snapshot of list. A snapshot
// held only under another tag keeps that hold, and its destroy fails.
func (h *host) release(ctx context.Context, list []Dataset) error {
	for _, s := range list {
		if s.UserRefs == 0 {
			continue
		}
		if _, err := h.run.Run(ctx, zfsBinary, "release", HoldTag, s.Name); err != nil && !stderrContains(err, "no such tag") {
			return err
		}
	}
	return nil
}

// drop releases and destroys the snapshots of list, children first, each by
// its own name (never -R).
func (h *host) drop(ctx context.Context, list []Dataset) error {
	if clones := clonesOf(list); len(clones) > 0 {
		return hasClones(clones)
	}
	if err := h.release(ctx, list); err != nil {
		return err
	}
	for i := len(list) - 1; i >= 0; i-- {
		if _, err := h.run.Run(ctx, zfsBinary, "destroy", list[i].Name); err != nil && !stderrContains(err, "could not find any snapshots") {
			return err
		}
	}
	return nil
}

// HoldReplication implements Replication.
func (h *host) HoldReplication(ctx context.Context, pool string, o Owner, n int64) error {
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return err
	}
	list, err := replicationSnapshots(t, o.ID, n)
	if err != nil {
		return err
	}
	return h.hold(ctx, list)
}

// DropReplication implements Replication.
func (h *host) DropReplication(ctx context.Context, pool string, o Owner, n int64) error {
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return err
	}
	list, err := replicationSnapshots(t, o.ID, n)
	if err != nil {
		return err
	}
	return h.drop(ctx, list)
}

// releaseReplication releases Skep's holds on the guest's replication
// snapshots in list (a delete or a rollback, D20 and D21).
func (h *host) releaseReplication(ctx context.Context, list []Dataset, guestID string) error {
	var mine []Dataset
	for _, s := range list {
		if IsReplicationSnapshot(s, guestID) {
			mine = append(mine, s)
		}
	}
	return h.release(ctx, mine)
}

// EnsureReplicaParent implements Replication.
func (h *host) EnsureReplicaParent(ctx context.Context, pool string) error {
	if _, err := h.conf.ReplicaParent(pool); err != nil {
		return err
	}
	if err := h.zfsLoaded(); err != nil {
		return err
	}
	parent := pool
	for _, part := range strings.Split(h.conf.DatasetRoot, "/") {
		parent += "/" + part
		if err := h.ensureUnlockedDataset(ctx, parent); err != nil {
			return err
		}
	}
	if err := h.ensureUnlockedDataset(ctx, parent+"/replica", "mountpoint=none"); err != nil {
		return err
	}
	return h.ProtectReplicaParent(ctx, pool)
}

// ProtectReplicaParent implements Replication: nothing under the parent
// can then have a mount point, whatever a stream carried (job 1L of the
// fix round, Q2).
func (h *host) ProtectReplicaParent(ctx context.Context, pool string) error {
	parent, err := h.conf.ReplicaParent(pool)
	if err != nil {
		return err
	}
	if err := h.zfsLoaded(); err != nil {
		return err
	}
	if list, err := h.listDatasets(ctx, parent, false); err != nil || len(list) == 0 {
		return err
	}
	out, err := h.run.Run(ctx, zfsBinary, "get", "-H", "-o", "value", "mountpoint", parent)
	if err != nil || strings.TrimSpace(string(out)) == "none" {
		return err
	}
	_, err = h.run.Run(ctx, zfsBinary, "set", "mountpoint=none", parent)
	return err
}

// ReplicaTree implements Replication.
func (h *host) ReplicaTree(ctx context.Context, pool, guestID string, slot ReplicaSlot) (Tree, error) {
	top, err := h.conf.ReplicaDataset(pool, guestID, slot)
	if err != nil {
		return Tree{}, err
	}
	if err := h.zfsLoaded(); err != nil {
		return Tree{}, err
	}
	list, err := h.listDatasets(ctx, top, true)
	if err != nil || len(list) == 0 {
		return Tree{Top: top}, err
	}
	for _, d := range list {
		rel := strings.TrimPrefix(strings.TrimPrefix(d.Name, top), "/")
		if _, err := childName(top, OwnerVM, rel); err != nil || (d.Name != top && !strings.HasPrefix(d.Name, top+"/")) {
			return Tree{}, fmt.Errorf("hostops: refusing %s: it is not a dataset of a replica", d.Name)
		}
		if d.ReplicaOf != guestID {
			return Tree{}, fmt.Errorf("hostops: refusing %s: its %s does not name %s", d.Name, propReplicaOf, guestID)
		}
	}
	snaps, err := h.listSnapshots(ctx, top, true)
	if err != nil {
		return Tree{}, err
	}
	parentsFirst(list)
	return Tree{Top: top, Datasets: list, Snapshots: snaps}, nil
}

// ReplicaContents implements Replication.
func (h *host) ReplicaContents(ctx context.Context, pool, guestID string, slot ReplicaSlot) (Tree, error) {
	top, err := h.conf.ReplicaDataset(pool, guestID, slot)
	if err != nil {
		return Tree{}, err
	}
	if err := h.zfsLoaded(); err != nil {
		return Tree{}, err
	}
	list, err := h.listDatasets(ctx, top, true)
	if err != nil || len(list) == 0 {
		return Tree{Top: top}, err
	}
	snaps, err := h.listSnapshots(ctx, top, true)
	if err != nil {
		return Tree{}, err
	}
	for _, d := range append(slices.Clone(list), snaps...) {
		if d.Name != top && !strings.HasPrefix(d.Name, top+"/") && !strings.HasPrefix(d.Name, top+"@") {
			return Tree{}, fmt.Errorf("hostops: refusing %s: it is not under %s", d.Name, top)
		}
	}
	parentsFirst(list)
	return Tree{Top: top, Datasets: list, Snapshots: snaps}, nil
}

// replicaTop returns a slot's top dataset and whether it exists; one that
// exists must carry skep:replica_of naming the guest, set locally (the
// receive's -o): a descendant only inherits it.
func (h *host) replicaTop(ctx context.Context, pool, guestID string, slot ReplicaSlot) (string, bool, error) {
	top, err := h.conf.ReplicaDataset(pool, guestID, slot)
	if err != nil {
		return "", false, err
	}
	if err := h.zfsLoaded(); err != nil {
		return "", false, err
	}
	if list, err := h.listDatasets(ctx, top, false); err != nil || len(list) == 0 {
		return top, false, err
	}
	out, err := h.run.Run(ctx, zfsBinary, "get", "-H", "-o", "value,source", propReplicaOf, top)
	if err != nil {
		return "", false, err
	}
	if f := strings.Split(strings.TrimSpace(string(out)), "\t"); len(f) != 2 || f[0] != guestID || f[1] != "local" {
		return "", false, fmt.Errorf("hostops: refusing %s: its %s is not set to %s on it", top, propReplicaOf, guestID)
	}
	return top, true, nil
}

// destroyTree releases Skep's holds on every snapshot under name and
// destroys it with its descendants (-r; never -R, never -f).
func (h *host) destroyTree(ctx context.Context, name string) error {
	snaps, err := h.listSnapshots(ctx, name, true)
	if err != nil {
		return err
	}
	if clones := clonesOf(snaps); len(clones) > 0 {
		return hasClones(clones)
	}
	if err := h.release(ctx, snaps); err != nil {
		return err
	}
	_, err = h.run.Run(ctx, zfsBinary, "destroy", "-r", name)
	return err
}

// DestroyReplicaDescendant implements Replication.
func (h *host) DestroyReplicaDescendant(ctx context.Context, pool, guestID, name string) error {
	top, ok, err := h.replicaTop(ctx, pool, guestID, ReplicaMain)
	if err != nil {
		return err
	}
	if !ok || !strings.HasPrefix(name, top+"/") || strings.ContainsAny(name, "@#") {
		return invalid("%q is not a dataset under the replica %s", printable(name), top)
	}
	if list, err := h.listDatasets(ctx, name, false); err != nil || len(list) == 0 {
		return err
	}
	return h.destroyTree(ctx, name)
}

// receiveArgs is B7.3's property set, in the forms the lab's ZFS 2.4.2
// accepted (job 1L, Z2 and Z6): on a volume the filesystem properties are
// refused, and mountpoint, sharenfs and sharesmb do not exist.
func receiveArgs(kind, guestID string) ([]string, error) {
	return receiveArgsWith(kind, propReplicaOf+"="+guestID)
}

// receiveArgsWith is B7.3's property set with the given properties set
// too: the replica's skep:replica_of, or a restored guest's owner
// properties (step 9a-3a, D16).
func receiveArgsWith(kind string, props ...string) ([]string, error) {
	var own []string
	for _, p := range props {
		own = append(own, "-o", p)
	}
	switch kind {
	case "filesystem":
		args := []string{"receive", "-u", "-o", "canmount=off", "-o", "readonly=on", "-o", "exec=off", "-o", "setuid=off", "-o", "devices=off"}
		return append(append(args, own...), "-x", "mountpoint", "-x", "sharenfs", "-x", "sharesmb"), nil
	case "volume":
		return append([]string{"receive", "-u", "-o", "readonly=on", "-o", "volmode=none"}, own...), nil
	}
	return nil, invalid("invalid dataset kind")
}

// Receive implements Replication.
func (h *host) Receive(ctx context.Context, pool, guestID string, slot ReplicaSlot, rel, kind string, r io.Reader) error {
	sr, err := h.stream()
	if err != nil {
		return err
	}
	top, err := h.conf.ReplicaDataset(pool, guestID, slot)
	if err != nil {
		return err
	}
	ds, err := childName(top, OwnerVM, rel)
	if err != nil {
		return err
	}
	if (rel == "") != (kind == "filesystem") {
		return invalid("a replica's top dataset is a filesystem and its disks are volumes")
	}
	args, err := receiveArgs(kind, guestID)
	if err != nil {
		return err
	}
	if err := h.zfsLoaded(); err != nil {
		return err
	}
	if rel != "" {
		// The parent is the replica's own top, already received.
		if t, err := h.ReplicaTree(ctx, pool, guestID, slot); err != nil {
			return err
		} else if len(t.Datasets) == 0 {
			return notFound("replica dataset " + top)
		}
	}
	return sr.RunStream(ctx, r, nil, zfsBinary, append(args, ds)...)
}

// RenameReplica implements Replication.
func (h *host) RenameReplica(ctx context.Context, pool, guestID string, from, to ReplicaSlot) error {
	src, err := h.ReplicaTree(ctx, pool, guestID, from)
	if err != nil {
		return err
	}
	if len(src.Datasets) == 0 {
		return notFound("replica dataset " + src.Top)
	}
	dst, err := h.conf.ReplicaDataset(pool, guestID, to)
	if err != nil {
		return err
	}
	if existing, err := h.listDatasets(ctx, dst, false); err != nil {
		return err
	} else if len(existing) > 0 {
		return fmt.Errorf("hostops: refusing to rename %s: %s exists", src.Top, dst)
	}
	_, err = h.run.Run(ctx, zfsBinary, "rename", src.Top, dst)
	return err
}

func replicaSnapshots(t Tree, n int64) ([]Dataset, error) {
	short, err := ReplicationSnapshotName(n)
	if err != nil {
		return nil, err
	}
	return t.SnapshotsNamed(short), nil
}

// HoldReplica implements Replication.
func (h *host) HoldReplica(ctx context.Context, pool, guestID string, slot ReplicaSlot, n int64) error {
	t, err := h.ReplicaTree(ctx, pool, guestID, slot)
	if err != nil {
		return err
	}
	list, err := replicaSnapshots(t, n)
	if err != nil {
		return err
	}
	if len(list) != len(t.Datasets) || len(list) == 0 {
		return notFound("the replica's snapshot skep-repl-" + strconv.FormatInt(n, 10) + " on every dataset")
	}
	return h.hold(ctx, list)
}

// DropReplicaSnapshot implements Replication.
func (h *host) DropReplicaSnapshot(ctx context.Context, pool, guestID string, slot ReplicaSlot, n int64) error {
	t, err := h.ReplicaTree(ctx, pool, guestID, slot)
	if err != nil {
		return err
	}
	list, err := replicaSnapshots(t, n)
	if err != nil {
		return err
	}
	return h.drop(ctx, list)
}

// RollbackReplica implements Replication.
func (h *host) RollbackReplica(ctx context.Context, pool, guestID, rel string, n int64) error {
	t, err := h.ReplicaTree(ctx, pool, guestID, ReplicaMain)
	if err != nil {
		return err
	}
	ds, err := childName(t.Top, OwnerVM, rel)
	if err != nil {
		return err
	}
	short, err := ReplicationSnapshotName(n)
	if err != nil {
		return err
	}
	for _, s := range t.Snapshots {
		if s.Name == ds+"@"+short {
			// -r destroys this dataset's newer snapshots; never -R. Skep's
			// holds on them are released first (review fix G1); a hold
			// under another tag makes the rollback fail.
			var newer []Dataset
			for _, o := range t.Snapshots {
				if strings.HasPrefix(o.Name, ds+"@") && o.CreateTxg > s.CreateTxg {
					newer = append(newer, o)
				}
			}
			if err := h.release(ctx, newer); err != nil {
				return err
			}
			_, err := h.run.Run(ctx, zfsBinary, "rollback", "-r", s.Name)
			return err
		}
	}
	return notFound("snapshot " + ds + "@" + short)
}

// DestroyReplica implements Replication.
func (h *host) DestroyReplica(ctx context.Context, pool, guestID string, slot ReplicaSlot) error {
	top, ok, err := h.replicaTop(ctx, pool, guestID, slot)
	if err != nil || !ok {
		return err
	}
	return h.destroyTree(ctx, top)
}
