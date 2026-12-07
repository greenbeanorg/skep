package storage

import (
	"testing"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// D19 of step 9a-2a: replication snapshots are the guest's, never "a
// snapshot Skep did not take"; replicas are Skep's when their
// skep:replica_of names them.
func TestClassifyReplication(t *testing.T) {
	const (
		root = "tank/skep"
		vm   = "0b0b6f4e-5d0c-4a52-9a43-0d2f8a1f3c11"
		g    = "4d219062-9fe6-450d-a974-a22286376368"
	)
	owners := database.Owners{VMs: map[string]bool{vm: true}}
	vmDS := hostops.Dataset{Name: root + "/vm/" + vm, Type: "filesystem", VMID: vm}
	rep := hostops.Dataset{Name: root + "/replica/" + g, Type: "filesystem", ReplicaOf: g}
	repDisk := hostops.Dataset{Name: root + "/replica/" + g + ".next/disk0", Type: "volume", ReplicaOf: g}
	datasets := map[string]hostops.Dataset{vmDS.Name: vmDS, rep.Name: rep, repDisk.Name: repDisk}
	cases := []struct {
		name string
		d    hostops.Dataset
		kind string
	}{
		{"replication snapshot", hostops.Dataset{Name: vmDS.Name + "@skep-repl-3", Type: "snapshot", VMID: vm, Replication: vm}, models.DatasetOwnerVM},
		{"named so, no property", hostops.Dataset{Name: vmDS.Name + "@skep-repl-3", Type: "snapshot", VMID: vm}, models.DatasetOwnerUnowned},
		{"property of another guest", hostops.Dataset{Name: vmDS.Name + "@skep-repl-3", Type: "snapshot", VMID: vm, Replication: g}, models.DatasetOwnerUnowned},
		{"the container", hostops.Dataset{Name: root + "/replica", Type: "filesystem"}, models.DatasetOwnerSkep},
		{"a replica", rep, models.DatasetOwnerSkep},
		{"a replica's disk in .next", repDisk, models.DatasetOwnerSkep},
		{"a replica's snapshot", hostops.Dataset{Name: rep.Name + "@skep-repl-2", Type: "snapshot", ReplicaOf: g}, models.DatasetOwnerSkep},
		{"a hand snapshot on a replica", hostops.Dataset{Name: rep.Name + "@hand", Type: "snapshot", ReplicaOf: g}, models.DatasetOwnerUnowned},
		{"replica_of names another", hostops.Dataset{Name: root + "/replica/" + g, Type: "filesystem", ReplicaOf: vm}, models.DatasetOwnerUnowned},
		{"not a guest ID", hostops.Dataset{Name: root + "/replica/x", Type: "filesystem", ReplicaOf: "x"}, models.DatasetOwnerUnowned},
		{"too deep", hostops.Dataset{Name: rep.Name + "/disk0/x", Type: "volume", ReplicaOf: g}, models.DatasetOwnerUnowned},
	}
	for _, c := range cases {
		if got := ClassifySnapshot(root, c.d, datasets, owners); got.Kind != c.kind {
			t.Errorf("%s: %+v, want %s", c.name, got, c.kind)
		}
	}
}
