package containers

import (
	"context"
	"errors"
	"time"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/ids"
	"github.com/greenbeanorg/skep/pkg/models"
)

// FromDefinition turns the container row a guest's definition carries (a
// backup's now; a replica's when step 9b-1 activates one) into the rows of
// a new container on this node, with B7.6's node-particular rules: a new
// ID and new NIC IDs, the given name, the given pool, new MAC addresses,
// bridges and addressing as in the definition, the template and clone
// source empty (the tree is the backup's, not a clone of a template on
// this node), started_once kept (the tree may have run code), and the jail
// stopped and not provisioned. The hostname is the definition's: it is in
// the tree.
// The ID comes from NewContainerID: its interface prefix must be free. A
// restore over the original (ADR 0014 amendment 6, D8) passes the jail's
// own ID and its present NICs' MAC addresses, in slot order, as keep: the
// definition's NIC in the same position takes that address; a NIC beyond
// them gets a new one. A new guest passes no keep.
func FromDefinition(src models.Container, id, name, pool string, now time.Time, keep []string) (models.Container, error) {
	if !models.ValidGuestName(name) || pool == "" || !hostops.ValidID(id) {
		return models.Container{}, errors.New("containers: a definition needs a valid ID, name and pool")
	}
	out := models.Container{ID: id, Name: name, Hostname: src.Hostname, Pool: pool, Options: src.Options, Limits: src.Limits,
		SSHAuthorizedKey: src.SSHAuthorizedKey, Nameservers: src.Nameservers, StartedOnce: src.StartedOnce,
		DesiredState: models.ContainerStopped, State: models.ContainerUnknown, NICs: []models.ContainerNIC{},
		CreatedAt: now.UTC(), UpdatedAt: now.UTC()}
	var err error
	for i, n := range src.NICs {
		nic := models.ContainerNIC{Slot: n.Slot, Bridge: n.Bridge, Interface: n.Interface, IPv4: n.IPv4}
		if nic.ID, err = ids.NewUUID(); err != nil {
			return models.Container{}, err
		}
		if i < len(keep) {
			nic.MACAddress = keep[i]
		}
		for nic.MACAddress == "" || (i >= len(keep) && nic.MACAddress == n.MACAddress) {
			if nic.MACAddress, err = newMAC(); err != nil {
				return models.Container{}, err
			}
		}
		out.NICs = append(out.NICs, nic)
	}
	return out, nil
}

// NewContainerID is an ID whose interface prefix no other container has.
func (s *Service) NewContainerID(ctx context.Context) (string, error) { return s.newContainerID(ctx) }
