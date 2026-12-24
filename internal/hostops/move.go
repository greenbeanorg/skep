package hostops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/greenbeanorg/skep/pkg/models"
)

// A planned move's ZFS side (ADR 0014 B11, amendment 9; step 9b-1a). The
// rules, on top of replication's:
//
//   - A move destroys no dataset. The only snapshots it destroys are Skep's
//     replication snapshots of the guest and, when the operator asked, the
//     guest's other snapshots on the old owner; each by its own name.
//   - A tree is renamed only into an empty place.
//   - Every step can be repeated: each function finds the tree in either of
//     its two places and does what is left.

// Moves is the ZFS side of a move.
type Moves interface {
	// MovePlaces reports whether the guest's place and each of the
	// replica's three slots hold a dataset. It reads names only.
	MovePlaces(ctx context.Context, pool string, o Owner) (MovePlaces, error)
	// MoveSnapshots lists the snapshots of the guest's tree that are not
	// Skep's replication snapshots of the guest, each with its clones and
	// the tags of holds Skep did not take (D12).
	MoveSnapshots(ctx context.Context, pool string, o Owner) ([]MoveSnapshot, error)
	// CheckGuestParent refuses (parent_unusable) a dataset the guest would
	// go under that exists and cannot take its replica: its key is not
	// loaded, it is encrypted and the replica is not (ZFS refuses the
	// rename), or CheckJailsParent refuses it. A missing one is fine: the
	// activation makes it (review fix F1).
	CheckGuestParent(ctx context.Context, pool string, o Owner) error
	// GuestToReplica is D19 steps 3 to 5 on the old owner. The guest must
	// be stopped. Snapshots other than base are destroyed (the guest's own
	// only when discard is set: otherwise it refuses and changes nothing
	// more); the tree gets a replica's protection and skep:replica_of, its
	// disk quota is removed, it is renamed to replica/<id>, its owner
	// properties are removed and every dataset is rolled back to base.
	GuestToReplica(ctx context.Context, pool string, o Owner, base int64, discard bool) error
	// ReplicaToGuest is D16 steps 3 to 5 on the new owner: replication
	// snapshots other than base dropped, the guest's own properties and its
	// owner properties set (disks names each disk dataset's new disk ID, by
	// its name relative to the top), skep:replication set on base's
	// snapshot of every dataset, the rename into the guest's place, and
	// skep:replica_of removed; a jail is mounted. The dataset it goes
	// under must exist (PrepareRestore makes it).
	ReplicaToGuest(ctx context.Context, pool string, o Owner, base int64, disks map[string]string) error
}

// MovePlaces is where a guest's tree is on this node.
type MovePlaces struct {
	Guest, Replica, Next, Old bool
}

// MoveSnapshot is one snapshot of a tree a move would destroy.
type MoveSnapshot struct {
	Name        string
	Clones      []string
	ForeignHold string
}

func (h *host) MovePlaces(ctx context.Context, pool string, o Owner) (MovePlaces, error) {
	var p MovePlaces
	final, err := h.conf.OwnerDataset(pool, o)
	if err != nil {
		return p, err
	}
	if err := h.zfsLoaded(); err != nil {
		return p, err
	}
	for _, c := range []struct {
		slot ReplicaSlot
		set  *bool
	}{{ReplicaMain, &p.Replica}, {ReplicaNext, &p.Next}, {ReplicaOld, &p.Old}} {
		top, err := h.conf.ReplicaDataset(pool, o.ID, c.slot)
		if err != nil {
			return p, err
		}
		list, err := h.listDatasets(ctx, top, false)
		if err != nil {
			return p, err
		}
		*c.set = len(list) > 0
	}
	list, err := h.listDatasets(ctx, final, false)
	p.Guest = len(list) > 0
	return p, err
}

func (h *host) CheckGuestParent(ctx context.Context, pool string, o Owner) error {
	final, err := h.conf.OwnerDataset(pool, o)
	if err != nil {
		return err
	}
	rep, err := h.conf.ReplicaDataset(pool, o.ID, ReplicaMain)
	if err != nil {
		return err
	}
	if err := h.zfsLoaded(); err != nil {
		return err
	}
	replica, err := h.listDatasets(ctx, rep, false)
	if err != nil {
		return err
	}
	unusable := func(name, why string) error {
		return models.ActivationRefused(models.ReasonParentUnusable, "the guest cannot be put under "+name+" on this node: "+why,
			map[string]any{"dataset": name})
	}
	encrypted := func(l []Dataset) bool { return len(l) > 0 && l[0].Encryption != "" && l[0].Encryption != "off" }
	parent, name := final[:strings.LastIndex(final, "/")], pool
	for _, part := range strings.Split(strings.TrimPrefix(parent, pool+"/"), "/") {
		name += "/" + part
		list, err := h.listDatasets(ctx, name, false)
		if err != nil || len(list) == 0 {
			return err
		}
		if err := checkUnlocked(list); err != nil {
			return unusable(name, err.Error())
		}
		if name == parent && encrypted(list) && !encrypted(replica) {
			return unusable(name, "it is encrypted and the replica is not")
		}
	}
	if o.Kind == OwnerContainer {
		var me *models.Error
		if err := h.CheckJailsParent(ctx, pool); errors.As(err, &me) {
			return unusable(parent, me.Message)
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (h *host) MoveSnapshots(ctx context.Context, pool string, o Owner) ([]MoveSnapshot, error) {
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return nil, err
	}
	return h.foreignSnapshots(ctx, t, o.ID)
}

// foreignSnapshots is every snapshot of t that is not a replication
// snapshot of the guest.
func (h *host) foreignSnapshots(ctx context.Context, t Tree, guestID string) ([]MoveSnapshot, error) {
	out := []MoveSnapshot{}
	for _, s := range t.Snapshots {
		if IsReplicationSnapshot(s, guestID) {
			continue
		}
		m := MoveSnapshot{Name: s.Name, Clones: s.Clones}
		if s.UserRefs > 0 {
			tag, err := h.foreignHold(ctx, s.Name)
			if err != nil {
				return nil, err
			}
			m.ForeignHold = tag
		}
		out = append(out, m)
	}
	return out, nil
}

// foreignHold returns the tag of a hold on snap that Skep did not take, or
// "" (zfs holds -H: name, tag, time, tab-separated).
func (h *host) foreignHold(ctx context.Context, snap string) (string, error) {
	out, err := h.run.Run(ctx, zfsBinary, "holds", "-H", snap)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if f := strings.Split(line, "\t"); len(f) >= 2 && f[1] != HoldTag {
			return printable(f[1]), nil
		}
	}
	return "", nil
}

func (h *host) GuestToReplica(ctx context.Context, pool string, o Owner, base int64, discard bool) error {
	short, err := ReplicationSnapshotName(base)
	if err != nil {
		return err
	}
	places, err := h.MovePlaces(ctx, pool, o)
	if err != nil {
		return err
	}
	switch {
	case places.Guest && places.Replica:
		return fmt.Errorf("hostops: refusing to convert %s %s: both its place and replica/%s hold a dataset", o.Kind, o.ID, o.ID)
	case places.Guest:
		if err := h.guestToReplicaPlace(ctx, pool, o, short, discard); err != nil {
			return err
		}
	case !places.Replica:
		return notFound("the datasets of " + o.Kind + " " + o.ID)
	}
	// In the replica's place: the owner properties go, then the rollback.
	t, err := h.ReplicaTree(ctx, pool, o.ID, ReplicaMain)
	if err != nil {
		return err
	}
	for _, d := range t.Datasets {
		for _, p := range []string{ownerPlaces[o.Kind].prop, propDiskID} {
			if _, err := h.run.Run(ctx, zfsBinary, "inherit", p, d.Name); err != nil {
				return err
			}
		}
	}
	for _, d := range t.Datasets {
		if err := h.RollbackReplica(ctx, pool, o.ID, t.Rel(d.Name), base); err != nil {
			return err
		}
	}
	return nil
}

// guestToReplicaPlace is D19 steps 3 and 4 while the tree is in the
// guest's place.
func (h *host) guestToReplicaPlace(ctx context.Context, pool string, o Owner, short string, discard bool) error {
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return err
	}
	for _, d := range t.Datasets {
		if !slices.ContainsFunc(t.Snapshots, func(s Dataset) bool { return s.Name == d.Name+"@"+short }) {
			return fmt.Errorf("hostops: refusing to convert %s: %s has no @%s", t.Top, d.Name, short)
		}
	}
	if o.Kind == OwnerContainer {
		if err := h.unmountJail(ctx, pool, o.ID, t.Top); err != nil {
			return err
		}
	}
	// Snapshots other than the base, each by its own name.
	var drop []Dataset
	for _, s := range t.Snapshots {
		if strings.HasSuffix(s.Name, "@"+short) {
			continue
		}
		if !IsReplicationSnapshot(s, o.ID) {
			if !discard {
				return models.MoveRefused(models.ReasonHasSnapshots, "the snapshot "+s.Name+" would be lost by the move; "+
					"the move was asked without discarding snapshots", map[string]any{"snapshot": s.Name})
			}
			if len(s.Clones) > 0 {
				return models.MoveRefused(models.ReasonHasClones, "a clone depends on "+s.Name, map[string]any{"snapshot": s.Name})
			}
			if s.UserRefs > 0 {
				tag, err := h.foreignHold(ctx, s.Name)
				if err != nil {
					return err
				}
				if tag != "" {
					return models.MoveRefused(models.ReasonHeld, "the snapshot "+s.Name+" has a hold "+tag+" that Skep did not take",
						map[string]any{"snapshot": s.Name, "tag": tag})
				}
			}
		}
		drop = append(drop, s)
	}
	if err := h.drop(ctx, drop); err != nil {
		return err
	}
	// A replica's protection, skep:replica_of, no disk quota.
	for _, d := range t.Datasets {
		props := []string{"canmount=off", "readonly=on", "exec=off", "setuid=off", "devices=off"}
		if d.Type == "volume" {
			props = []string{"readonly=on", "volmode=none"}
		}
		for _, p := range props {
			if _, err := h.run.Run(ctx, zfsBinary, "set", p, d.Name); err != nil {
				return err
			}
		}
	}
	if _, err := h.run.Run(ctx, zfsBinary, "set", propReplicaOf+"="+o.ID, t.Top); err != nil {
		return err
	}
	if o.Kind == OwnerContainer {
		if _, err := h.run.Run(ctx, zfsBinary, "set", "refquota=none", t.Top); err != nil {
			return err
		}
	}
	if err := h.EnsureReplicaParent(ctx, pool); err != nil {
		return err
	}
	dest, err := h.conf.ReplicaDataset(pool, o.ID, ReplicaMain)
	if err != nil {
		return err
	}
	if have, err := h.listDatasets(ctx, dest, false); err != nil {
		return err
	} else if len(have) > 0 {
		return fmt.Errorf("hostops: refusing to rename %s: %s exists", t.Top, dest)
	}
	_, err = h.run.Run(ctx, zfsBinary, "rename", t.Top, dest)
	return err
}

func (h *host) ReplicaToGuest(ctx context.Context, pool string, o Owner, base int64, disks map[string]string) error {
	short, err := ReplicationSnapshotName(base)
	if err != nil {
		return err
	}
	places, err := h.MovePlaces(ctx, pool, o)
	if err != nil {
		return err
	}
	final, err := h.conf.OwnerDataset(pool, o)
	if err != nil {
		return err
	}
	switch {
	case places.Guest && places.Replica:
		return fmt.Errorf("hostops: refusing to activate %s %s: both its place and replica/%s hold a dataset", o.Kind, o.ID, o.ID)
	case places.Replica:
		t, err := h.ReplicaTree(ctx, pool, o.ID, ReplicaMain)
		if err != nil {
			return err
		}
		var drop []Dataset
		for _, s := range t.Snapshots {
			if strings.HasSuffix(s.Name, "@"+short) {
				continue
			}
			if _, ok := ParseReplicationName(s.Name[strings.Index(s.Name, "@")+1:]); !ok {
				return fmt.Errorf("hostops: refusing to activate %s: it has a snapshot %s that is not Skep's", t.Top, s.Name)
			}
			drop = append(drop, s)
		}
		if err := h.drop(ctx, drop); err != nil {
			return err
		}
		if err := h.guestProps(ctx, o.Kind, t.Datasets); err != nil {
			return err
		}
		for _, d := range t.Datasets {
			rel := t.Rel(d.Name)
			props, err := ownerProps(o, rel, disks[rel])
			if err != nil {
				return err
			}
			for _, p := range props {
				if _, err := h.run.Run(ctx, zfsBinary, "set", p, d.Name); err != nil {
					return err
				}
			}
			if _, err := h.run.Run(ctx, zfsBinary, "set", propReplication+"="+o.ID, d.Name+"@"+short); err != nil {
				return err
			}
		}
		if _, err := h.run.Run(ctx, zfsBinary, "rename", t.Top, final); err != nil {
			return err
		}
	case !places.Guest:
		return notFound("the replica of " + o.Kind + " " + o.ID)
	}
	// In the guest's place: skep:replica_of goes, a jail is mounted.
	list, err := h.listDatasets(ctx, final, false)
	if err != nil {
		return err
	}
	if len(list) == 1 && list[0].ReplicaOf != "" {
		if _, err := h.run.Run(ctx, zfsBinary, "inherit", propReplicaOf, final); err != nil {
			return err
		}
	}
	if _, err := h.ReplicationTree(ctx, pool, o); err != nil {
		return err
	}
	return h.MountGuest(ctx, pool, o)
}
