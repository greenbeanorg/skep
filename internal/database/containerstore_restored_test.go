package database

import (
	"context"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/migrations"
	"github.com/greenbeanorg/skep/pkg/models"
)

// A container restored from a backup has no template: its row names its
// own pool and reads back with the template fields empty (step 9a-3a,
// D16).
func TestContainerWithoutTemplate(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := Migrate(ctx, db, migrations.Agent()); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO nodes (id, name, is_local) VALUES ('n1', 'node1', 1)`)
	s := NewContainerStore(db)
	c := models.Container{ID: "d1d1d1d1-1111-4222-8333-444455556666", Name: "copy", Hostname: "copy", Pool: "zroot",
		StartedOnce: true, CreatedAt: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
		NICs: []models.ContainerNIC{{Slot: 0, Bridge: "bridge1", ID: "e1e1e1e1-1111-4222-8333-444455556666", MACAddress: "58:9c:fc:00:00:01", Interface: "vnet0", IPv4: models.ContainerIPv4{Mode: "dhcp"}}}}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.InsertTx(ctx, tx, "n1", c); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, c.ID)
	if err != nil || got.Pool != "zroot" || got.TemplateID != "" || got.TemplateName != "" || !got.StartedOnce || got.Provisioned ||
		len(got.NICs) != 1 || got.NICs[0].MACAddress != "58:9c:fc:00:00:01" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if list, _, err := s.List(ctx, 10, ""); err != nil || len(list) != 1 {
		t.Fatalf("List = %v, %v", list, err)
	}
}
