package vm

import (
	"slices"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

const restoreNode = "cccccccc-1111-4222-8333-444444444444"

func sourceVM() models.VM {
	return models.VM{ID: "aaaaaaaa-1111-4222-8333-444444444444", NodeID: "dddddddd-1111-4222-8333-444444444444", Name: "web",
		Engine: "bhyve", CPUCount: 2, MemoryBytes: 1 << 30, Firmware: "uefi", Provisioned: true, DesiredState: models.VMRunning,
		ClonedFromSnapshotID: "eeeeeeee-1111-4222-8333-444444444444",
		Disks: []models.VMDisk{
			{ID: "d0", Slot: 0, Bus: "virtio-blk", SizeBytes: 64 << 20, Pool: "tank", PoolType: "zfs", Dataset: "tank/skep/vm/x/disk0"},
			{ID: "d1", Slot: 1, Bus: "virtio-blk", SizeBytes: 1 << 30, Pool: "tank", PoolType: "zfs", Thin: true},
		},
		NICs: []models.VMNIC{{ID: "n0", Slot: 0, Model: "virtio-net", MACAddress: "02:00:00:00:00:01", Bridge: "bridge1", Tap: "tap3"}}}
}

// V8 (D18): a VM with two disks and a NIC.
func TestFromDefinitionTwoDisksAndNIC(t *testing.T) {
	src := sourceVM()
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	got, dropped, err := FromDefinition(src, "", "web-copy", "zroot", restoreNode, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID == src.ID || got.ID == "" || got.Name != "web-copy" || got.NodeID != restoreNode || got.Provisioned ||
		got.DesiredState != models.VMStopped || got.ClonedFromSnapshotID != "" || got.CPUCount != 2 || got.Firmware != "uefi" ||
		!got.CreatedAt.Equal(at) || len(dropped) != 0 {
		t.Fatalf("got %+v, dropped %v", got, dropped)
	}
	if len(got.Disks) != 2 {
		t.Fatalf("disks %+v", got.Disks)
	}
	for i, d := range got.Disks {
		s := src.Disks[i]
		if d.ID == s.ID || d.ID == "" || d.Slot != s.Slot || d.Pool != "zroot" || d.PoolType != "zfs" || d.SizeBytes != s.SizeBytes ||
			d.Thin != s.Thin || d.Dataset != "" {
			t.Errorf("disk %d: %+v", i, d)
		}
	}
	n := got.NICs
	if len(n) != 1 || n[0].ID == "n0" || n[0].MACAddress == src.NICs[0].MACAddress || n[0].MACAddress == "" ||
		n[0].Bridge != "bridge1" || n[0].Model != "virtio-net" || n[0].Tap != "" {
		t.Fatalf("NICs %+v", n)
	}
	if src.NICs[0].MACAddress != "02:00:00:00:00:01" || src.Disks[0].Pool != "tank" {
		t.Fatal("the source was changed")
	}
}

// V8: a VM with install media: the media are dropped and named.
func TestFromDefinitionDropsMedia(t *testing.T) {
	src := sourceVM()
	src.Disks = append(src.Disks, models.VMDisk{ID: "m", Slot: 3, Bus: "ahci-cd", ReadOnly: true, Media: "FreeBSD-15.1.iso"})
	got, dropped, err := FromDefinition(src, "", "web2", "tank", restoreNode, time.Now(), nil)
	if err != nil || !slices.Equal(dropped, []string{"FreeBSD-15.1.iso"}) || len(got.Disks) != 2 {
		t.Fatalf("%+v %v %v", got.Disks, dropped, err)
	}
	for _, bad := range []struct{ name, pool, node string }{{"", "tank", restoreNode}, {"web", "", restoreNode}, {"web", "tank", "x"}} {
		if _, _, err := FromDefinition(src, "", bad.name, bad.pool, bad.node, time.Now(), nil); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	src.Disks[0].PoolType = "directory"
	if _, _, err := FromDefinition(src, "", "web", "tank", restoreNode, time.Now(), nil); err == nil {
		t.Error("a directory-pool disk accepted")
	}
}
