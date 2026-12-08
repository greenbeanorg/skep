package hostops

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/greenbeanorg/skep/pkg/models"
)

// Confinement says what Skep may touch on this host. It is built from the
// agent's root-owned configuration and never from a request.
type Confinement struct {
	// Pools is the allow-list of ZFS pools.
	Pools []string
	// Directories is the allow-list of directory pools (ADR 0010
	// decision 6). Their names never repeat a name in Pools.
	Directories []DirPool
	// DatasetRoot is the dataset under each pool that holds everything
	// Skep creates, for example "skep".
	DatasetRoot string
	// MediaDir is the install media directory. Skep only reads it.
	MediaDir string
	// Bridges is the allow-list of bridges a NIC may join.
	Bridges []string
	// ManagementInterfaces may never be a member of a guest bridge.
	ManagementInterfaces []string
	// FirmwareDir holds the UEFI firmware files.
	FirmwareDir string
	// RunDir holds one runtime directory per VM; it is gone after a
	// reboot. StateDir holds one persistent directory per VM.
	RunDir   string
	StateDir string
	// JailRunDir holds one runtime directory per jail (its jail.conf and
	// console.log); it is gone after a reboot.
	JailRunDir string
	// DistDir is storage.dist_dir: the root-owned directory where the
	// operator places base.txz and its MANIFEST for dist templates. Empty
	// means there is no dist source.
	DistDir string
}

// DirPool is an allow-listed directory that holds VM disks as files.
type DirPool struct {
	Name string
	// Path is absolute and clean.
	Path string
}

// Pool kinds.
const (
	PoolKindZFS       = "zfs"
	PoolKindDirectory = "directory"
)

// Fixed names of the firmware files in FirmwareDir (the edk2-bhyve
// package) and of the per-VM files.
const (
	FirmwareCodeFile = "BHYVE_UEFI.fd"
	FirmwareVarsFile = "BHYVE_UEFI_VARS.fd"
	VMVarsFile       = "uefi-vars.fd"
	// InstancePrefix starts the vmm instance name of every Skep VM.
	InstancePrefix = "skep-"
)

var (
	uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	// mediaNameRE is the shape of an ISO file name (ADR 0009 decision 4).
	// It cannot contain a path separator.
	mediaNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.iso$`)
)

// ValidID reports whether s is a resource ID as Skep generates them.
func ValidID(s string) bool { return uuidRE.MatchString(s) }

// ValidMediaName reports whether s has the shape of an ISO file name.
func ValidMediaName(s string) bool { return mediaNameRE.MatchString(s) }

// MaxSlot bounds a disk or NIC slot number.
const MaxSlot = 31

func invalid(format string, args ...any) error {
	return models.Invalid(fmt.Sprintf(format, args...))
}

func checkVMID(vmID string) error {
	if !ValidID(vmID) {
		return invalid("invalid VM ID")
	}
	return nil
}

// CheckPool refuses a pool that is not on the allow-list.
func (c Confinement) CheckPool(pool string) error {
	for _, p := range c.Pools {
		if p == pool {
			return nil
		}
	}
	return &models.Error{
		Code:    models.CodePoolNotAllowed,
		Message: "the pool is not in storage.pools of the agent's configuration",
		Details: map[string]any{"pool": printable(pool)},
	}
}

// PoolKind says whether an allow-listed pool is a ZFS pool or a
// directory pool, and refuses a name that is neither.
func (c Confinement) PoolKind(pool string) (string, error) {
	for _, p := range c.Pools {
		if p == pool {
			return PoolKindZFS, nil
		}
	}
	for _, d := range c.Directories {
		if d.Name == pool {
			return PoolKindDirectory, nil
		}
	}
	return "", &models.Error{
		Code:    models.CodePoolNotAllowed,
		Message: "the pool is not in storage.pools or storage.directories of the agent's configuration",
		Details: map[string]any{"pool": printable(pool)},
	}
}

// IsDirectory reports whether pool is an allow-listed directory pool.
func (c Confinement) IsDirectory(pool string) bool {
	kind, err := c.PoolKind(pool)
	return err == nil && kind == PoolKindDirectory
}

// dirPool returns an allow-listed directory pool.
func (c Confinement) dirPool(pool string) (DirPool, error) {
	for _, d := range c.Directories {
		if d.Name == pool {
			return d, nil
		}
	}
	return DirPool{}, &models.Error{
		Code:    models.CodePoolNotAllowed,
		Message: "the pool is not in storage.directories of the agent's configuration",
		Details: map[string]any{"pool": printable(pool)},
	}
}

// DirVMRel is the directory of a VM in a directory pool, relative to the
// pool's path: <root>/vm/<vm-id>.
func (c Confinement) DirVMRel(pool, vmID string) (DirPool, string, error) {
	d, err := c.dirPool(pool)
	if err != nil {
		return DirPool{}, "", err
	}
	if c.DatasetRoot == "" {
		return DirPool{}, "", fmt.Errorf("hostops: the dataset root is not configured")
	}
	if err := checkVMID(vmID); err != nil {
		return DirPool{}, "", err
	}
	return d, c.DatasetRoot + "/vm/" + vmID, nil
}

// DiskFileName is the file name of a disk in a VM's directory.
func DiskFileName(slot int) (string, error) {
	if slot < 0 || slot > MaxSlot {
		return "", invalid("invalid disk slot")
	}
	return "disk" + strconv.Itoa(slot) + ".img", nil
}

// DirDiskRel is the file of a disk in a directory pool, relative to the
// pool's path: <root>/vm/<vm-id>/disk<slot>.img.
func (c Confinement) DirDiskRel(pool, vmID string, slot int) (DirPool, string, error) {
	d, dir, err := c.DirVMRel(pool, vmID)
	if err != nil {
		return DirPool{}, "", err
	}
	name, err := DiskFileName(slot)
	if err != nil {
		return DirPool{}, "", err
	}
	return d, dir + "/" + name, nil
}

// DiskPath is what bhyve opens for a disk: the zvol's device node in a
// ZFS pool, the disk's file in a directory pool.
func (c Confinement) DiskPath(pool, vmID string, slot int) (string, error) {
	kind, err := c.PoolKind(pool)
	if err != nil {
		return "", err
	}
	if kind == PoolKindZFS {
		return c.DiskDevice(pool, vmID, slot)
	}
	d, rel, err := c.DirDiskRel(pool, vmID, slot)
	if err != nil {
		return "", err
	}
	return filepath.Join(d.Path, rel), nil
}

// CheckBridge refuses a bridge that is not on the allow-list.
func (c Confinement) CheckBridge(bridge string) error {
	for _, b := range c.Bridges {
		if b == bridge {
			return nil
		}
	}
	return &models.Error{
		Code:    models.CodeBridgeNotAllowed,
		Message: "the bridge is not in network.bridges of the agent's configuration",
		Details: map[string]any{"bridge": printable(bridge)},
	}
}

// IsManagement reports whether an interface is a management interface.
func (c Confinement) IsManagement(name string) bool {
	for _, m := range c.ManagementInterfaces {
		if m == name {
			return true
		}
	}
	return false
}

// printable bounds and cleans a rejected name before it is echoed in an
// error: what was refused is by definition not validated.
func printable(s string) string {
	out := make([]rune, 0, 64)
	for _, r := range s {
		if len(out) == 64 {
			break
		}
		if r < 0x20 || r == 0x7f {
			r = '?'
		}
		out = append(out, r)
	}
	return string(out)
}

// rootDataset is <pool>/<root>, the top of what Skep owns in a pool.
func (c Confinement) rootDataset(pool string) (string, error) {
	if err := c.CheckPool(pool); err != nil {
		return "", err
	}
	if c.DatasetRoot == "" {
		return "", fmt.Errorf("hostops: the dataset root is not configured")
	}
	return pool + "/" + c.DatasetRoot, nil
}

// VMDataset is the dataset of a VM: <pool>/<root>/vm/<vm-id>.
func (c Confinement) VMDataset(pool, vmID string) (string, error) {
	root, err := c.rootDataset(pool)
	if err != nil {
		return "", err
	}
	if err := checkVMID(vmID); err != nil {
		return "", err
	}
	return root + "/vm/" + vmID, nil
}

// DiskDataset is the zvol of a disk: <vm dataset>/disk<slot>.
func (c Confinement) DiskDataset(pool, vmID string, slot int) (string, error) {
	ds, err := c.VMDataset(pool, vmID)
	if err != nil {
		return "", err
	}
	if slot < 0 || slot > MaxSlot {
		return "", invalid("invalid disk slot")
	}
	return ds + "/disk" + strconv.Itoa(slot), nil
}

// DiskDevice is the device node of a disk's zvol.
func (c Confinement) DiskDevice(pool, vmID string, slot int) (string, error) {
	ds, err := c.DiskDataset(pool, vmID, slot)
	if err != nil {
		return "", err
	}
	return "/dev/zvol/" + ds, nil
}

// Instance is the vmm instance name of a VM. It is also the name of its
// nmdm pair.
func Instance(vmID string) (string, error) {
	if err := checkVMID(vmID); err != nil {
		return "", err
	}
	return InstancePrefix + vmID, nil
}

// VMStateDir is the persistent directory of a VM.
func (c Confinement) VMStateDir(vmID string) (string, error) {
	if err := checkVMID(vmID); err != nil {
		return "", err
	}
	return filepath.Join(c.StateDir, vmID), nil
}

// VMRunDir is the runtime directory of a VM.
func (c Confinement) VMRunDir(vmID string) (string, error) {
	if err := checkVMID(vmID); err != nil {
		return "", err
	}
	return filepath.Join(c.RunDir, vmID), nil
}

// VMVarsPath is the UEFI variable store of a VM.
func (c Confinement) VMVarsPath(vmID string) (string, error) {
	dir, err := c.VMStateDir(vmID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, VMVarsFile), nil
}

// Owner kinds: what a dataset under <pool>/<root> belongs to (ADR 0010
// decision 1).
const (
	OwnerVM        = "vm"
	OwnerContainer = "container"
)

// Owner is the resource a tree of datasets belongs to: a VM or a jail.
type Owner struct {
	Kind string
	ID   string
}

// ownerPlaces maps an owner kind to the dataset under <root> that holds
// one dataset per resource, and to the user property naming the owner.
var ownerPlaces = map[string]struct{ dir, prop string }{
	OwnerVM:        {"vm", propVMID},
	OwnerContainer: {"jail", propContainerID},
}

// OwnerDataset is the dataset of a resource: <pool>/<root>/vm/<id> for a
// VM, <pool>/<root>/jail/<id> for a jail.
func (c Confinement) OwnerDataset(pool string, o Owner) (string, error) {
	place, ok := ownerPlaces[o.Kind]
	if !ok {
		return "", invalid("invalid owner kind")
	}
	root, err := c.rootDataset(pool)
	if err != nil {
		return "", err
	}
	if !ValidID(o.ID) {
		return "", invalid("invalid %s ID", o.Kind)
	}
	return root + "/" + place.dir + "/" + o.ID, nil
}

// SnapshotPrefix starts the ZFS name of every snapshot Skep takes.
const SnapshotPrefix = "skep-"

// SnapshotName is the ZFS short name of a snapshot: skep-<snapshot-id>.
// The user's label is never part of it.
func SnapshotName(snapshotID string) (string, error) {
	if !ValidID(snapshotID) {
		return "", invalid("invalid snapshot ID")
	}
	return SnapshotPrefix + snapshotID, nil
}

// RootDataset is <pool>/<root>, the top of what Skep owns in a pool.
func (c Confinement) RootDataset(pool string) (string, error) { return c.rootDataset(pool) }

// Replica slots: a replica of guest G is <pool>/<root>/replica/<G>; a full
// copy is received into <G>.next and an old replica is set aside as <G>.old
// while it is replaced (ADR 0014 B7.2, amendment 2).
type ReplicaSlot string

const (
	ReplicaMain ReplicaSlot = ""
	ReplicaNext ReplicaSlot = ".next"
	ReplicaOld  ReplicaSlot = ".old"
)

// ReplicaParent is <pool>/<root>/replica, which holds every replica.
func (c Confinement) ReplicaParent(pool string) (string, error) {
	root, err := c.rootDataset(pool)
	if err != nil {
		return "", err
	}
	return root + "/replica", nil
}

// ReplicaDataset is the top dataset of a replica in one of its three slots.
// It is built from a valid guest ID and nothing else.
func (c Confinement) ReplicaDataset(pool, guestID string, slot ReplicaSlot) (string, error) {
	if slot != ReplicaMain && slot != ReplicaNext && slot != ReplicaOld {
		return "", invalid("invalid replica slot")
	}
	if !ValidID(guestID) {
		return "", invalid("invalid guest ID")
	}
	parent, err := c.ReplicaParent(pool)
	if err != nil {
		return "", err
	}
	return parent + "/" + guestID + string(slot), nil
}

// ReplicationPrefix starts every replication snapshot's name: skep-repl-<n>
// (D4 of step 9a-2a). It also starts with SnapshotPrefix; a snapshot is a
// replication snapshot only with the name and skep:replication both.
const ReplicationPrefix = "skep-repl-"

// maxReplicationNumber bounds n in skep-repl-<n>.
const maxReplicationNumber = 1 << 40

// ReplicationSnapshotName is skep-repl-<n>, n from 1.
func ReplicationSnapshotName(n int64) (string, error) {
	if n < 1 || n > maxReplicationNumber {
		return "", invalid("invalid replication snapshot number")
	}
	return ReplicationPrefix + strconv.FormatInt(n, 10), nil
}

// ParseReplicationName returns n of a short name skep-repl-<n>: digits
// only, no leading zero.
func ParseReplicationName(short string) (int64, bool) {
	digits, ok := strings.CutPrefix(short, ReplicationPrefix)
	if !ok || digits == "" || digits[0] == '0' || len(digits) > 13 {
		return 0, false
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n < 1 || n > maxReplicationNumber || strconv.FormatInt(n, 10) != digits {
		return 0, false
	}
	return n, true
}

// IsReplicationSnapshot reports whether d is a replication snapshot of the
// guest: a snapshot named skep-repl-<n> whose skep:replication names the
// guest and which has no skep:snapshot_id.
func IsReplicationSnapshot(d Dataset, guestID string) bool {
	_, short, ok := strings.Cut(d.Name, "@")
	if !ok || d.Replication != guestID || guestID == "" || d.SnapshotID != "" {
		return false
	}
	_, ok = ParseReplicationName(short)
	return ok
}

// ReplicationNames lists, in order and once each, the short names of the
// guest's replication snapshots in list.
func ReplicationNames(list []Dataset, guestID string) []string {
	var out []string
	seen := map[string]bool{}
	for _, d := range list {
		if !IsReplicationSnapshot(d, guestID) {
			continue
		}
		_, short, _ := strings.Cut(d.Name, "@")
		if !seen[short] {
			seen[short] = true
			out = append(out, short)
		}
	}
	return out
}

// ValidTreeName reports whether rel names a dataset of a guest's tree of
// the kind: "" for the top, "disk<slot>" for a VM's disk.
func ValidTreeName(kind, rel string) bool {
	_, err := childName("t", kind, rel)
	return err == nil
}

// childName is a dataset of a guest's tree by its name relative to the top:
// "" for the top, "disk<slot>" for a VM's disk. Anything else is refused.
func childName(top, kind, rel string) (string, error) {
	if rel == "" {
		return top, nil
	}
	n, ok := strings.CutPrefix(rel, "disk")
	slot, err := strconv.Atoi(n)
	if kind != OwnerVM || !ok || err != nil || slot < 0 || slot > MaxSlot || strconv.Itoa(slot) != n {
		return "", invalid("invalid dataset name %q in the guest's tree", printable(rel))
	}
	return top + "/" + rel, nil
}
