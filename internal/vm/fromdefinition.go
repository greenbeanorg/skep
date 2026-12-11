package vm

import (
	"errors"
	"time"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/ids"
	"github.com/greenbeanorg/skep/pkg/models"
)

// FromDefinition turns the VM row a guest's definition carries (a backup's
// now; a replica's when step 9b-1 activates one) into the rows of a new VM
// on this node, with B7.6's node-particular rules: a new VM ID and new
// disk and NIC IDs, the given name, the given pool on every ZFS disk, new
// MAC addresses, bridges as in the definition, install media dropped (and
// named), the clone source empty, and the VM stopped and not provisioned.
// It returns the new rows and the media dropped.
//
// A restore over the original (ADR 0014 amendment 6, D8) passes the
// guest's own ID as id and its present NICs' MAC addresses, in slot order,
// as keep: the definition's NIC in the same position takes that address;
// a NIC beyond them gets a new one. A new guest passes id "" and no keep.
func FromDefinition(src models.VM, id, name, pool, nodeID string, now time.Time, keep []string) (models.VM, []string, error) {
	if !models.ValidGuestName(name) || pool == "" || !hostops.ValidID(nodeID) {
		return models.VM{}, nil, errors.New("vm: a definition needs a valid name, a pool and a node")
	}
	out := models.VM{Name: name, NodeID: nodeID, Description: src.Description, Engine: src.Engine, CPUCount: src.CPUCount,
		MemoryBytes: src.MemoryBytes, Firmware: src.Firmware, Config: src.Config, DesiredState: models.VMStopped,
		CreatedAt: now.UTC(), UpdatedAt: now.UTC(), Disks: []models.VMDisk{}, NICs: []models.VMNIC{}}
	var err error
	if out.ID = id; id == "" {
		if out.ID, err = ids.NewUUID(); err != nil {
			return models.VM{}, nil, err
		}
	} else if !hostops.ValidID(id) {
		return models.VM{}, nil, errors.New("vm: invalid VM ID")
	}
	var dropped []string
	for _, d := range src.Disks {
		if d.Media != "" {
			dropped = append(dropped, d.Media)
			continue
		}
		if d.PoolType != "" && d.PoolType != hostops.PoolKindZFS {
			return models.VM{}, nil, errors.New("vm: a definition's disk is not on a ZFS pool")
		}
		disk := models.VMDisk{Slot: d.Slot, Bus: d.Bus, SizeBytes: d.SizeBytes, Pool: pool, PoolType: hostops.PoolKindZFS,
			Thin: d.Thin, VolBlockSize: d.VolBlockSize}
		if disk.ID, err = ids.NewUUID(); err != nil {
			return models.VM{}, nil, err
		}
		out.Disks = append(out.Disks, disk)
	}
	for i, n := range src.NICs {
		nic := models.VMNIC{Slot: n.Slot, Model: n.Model, Bridge: n.Bridge}
		if nic.ID, err = ids.NewUUID(); err != nil {
			return models.VM{}, nil, err
		}
		if i < len(keep) {
			nic.MACAddress = keep[i]
		}
		for nic.MACAddress == "" || (i >= len(keep) && nic.MACAddress == n.MACAddress) {
			if nic.MACAddress, err = newMAC(); err != nil {
				return models.VM{}, nil, err
			}
		}
		out.NICs = append(out.NICs, nic)
	}
	return out, dropped, nil
}
