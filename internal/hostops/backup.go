package hostops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/greenbeanorg/skep/pkg/models"
)

// Guest backups (ADR 0014 B12, amendment 5; step 9a-3a). The rules, on top
// of the package's and replication's:
//
//   - The owner's commands take dataset names only from OwnerDataset; a
//     backup snapshot is <top>@skep-backup-<backup-id>, taken recursively
//     with skep:backup naming the guest, and destroyed by its own names,
//     each checked.
//   - A restore receives only into <OwnerDataset>.restoring-<task-id> and
//     its disk<slot> children, with B7.3's properties (receiveArgsWith)
//     and the new guest's owner properties, then sets the guest's own
//     properties, destroys the backup snapshot each receive made, and
//     renames it into place. Nothing else is received.
//   - Never zfs receive -F or -s, never zfs send -R, -p, -c or -i, never
//     zfs destroy -R, never zfs promote.

// BackupPrefix starts every backup snapshot's name: skep-backup-<id>.
const BackupPrefix = "skep-backup-"

// propBackup names the guest on its backup snapshots.
const propBackup = "skep:backup"

// restoringPart separates a restored guest's dataset name from the
// restore's task ID while it is received.
const restoringPart = ".restoring-"

var restoringRE = regexp.MustCompile(`^([0-9a-f-]{36})` + regexp.QuoteMeta(restoringPart) + `([0-9a-f-]{36})$`)

// Backup is the ZFS and file side of backups.
type Backup interface {
	// BackupTree lists the guest's datasets and snapshots, as
	// ReplicationTree does.
	BackupTree(ctx context.Context, pool string, o Owner) (Tree, error)
	// TakeBackupSnapshot takes <top>@skep-backup-<id> recursively.
	TakeBackupSnapshot(ctx context.Context, pool string, o Owner, backupID string) error
	// BackupSendSize is zfs send -nP of one dataset's backup snapshot.
	BackupSendSize(ctx context.Context, pool string, o Owner, rel, backupID string) (int64, error)
	// BackupSend writes that full stream to w.
	BackupSend(ctx context.Context, pool string, o Owner, rel, backupID string, w io.Writer) error
	// DropBackupSnapshot destroys the guest's backup snapshot; one that is
	// gone is not an error.
	DropBackupSnapshot(ctx context.Context, pool string, o Owner, backupID string) error
	// SweepBackupSnapshots destroys every backup snapshot in the pool
	// whose backup keep does not keep, and names what it destroyed; one
	// it cannot destroy is named in the joined error and the rest go on.
	SweepBackupSnapshots(ctx context.Context, pool string, keep func(backupID string) bool) ([]string, error)

	// PrepareRestore makes the parent datasets a restored guest of the
	// kind needs, as a create does.
	PrepareRestore(ctx context.Context, pool, kind string) error
	// ReceiveRestoring receives one dataset's stream into the restore's
	// temporary tree (rel "" or "disk<slot>"; kind "filesystem" or
	// "volume"; diskID for a volume).
	ReceiveRestoring(ctx context.Context, pool string, o Owner, taskID, rel, kind, diskID string, r io.Reader) error
	// DropRestoringSnapshots destroys the backup snapshot each receive
	// made on the restore's temporary tree, children first, each by its
	// own name; one that is gone is not an error (review fix K1).
	DropRestoringSnapshots(ctx context.Context, pool string, o Owner, taskID, backupID string) error
	// ReceiveOver is ReceiveRestoring for a restore over the original: the
	// guest's own dataset must exist beside the temporary tree.
	ReceiveOver(ctx context.Context, pool string, o Owner, taskID, rel, kind, diskID string, r io.Reader) error
	// FinishRestore sets the guest's own properties on the temporary tree
	// and renames it into place; a jail is mounted.
	FinishRestore(ctx context.Context, pool string, o Owner, taskID string) ([]Dataset, error)
	// DestroyRestoring destroys the restore's temporary tree; one that is
	// gone is not an error.
	DestroyRestoring(ctx context.Context, pool string, o Owner, taskID string) error
	// SweepRestoring destroys every temporary tree in the pool whose task
	// keep does not keep, and names what it destroyed.
	SweepRestoring(ctx context.Context, pool string, keep func(taskID string) bool) ([]string, error)
	// WriteVMVars writes a VM's UEFI variable store, durably, mode 0600.
	WriteVMVars(vmID string, data []byte) error
	// RootMounts lists the mount points of every mounted dataset under
	// each allow-listed pool's <root>.
	RootMounts(ctx context.Context) ([]string, error)

	// Set-aside copies (amendment 6, setaside.go). SetAsidePlace says
	// whether the guest's place and the copy name each hold a dataset.
	SetAsidePlace(ctx context.Context, pool string, o Owner, name string) (guest, copy bool, err error)
	// GuestClones names every clone of a snapshot of the guest's datasets.
	GuestClones(ctx context.Context, pool string, o Owner) ([]string, error)
	// SetAsideGuest renames the stopped guest's tree to the copy's name
	// (a jail unmounted first) and protects it; it returns the dataset.
	SetAsideGuest(ctx context.Context, pool string, o Owner, name string) (string, error)
	// ProtectSetAside sets a replica's protection on the copy again.
	ProtectSetAside(ctx context.Context, pool string, o Owner, name string) error
	// UndoSetAside gives the copy the guest's own properties and renames
	// it back into the guest's empty place; a jail is mounted.
	UndoSetAside(ctx context.Context, pool string, o Owner, name string) error
	// MountGuest mounts a jail's root where it belongs.
	MountGuest(ctx context.Context, pool string, o Owner) error
	// DiscardSetAside destroys the copy: Skep's holds released first,
	// another hold refused (held), a clone refused (has_clones).
	DiscardSetAside(ctx context.Context, pool string, o Owner, name string) ([]string, error)
	// SetAsideUsed is the copy's used, in bytes.
	SetAsideUsed(ctx context.Context, pool, name string) (int64, error)
}

// BackupSnapshotName is skep-backup-<id>.
func BackupSnapshotName(backupID string) (string, error) {
	if !ValidID(backupID) {
		return "", invalid("invalid backup ID")
	}
	return BackupPrefix + backupID, nil
}

// IsBackupSnapshot reports whether d is named as a backup snapshot and is
// not a user snapshot: the guest's while a backup runs (step 9a-3a, D11).
func IsBackupSnapshot(d Dataset) bool {
	_, short, ok := strings.Cut(d.Name, "@")
	id, isBackup := strings.CutPrefix(short, BackupPrefix)
	return ok && isBackup && ValidID(id) && d.SnapshotID == ""
}

// BackupTree implements Backup.
func (h *host) BackupTree(ctx context.Context, pool string, o Owner) (Tree, error) {
	return h.ReplicationTree(ctx, pool, o)
}

// TakeBackupSnapshot implements Backup: one command, so every dataset's
// snapshot is in the same transaction group.
func (h *host) TakeBackupSnapshot(ctx context.Context, pool string, o Owner, backupID string) error {
	short, err := BackupSnapshotName(backupID)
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
	_, err = h.run.Run(ctx, zfsBinary, "snapshot", "-r", "-o", propBackup+"="+o.ID, t.Top+"@"+short)
	return err
}

// backupSnapshot is one dataset's backup snapshot, checked to exist.
func (h *host) backupSnapshot(ctx context.Context, pool string, o Owner, rel, backupID string) (string, error) {
	short, err := BackupSnapshotName(backupID)
	if err != nil {
		return "", err
	}
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return "", err
	}
	ds, err := childName(t.Top, o.Kind, rel)
	if err != nil {
		return "", err
	}
	for _, s := range t.Snapshots {
		if s.Name == ds+"@"+short && IsBackupSnapshot(s) {
			return s.Name, nil
		}
	}
	return "", notFound("snapshot " + ds + "@" + short)
}

// BackupSendSize implements Backup.
func (h *host) BackupSendSize(ctx context.Context, pool string, o Owner, rel, backupID string) (int64, error) {
	name, err := h.backupSnapshot(ctx, pool, o, rel, backupID)
	if err != nil {
		return 0, err
	}
	out, err := h.run.Run(ctx, zfsBinary, "send", "-n", "-P", name)
	if err != nil {
		return 0, err
	}
	return parseSendSize(out)
}

// BackupSend implements Backup: a full stream, no -c, -R, -p or -i.
func (h *host) BackupSend(ctx context.Context, pool string, o Owner, rel, backupID string, w io.Writer) error {
	sr, err := h.stream()
	if err != nil {
		return err
	}
	name, err := h.backupSnapshot(ctx, pool, o, rel, backupID)
	if err != nil {
		return err
	}
	return sr.RunStream(ctx, nil, w, zfsBinary, "send", name)
}

// checkBackupProp refuses a snapshot whose skep:backup does not name the
// guest.
func (h *host) checkBackupProp(ctx context.Context, name, guestID string) error {
	out, err := h.run.Run(ctx, zfsBinary, "get", "-H", "-o", "value", propBackup, name)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(out)) != guestID {
		return fmt.Errorf("hostops: refusing %s: its %s does not name %s", name, propBackup, guestID)
	}
	return nil
}

// DropBackupSnapshot implements Backup: children first, each by its own
// name and checked.
func (h *host) DropBackupSnapshot(ctx context.Context, pool string, o Owner, backupID string) error {
	short, err := BackupSnapshotName(backupID)
	if err != nil {
		return err
	}
	t, err := h.ReplicationTree(ctx, pool, o)
	if err != nil {
		return err
	}
	list := t.SnapshotsNamed(short)
	if clones := clonesOf(list); len(clones) > 0 {
		return hasClones(clones)
	}
	for i := len(list) - 1; i >= 0; i-- {
		if !IsBackupSnapshot(list[i]) {
			return fmt.Errorf("hostops: refusing %s: it is a user snapshot", list[i].Name)
		}
		if err := h.checkBackupProp(ctx, list[i].Name, o.ID); err != nil {
			return err
		}
		if _, err := h.run.Run(ctx, zfsBinary, "destroy", list[i].Name); err != nil && !stderrContains(err, "could not find any snapshots") {
			return err
		}
	}
	return nil
}

// ownerParents are <root>/vm and <root>/jail with the owner kind each
// holds.
func (h *host) ownerParents(pool string) (map[string]string, error) {
	root, err := h.conf.rootDataset(pool)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for kind, place := range ownerPlaces {
		out[root+"/"+place.dir] = kind
	}
	return out, nil
}

// SweepBackupSnapshots implements Backup.
func (h *host) SweepBackupSnapshots(ctx context.Context, pool string, keep func(string) bool) ([]string, error) {
	parents, err := h.ownerParents(pool)
	if err != nil {
		return nil, err
	}
	if err := h.zfsLoaded(); err != nil {
		return nil, err
	}
	// One snapshot that cannot be destroyed (the property check refuses
	// it, or the destroy fails) does not stop the others (review fix K2).
	var done []string
	var errs []error
	for parent, kind := range parents {
		snaps, err := h.listSnapshots(ctx, parent, true)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		seen := map[string]bool{}
		for _, s := range snaps {
			base, short, _ := strings.Cut(s.Name, "@")
			id, _ := strings.CutPrefix(short, BackupPrefix)
			guest, _, _ := strings.Cut(strings.TrimPrefix(base, parent+"/"), "/")
			if !IsBackupSnapshot(s) || !ValidID(guest) || seen[guest+id] || keep(id) {
				continue
			}
			seen[guest+id] = true
			if err := h.DropBackupSnapshot(ctx, pool, Owner{Kind: kind, ID: guest}, id); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", parent+"/"+guest+"@"+short, err))
				continue
			}
			done = append(done, parent+"/"+guest+"@"+short)
		}
	}
	return done, errors.Join(errs...)
}

// restoringTop is <OwnerDataset>.restoring-<task-id>.
func (h *host) restoringTop(pool string, o Owner, taskID string) (string, string, error) {
	final, err := h.conf.OwnerDataset(pool, o)
	if err != nil {
		return "", "", err
	}
	if !ValidID(taskID) {
		return "", "", invalid("invalid task ID")
	}
	return final + restoringPart + taskID, final, nil
}

// ownerProps are the properties that say a dataset is the guest's.
func ownerProps(o Owner, rel, diskID string) ([]string, error) {
	props := []string{ownerPlaces[o.Kind].prop + "=" + o.ID}
	if rel != "" {
		if !ValidID(diskID) {
			return nil, invalid("invalid disk ID")
		}
		props = append(props, propDiskID+"="+diskID)
	}
	return props, nil
}

// PrepareRestore implements Backup.
func (h *host) PrepareRestore(ctx context.Context, pool, kind string) error {
	if kind == OwnerContainer {
		return h.EnsureJailsParent(ctx, pool)
	}
	root, err := h.conf.rootDataset(pool)
	if err != nil {
		return err
	}
	if err := h.zfsLoaded(); err != nil {
		return err
	}
	parent := pool
	for _, part := range append(strings.Split(strings.TrimPrefix(root, pool+"/"), "/"), "vm") {
		parent += "/" + part
		if err := h.ensureUnlockedDataset(ctx, parent); err != nil {
			return err
		}
	}
	return nil
}

// ReceiveRestoring implements Backup.
func (h *host) ReceiveRestoring(ctx context.Context, pool string, o Owner, taskID, rel, kind, diskID string, r io.Reader) error {
	return h.receiveRestoring(ctx, pool, o, taskID, rel, kind, diskID, r, false)
}

// ReceiveOver implements Backup.
func (h *host) ReceiveOver(ctx context.Context, pool string, o Owner, taskID, rel, kind, diskID string, r io.Reader) error {
	return h.receiveRestoring(ctx, pool, o, taskID, rel, kind, diskID, r, true)
}

// receiveRestoring receives one part into the temporary tree; over says
// that the guest's own dataset must exist (a restore over the original),
// else it must not.
func (h *host) receiveRestoring(ctx context.Context, pool string, o Owner, taskID, rel, kind, diskID string, r io.Reader, over bool) error {
	sr, err := h.stream()
	if err != nil {
		return err
	}
	top, final, err := h.restoringTop(pool, o, taskID)
	if err != nil {
		return err
	}
	ds, err := childName(top, o.Kind, rel)
	if err != nil {
		return err
	}
	if (rel == "") != (kind == "filesystem") {
		return invalid("a guest's top dataset is a filesystem and its disks are volumes")
	}
	props, err := ownerProps(o, rel, diskID)
	if err != nil {
		return err
	}
	args, err := receiveArgsWith(kind, props...)
	if err != nil {
		return err
	}
	if err := h.zfsLoaded(); err != nil {
		return err
	}
	if list, err := h.listDatasets(ctx, final, false); err != nil {
		return err
	} else if over && len(list) == 0 {
		return fmt.Errorf("hostops: refusing to receive into %s: the guest's %s does not exist", ds, final)
	} else if !over && len(list) > 0 {
		return fmt.Errorf("hostops: refusing to receive into %s: %s exists", ds, final)
	}
	if list, err := h.listDatasets(ctx, ds, false); err != nil {
		return err
	} else if len(list) > 0 {
		return fmt.Errorf("hostops: refusing to receive into %s: %s exists", ds, ds)
	}
	if rel != "" {
		if _, err := h.restoringTree(ctx, top, o, false); err != nil {
			return err
		}
	}
	return sr.RunStream(ctx, r, nil, zfsBinary, append(args, ds)...)
}

// restoringTree lists the temporary tree, each dataset checked to be under
// it and the guest's; complete also checks the shapes a guest has.
func (h *host) restoringTree(ctx context.Context, top string, o Owner, complete bool) ([]Dataset, error) {
	list, err := h.listDatasets(ctx, top, true)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, notFound("dataset " + top)
	}
	for _, d := range list {
		rel := strings.TrimPrefix(strings.TrimPrefix(d.Name, top), "/")
		if _, err := childName(top, o.Kind, rel); err != nil || (d.Name != top && !strings.HasPrefix(d.Name, top+"/")) || ownerProp(o.Kind, d) != o.ID {
			return nil, fmt.Errorf("hostops: refusing %s: it is not a dataset of the restored %s %s", d.Name, o.Kind, o.ID)
		}
		if complete && (rel == "") != (d.Type == "filesystem") {
			return nil, fmt.Errorf("hostops: refusing %s: a guest's top is a filesystem and its disks are volumes", d.Name)
		}
	}
	parentsFirst(list)
	return list, nil
}

// restoringSnapshot checks that name is the snapshot @short of top or of
// a dataset a guest of the kind has under it: nothing outside the
// restore's temporary tree is destroyed.
func restoringSnapshot(top, kind, name, short string) error {
	ds, got, ok := strings.Cut(name, "@")
	rel, under := strings.CutPrefix(ds, top+"/")
	if ds == top {
		rel, under = "", true
	}
	if _, err := childName(top, kind, rel); !ok || !under || got != short || err != nil {
		return fmt.Errorf("hostops: refusing %s: it is not the snapshot @%s of a dataset under %s", printable(name), short, top)
	}
	return nil
}

func datasetOf(name string) string {
	ds, _, _ := strings.Cut(name, "@")
	return ds
}

// DropRestoringSnapshots implements Backup: a full stream brings its
// snapshot, which the restored guest must not keep. Never -r, -R or -f.
func (h *host) DropRestoringSnapshots(ctx context.Context, pool string, o Owner, taskID, backupID string) error {
	short, err := BackupSnapshotName(backupID)
	if err != nil {
		return err
	}
	top, _, err := h.restoringTop(pool, o, taskID)
	if err != nil {
		return err
	}
	if err := h.zfsLoaded(); err != nil {
		return err
	}
	if _, err := h.restoringTree(ctx, top, o, false); err != nil {
		return err
	}
	snaps, err := h.listSnapshots(ctx, top, true)
	if err != nil {
		return err
	}
	for _, sn := range snaps {
		if err := restoringSnapshot(top, o.Kind, sn.Name, short); err != nil {
			return err
		}
	}
	// Children first: by dataset name, the parent sorts before its
	// children ("@" sorts after "/" in the snapshot's full name).
	sort.SliceStable(snaps, func(i, j int) bool { return datasetOf(snaps[i].Name) > datasetOf(snaps[j].Name) })
	for i := range snaps {
		if _, err := h.run.Run(ctx, zfsBinary, "destroy", snaps[i].Name); err != nil && !stderrContains(err, "could not find any snapshots") {
			return err
		}
	}
	return nil
}

// FinishRestore implements Backup: B7.3's properties give way to the
// guest's own, as a create sets them; then the rename into place.
func (h *host) FinishRestore(ctx context.Context, pool string, o Owner, taskID string) ([]Dataset, error) {
	top, final, err := h.restoringTop(pool, o, taskID)
	if err != nil {
		return nil, err
	}
	if err := h.zfsLoaded(); err != nil {
		return nil, err
	}
	list, err := h.restoringTree(ctx, top, o, true)
	if err != nil {
		return nil, err
	}
	if err := h.guestProps(ctx, o.Kind, list); err != nil {
		return nil, err
	}
	if existing, err := h.listDatasets(ctx, final, false); err != nil {
		return nil, err
	} else if len(existing) > 0 {
		return nil, fmt.Errorf("hostops: refusing to rename %s: %s exists", top, final)
	}
	if _, err := h.run.Run(ctx, zfsBinary, "rename", top, final); err != nil {
		return nil, err
	}
	if err := h.MountGuest(ctx, pool, o); err != nil {
		return nil, err
	}
	return h.listDatasets(ctx, final, true)
}

// DestroyRestoring implements Backup.
func (h *host) DestroyRestoring(ctx context.Context, pool string, o Owner, taskID string) error {
	top, _, err := h.restoringTop(pool, o, taskID)
	if err != nil {
		return err
	}
	if err := h.zfsLoaded(); err != nil {
		return err
	}
	if _, err := h.restoringTree(ctx, top, o, false); err != nil {
		if errors.Is(err, models.ErrNotFound) {
			return nil
		}
		return err
	}
	return h.destroyTree(ctx, top)
}

// SweepRestoring implements Backup.
func (h *host) SweepRestoring(ctx context.Context, pool string, keep func(string) bool) ([]string, error) {
	parents, err := h.ownerParents(pool)
	if err != nil {
		return nil, err
	}
	if err := h.zfsLoaded(); err != nil {
		return nil, err
	}
	var done []string
	for parent, kind := range parents {
		list, err := h.listDatasets(ctx, parent, true)
		if err != nil {
			return done, err
		}
		for _, d := range list {
			m := restoringRE.FindStringSubmatch(strings.TrimPrefix(d.Name, parent+"/"))
			if m == nil || !ValidID(m[1]) || !ValidID(m[2]) || keep(m[2]) {
				continue
			}
			if err := h.DestroyRestoring(ctx, pool, Owner{Kind: kind, ID: m[1]}, m[2]); err != nil {
				return done, err
			}
			done = append(done, d.Name)
		}
	}
	return done, nil
}

// WriteVMVars implements Backup.
func (h *host) WriteVMVars(vmID string, data []byte) error {
	dir, err := h.conf.VMStateDir(vmID)
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > maxVarsBytes {
		return invalid("the UEFI variable store is empty or implausibly large")
	}
	if err := os.MkdirAll(h.conf.StateDir, 0o700); err != nil {
		return fmt.Errorf("hostops: create the VM state directory: %w", err)
	}
	if err := mkdirDurable(dir); err != nil {
		return fmt.Errorf("hostops: create the VM state directory: %w", err)
	}
	return writeAtomic(filepath.Join(dir, VMVarsFile), data)
}

// RootMounts implements Backup.
func (h *host) RootMounts(ctx context.Context) ([]string, error) {
	if err := h.zfsLoaded(); err != nil {
		return nil, err
	}
	var out []string
	for _, pool := range h.conf.Pools {
		root, err := h.conf.rootDataset(pool)
		if err != nil {
			return nil, err
		}
		b, err := h.run.Run(ctx, zfsBinary, "list", "-H", "-o", "mounted,mountpoint", "-t", "filesystem", "-r", root)
		if err != nil {
			if stderrContains(err, "does not exist") {
				continue
			}
			return nil, err
		}
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if f := strings.SplitN(line, "\t", 2); len(f) == 2 && f[0] == "yes" && filepath.IsAbs(f[1]) {
				out = append(out, filepath.Clean(f[1]))
			}
		}
	}
	return out, nil
}
