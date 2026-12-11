package hostops

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// Set-aside copies (ADR 0014 A13, amendment 6; step 9a-3b). The rules, on
// top of the package's and the backups':
//
//   - A guest's tree is set aside by one zfs rename of its top dataset to
//     <pool>/<root>/setaside/<guest-id>-<UTC>, children and snapshots (and
//     their holds) with it; then each dataset gets a replica's protection
//     (canmount=off, readonly=on, exec=off, setuid=off, devices=off;
//     volmode=none on volumes). The owner properties stay.
//   - The undo gives the guest's own properties back and renames it back,
//     only when the guest's place is empty.
//   - A copy is destroyed only by DiscardSetAside, the one dataset named,
//     checked to be a child of <root>/setaside whose name parses and whose
//     owner property names the guest: Skep's holds released first, any
//     other hold refused, never destroy -R or -f.

// setAsideTime is the UTC time in a set-aside copy's name.
const setAsideTime = "20060102T150405Z"

var setAsideRE = regexp.MustCompile(`^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})-([0-9]{8}T[0-9]{6}Z)$`)

// SetAsideName is <guest-id>-<UTC as 20261210T160000Z>.
func SetAsideName(guestID string, at time.Time) (string, error) {
	if !ValidID(guestID) {
		return "", invalid("invalid guest ID")
	}
	return guestID + "-" + at.UTC().Format(setAsideTime), nil
}

// ParseSetAsideName returns the guest ID a set-aside copy's name carries.
func ParseSetAsideName(name string) (string, bool) {
	m := setAsideRE.FindStringSubmatch(name)
	if m == nil || !ValidID(m[1]) {
		return "", false
	}
	if _, err := time.Parse(setAsideTime, m[2]); err != nil {
		return "", false
	}
	return m[1], true
}

// setAsideGuest returns the guest of a dataset under a setaside container,
// for the plain text of snapshot_has_clones.
func setAsideGuest(dataset string) (string, bool) {
	_, rest, ok := strings.Cut(dataset, "/setaside/")
	if !ok {
		return "", false
	}
	top, _, _ := strings.Cut(rest, "/")
	return ParseSetAsideName(top)
}

// SetAsideParent is <pool>/<root>/setaside.
func (c Confinement) SetAsideParent(pool string) (string, error) {
	root, err := c.rootDataset(pool)
	if err != nil {
		return "", err
	}
	return root + "/setaside", nil
}

// SetAsideDataset is a copy's top dataset, from a name that parses and
// nothing else.
func (c Confinement) SetAsideDataset(pool, name string) (string, error) {
	if _, ok := ParseSetAsideName(name); !ok {
		return "", invalid("%q is not a set-aside copy's name", printable(name))
	}
	parent, err := c.SetAsideParent(pool)
	if err != nil {
		return "", err
	}
	return parent + "/" + name, nil
}

// copyTree lists a copy's datasets, each checked to be under it, of a shape
// a guest has, and the guest's.
func (h *host) copyTree(ctx context.Context, pool string, o Owner, name string) (string, []Dataset, error) {
	top, err := h.conf.SetAsideDataset(pool, name)
	if err != nil {
		return "", nil, err
	}
	if guest, _ := ParseSetAsideName(name); guest != o.ID {
		return "", nil, invalid("the set-aside copy %s is not of %s %s", name, o.Kind, o.ID)
	}
	if err := h.zfsLoaded(); err != nil {
		return "", nil, err
	}
	list, err := h.listDatasets(ctx, top, true)
	if err != nil || len(list) == 0 {
		return top, nil, err
	}
	if err := checkOwned(top, o, list); err != nil {
		return "", nil, err
	}
	for _, d := range list {
		rel := strings.TrimPrefix(strings.TrimPrefix(d.Name, top), "/")
		if _, err := childName(top, o.Kind, rel); err != nil || (rel == "") != (d.Type == "filesystem") {
			return "", nil, fmt.Errorf("hostops: refusing %s: it is not a dataset of the set-aside %s %s", d.Name, o.Kind, o.ID)
		}
	}
	parentsFirst(list)
	return top, list, nil
}

// SetAsidePlace implements Backup: whether the guest's place and the copy
// each hold a dataset.
func (h *host) SetAsidePlace(ctx context.Context, pool string, o Owner, name string) (guest, copy bool, err error) {
	final, err := h.conf.OwnerDataset(pool, o)
	if err != nil {
		return false, false, err
	}
	_, list, err := h.copyTree(ctx, pool, o, name)
	if err != nil {
		return false, false, err
	}
	have, err := h.listDatasets(ctx, final, false)
	return len(have) > 0, len(list) > 0, err
}

// GuestClones implements Backup: every clone of any snapshot of the guest's
// datasets.
func (h *host) GuestClones(ctx context.Context, pool string, o Owner) ([]string, error) {
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return nil, err
	}
	return clonesOf(t.Snapshots), nil
}

// SetAsideGuest implements Backup: D6 step 4.
func (h *host) SetAsideGuest(ctx context.Context, pool string, o Owner, name string) (string, error) {
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return "", err
	}
	top, have, err := h.copyTree(ctx, pool, o, name)
	if err != nil {
		return "", err
	}
	if len(have) > 0 {
		return "", fmt.Errorf("hostops: refusing to set %s aside: %s exists", t.Top, top)
	}
	parent, err := h.conf.SetAsideParent(pool)
	if err != nil {
		return "", err
	}
	if err := h.ensureUnlockedDataset(ctx, parent, "mountpoint=none"); err != nil {
		return "", err
	}
	if o.Kind == OwnerContainer {
		if err := h.unmountJail(ctx, pool, o.ID, t.Top); err != nil {
			return "", err
		}
	}
	if _, err := h.run.Run(ctx, zfsBinary, "rename", t.Top, top); err != nil {
		return "", err
	}
	return top, h.ProtectSetAside(ctx, pool, o, name)
}

// unmountJail unmounts a stopped jail's root (a leftover devfs first, as
// the jail's delete does); one that is not mounted is left alone.
func (h *host) unmountJail(ctx context.Context, pool, id, ds string) error {
	jail, err := JailName(id)
	if err != nil {
		return err
	}
	if running, err := h.jailExists(ctx, jail); err != nil {
		return err
	} else if running {
		return containerNotStopped(id)
	}
	mounted, _, err := h.mountInfo(ctx, ds)
	if err != nil || !mounted {
		return err
	}
	mp, err := h.jailsMount(ctx, pool)
	if err != nil {
		return err
	}
	if _, err := h.removeLeftoverDevfs(id, filepath.Join(mp, id)); err != nil {
		return err
	}
	_, err = h.run.Run(ctx, zfsBinary, "unmount", ds)
	return err
}

// ProtectSetAside implements Backup: a replica's protection on every
// dataset of the copy (idempotent).
func (h *host) ProtectSetAside(ctx context.Context, pool string, o Owner, name string) error {
	_, list, err := h.copyTree(ctx, pool, o, name)
	if err != nil {
		return err
	}
	for _, d := range list {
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
	return nil
}

// guestProps sets a guest's own properties on each dataset of list, as a
// create leaves them (FinishRestore's set).
func (h *host) guestProps(ctx context.Context, kind string, list []Dataset) error {
	for _, d := range list {
		var cmds [][]string
		switch {
		case d.Type == "volume":
			cmds = [][]string{{"set", "volmode=dev"}, {"inherit", "readonly"}}
		case kind == OwnerContainer:
			cmds = [][]string{{"inherit", "exec"}, {"inherit", "setuid"}, {"inherit", "devices"}, {"set", "readonly=off"}, {"set", "canmount=on"}}
		default:
			cmds = [][]string{{"inherit", "exec"}, {"inherit", "setuid"}, {"inherit", "devices"}, {"inherit", "readonly"}}
		}
		for _, c := range cmds {
			if _, err := h.run.Run(ctx, zfsBinary, append(c, d.Name)...); err != nil {
				return err
			}
		}
	}
	return nil
}

// UndoSetAside implements Backup: D7's undo, only into an empty place.
func (h *host) UndoSetAside(ctx context.Context, pool string, o Owner, name string) error {
	final, err := h.conf.OwnerDataset(pool, o)
	if err != nil {
		return err
	}
	top, list, err := h.copyTree(ctx, pool, o, name)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return notFound("the set-aside copy " + top)
	}
	if have, err := h.listDatasets(ctx, final, false); err != nil {
		return err
	} else if len(have) > 0 {
		return fmt.Errorf("hostops: refusing to rename %s back: %s exists", top, final)
	}
	if err := h.guestProps(ctx, o.Kind, list); err != nil {
		return err
	}
	if _, err := h.run.Run(ctx, zfsBinary, "rename", top, final); err != nil {
		return err
	}
	return h.MountGuest(ctx, pool, o)
}

// MountGuest implements Backup: a jail's root mounted where it belongs; a
// VM has nothing to mount.
func (h *host) MountGuest(ctx context.Context, pool string, o Owner) error {
	if o.Kind != OwnerContainer {
		return nil
	}
	final, err := h.conf.OwnerDataset(pool, o)
	if err != nil {
		return err
	}
	mp, err := h.jailsMount(ctx, pool)
	if err != nil {
		return err
	}
	mounted, got, err := h.mountInfo(ctx, final)
	if err == nil && !mounted {
		_, err = h.run.Run(ctx, zfsBinary, "mount", final)
		if err == nil {
			mounted, got, err = h.mountInfo(ctx, final)
		}
	}
	if err != nil {
		return err
	}
	if want := filepath.Join(mp, o.ID); !mounted || got != want {
		return storageUnavailable("the jail dataset " + final + " is not mounted at " + want)
	}
	return nil
}

// DiscardSetAside implements Backup: D17. It returns the snapshots whose
// Skep hold it released.
func (h *host) DiscardSetAside(ctx context.Context, pool string, o Owner, name string) ([]string, error) {
	top, list, err := h.copyTree(ctx, pool, o, name)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, notFound("the set-aside copy " + top)
	}
	snaps, err := h.listSnapshots(ctx, top, true)
	if err != nil {
		return nil, err
	}
	if clones := clonesOf(snaps); len(clones) > 0 {
		return nil, models.SetAsideRefused(models.ReasonHasClones, "a clone depends on a snapshot of the set-aside copy "+top+
			" ("+strings.Join(clones, ", ")+"); delete it first", map[string]any{"clones": clones, "dataset": top})
	}
	var held []Dataset
	for _, s := range snaps {
		if s.UserRefs == 0 {
			continue
		}
		out, err := h.run.Run(ctx, zfsBinary, "holds", "-H", s.Name)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if f := strings.Split(line, "\t"); len(f) >= 2 && f[1] != HoldTag {
				return nil, models.SetAsideRefused(models.ReasonHeld, "the snapshot "+s.Name+" has a hold "+printable(f[1])+
					" that Skep did not take; release it first", map[string]any{"snapshot": s.Name, "tag": printable(f[1]), "dataset": top})
			}
		}
		held = append(held, s)
	}
	if err := h.release(ctx, held); err != nil {
		return nil, err
	}
	released := []string{}
	for _, s := range held {
		released = append(released, s.Name)
	}
	_, err = h.run.Run(ctx, zfsBinary, "destroy", "-r", top)
	return released, err
}

// SetAsideUsed implements Backup: the copy's used, in bytes.
func (h *host) SetAsideUsed(ctx context.Context, pool, name string) (int64, error) {
	top, err := h.conf.SetAsideDataset(pool, name)
	if err != nil {
		return 0, err
	}
	if err := h.zfsLoaded(); err != nil {
		return 0, err
	}
	out, err := h.run.Run(ctx, zfsBinary, "get", "-H", "-p", "-o", "value", "used", top)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
}
