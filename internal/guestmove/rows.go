package guestmove

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// StoreRows is Rows over the agent's VM and container stores.
type StoreRows struct {
	DB          *sql.DB
	VMs         *database.VMStore
	Containers  *database.ContainerStore
	NodeID      string
	DatasetRoot string
}

// InsertVM inserts a VM's rows, provisioned.
func (r StoreRows) InsertVM(ctx context.Context, tx *sql.Tx, vm models.VM) error {
	if err := r.VMs.InsertTx(ctx, tx, vm, r.DatasetRoot); err != nil {
		return err
	}
	return r.VMs.ProvisionTx(ctx, tx, vm.ID)
}

// InsertContainer inserts a container's rows, provisioned.
func (r StoreRows) InsertContainer(ctx context.Context, tx *sql.Tx, c models.Container) error {
	if err := r.Containers.InsertTx(ctx, tx, r.NodeID, c); err != nil {
		return err
	}
	return r.Containers.ProvisionTx(ctx, tx, c.ID)
}

// DeleteGuest deletes a guest's rows.
func (r StoreRows) DeleteGuest(ctx context.Context, tx *sql.Tx, kind, id string) error {
	if kind == hostops.OwnerVM {
		return r.VMs.DeleteTx(ctx, tx, id)
	}
	return r.Containers.DeleteTx(ctx, tx, id)
}

// NameTaken reports whether a guest of kind has the name here.
func (r StoreRows) NameTaken(ctx context.Context, kind, name string) (bool, error) {
	table := "containers"
	if kind == hostops.OwnerVM {
		table = "virtual_machines"
	}
	var n int
	if err := r.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE name = ?`, name).Scan(&n); err != nil {
		return false, fmt.Errorf("database: check a name: %w", err)
	}
	return n > 0, nil
}

// InterfacePrefixTaken reports whether a jail here has the interface prefix.
func (r StoreRows) InterfacePrefixTaken(ctx context.Context, prefix string) (bool, error) {
	return r.Containers.IDPrefixTaken(ctx, prefix)
}
