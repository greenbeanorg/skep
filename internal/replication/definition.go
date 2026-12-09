package replication

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Definition is what travels with a copy besides its datasets (D11): the
// guest's row with its disks and NICs; its MAC addresses and bridges
// listed apart; the template or clone source, for the record only; for a
// VM, its UEFI variables. Install media are named, not carried; user
// snapshots do not travel.
type Definition struct {
	Kind         string            `json:"kind"`
	VM           *models.VM        `json:"vm,omitempty"`
	Container    *models.Container `json:"container,omitempty"`
	MACAddresses []string          `json:"mac_addresses"`
	Bridges      []string          `json:"bridges"`
	TemplateID   string            `json:"template_id,omitempty"`
	ClonedFrom   string            `json:"cloned_from_snapshot_id,omitempty"`
	Media        []string          `json:"media,omitempty"`
	UEFIVars     []byte            `json:"uefi_vars,omitempty"`
}

var macRE = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

// ParseDefinition parses a definition as the receiver parses a replica's:
// the backup file's reader uses it too (step 9a-3a, D7).
func ParseDefinition(raw json.RawMessage) (Definition, error) { return parseDefinition(raw) }

func parseDefinition(raw json.RawMessage) (Definition, error) {
	var d Definition
	if len(raw) == 0 {
		return d, errors.New("no definition")
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, err
	}
	for _, m := range d.MACAddresses {
		if !macRE.MatchString(m) {
			return d, fmt.Errorf("invalid MAC address %q", m)
		}
	}
	return d, nil
}

// guest is what the owner's task needs of a guest.
type guest struct {
	owner hostops.Owner
	pool  string
	def   Definition
}

func add(list []string, v string) []string {
	if v == "" || slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// Refusals is how Load and CheckUnencrypted refuse: the verb of their
// texts and the error they make. Backups refuse as replication does
// (step 9a-3a, D8).
type Refusals struct {
	Verb string
	Err  func(reason, message string, details map[string]any) *models.Error
}

// ReplicationRefusals are replication's own.
var ReplicationRefusals = Refusals{Verb: "replicated", Err: models.ReplicationRefused}

// loadGuest reads the guest and refuses what B7.1 refuses before any change.
func (s *Service) loadGuest(ctx context.Context, kind, id string) (guest, error) {
	def, pool, err := Load(ctx, s.opts.Ops, s.opts.Guests, kind, id, ReplicationRefusals)
	return guest{owner: hostops.Owner{Kind: kind, ID: id}, pool: pool, def: def}, err
}

// Load reads a guest's definition and pool and refuses a directory pool,
// no ZFS disk and several pools before any change (B7.1).
func Load(ctx context.Context, ops hostops.Ops, guests Guests, kind, id string, r Refusals) (Definition, string, error) {
	g, err := load(ctx, ops, guests, kind, id, r)
	return g.def, g.pool, err
}

func load(ctx context.Context, ops hostops.Ops, guests Guests, kind, id string, r Refusals) (guest, error) {
	g := guest{owner: hostops.Owner{Kind: kind, ID: id}, def: Definition{Kind: kind, MACAddresses: []string{}, Bridges: []string{}}}
	if kind == hostops.OwnerContainer {
		c, err := guests.Container(ctx, id)
		if err != nil {
			return g, err
		}
		g.pool, g.def.Container, g.def.TemplateID, g.def.ClonedFrom = c.Pool, &c, c.TemplateID, c.ClonedFromSnapshotID
		for _, n := range c.NICs {
			g.def.MACAddresses = add(g.def.MACAddresses, strings.ToLower(n.MACAddress))
			g.def.Bridges = add(g.def.Bridges, n.Bridge)
		}
		if ops.Conf.IsDirectory(c.Pool) {
			return g, r.Err(models.ReasonDirectoryPool,
				"the container is in the directory pool "+c.Pool+"; only guests on ZFS pools can be "+r.Verb, map[string]any{"pool": c.Pool})
		}
		return g, nil
	}
	vm, err := guests.VM(ctx, id)
	if err != nil {
		return g, err
	}
	g.def.VM, g.def.ClonedFrom = &vm, vm.ClonedFromSnapshotID
	var pools []string
	for _, d := range vm.Disks {
		switch {
		case d.Media != "":
			g.def.Media = add(g.def.Media, d.Media)
		case d.PoolType == hostops.PoolKindDirectory || ops.Conf.IsDirectory(d.Pool):
			return g, r.Err(models.ReasonDirectoryPool,
				"the VM has disks in the directory pool "+d.Pool+"; only guests on ZFS pools can be "+r.Verb,
				map[string]any{"pool": d.Pool})
		default:
			pools = add(pools, d.Pool)
		}
	}
	for _, n := range vm.NICs {
		g.def.MACAddresses = add(g.def.MACAddresses, strings.ToLower(n.MACAddress))
		g.def.Bridges = add(g.def.Bridges, n.Bridge)
	}
	switch {
	case len(pools) == 0:
		return g, r.Err(models.ReasonNoZFSDisk, "the VM has no disk in a ZFS pool", nil)
	case len(pools) > 1:
		return g, r.Err(models.ReasonSeveralPools, "the VM's disks are in more than one ZFS pool ("+
			strings.Join(pools, ", ")+"); only a VM whose disks are all in one pool can be "+r.Verb+" in this version",
			map[string]any{"pools": pools})
	}
	g.pool = pools[0]
	if ops.Files != nil {
		if path, err := ops.Files.StateFilePath(id, hostops.VMVarsFile); err == nil {
			b, err := os.ReadFile(path)
			switch {
			case err == nil:
				g.def.UEFIVars = b
			case !errors.Is(err, fs.ErrNotExist):
				return g, fmt.Errorf("replication: read the UEFI variables: %w", err)
			}
		}
	}
	return g, nil
}
