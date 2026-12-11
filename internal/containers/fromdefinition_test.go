package containers

import (
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// V8 (D18): a container from a template: the template and clone source
// are empty, started_once and the addressing kept, the MACs new.
func TestFromDefinitionContainer(t *testing.T) {
	src := models.Container{ID: "aaaaaaaa-1111-4222-8333-444444444444", Name: "j1", Hostname: "j1.lab", TemplateID: "t1",
		TemplateName: "lab-tpl", Pool: "zroot", Release: "15.1-RELEASE", StartedOnce: true, Provisioned: true,
		ClonedFromSnapshotID: "s1", DesiredState: models.ContainerRunning, State: models.ContainerRunning,
		Options: models.ContainerOptions{SysVIPC: true}, SSHAuthorizedKey: "ssh-ed25519 AAAA k", Nameservers: []string{"192.0.2.53"},
		NICs: []models.ContainerNIC{{ID: "n0", Slot: 0, Bridge: "bridge1", MACAddress: "02:00:00:00:00:01", Interface: "vnet0",
			IPv4: models.ContainerIPv4{Mode: "static", Address: "192.0.2.10/24"}, HostInterface: "epair3a"}}}
	id := "bbbbbbbb-1111-4222-8333-444444444444"
	got, err := FromDefinition(src, id, "j1-copy", "tank", time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id || got.Name != "j1-copy" || got.Hostname != "j1.lab" || got.Pool != "tank" || got.TemplateID != "" ||
		got.TemplateName != "" || got.Release != "" || got.ClonedFromSnapshotID != "" || !got.StartedOnce || got.Provisioned ||
		got.DesiredState != models.ContainerStopped || !got.Options.SysVIPC || got.SSHAuthorizedKey != src.SSHAuthorizedKey ||
		len(got.Nameservers) != 1 {
		t.Fatalf("got %+v", got)
	}
	n := got.NICs
	if len(n) != 1 || n[0].ID == "n0" || n[0].ID == "" || n[0].MACAddress == "02:00:00:00:00:01" || n[0].Bridge != "bridge1" ||
		n[0].IPv4.Address != "192.0.2.10/24" || n[0].Interface != "vnet0" || n[0].HostInterface != "" {
		t.Fatalf("NICs %+v", n)
	}
	if _, err := FromDefinition(src, "x", "j", "tank", time.Now(), nil); err == nil {
		t.Error("a bad ID accepted")
	}
}
