package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/hostops/hostfake"
	"github.com/greenbeanorg/skep/internal/hypervisor/bhyve"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The review's fix F3: the agent's own checks refuse a UEFI VM on a host
// without either firmware file, and nothing else.
func TestMoveChecks(t *testing.T) {
	ctx := context.Background()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	conf := hostops.Confinement{Pools: []string{"tank"}, DatasetRoot: "skep", RunDir: t.TempDir(), FirmwareDir: "/usr/local/share/uefi-firmware"}
	for _, c := range []struct {
		name       string
		code, vars bool
		firmware   string
		refused    bool
	}{
		{"both", true, true, models.FirmwareUEFI, false},
		{"no code", false, true, models.FirmwareUEFI, true},
		{"no variables", true, false, models.FirmwareUEFI, true},
		{"not UEFI", false, false, "other", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake := hostfake.New(conf, hostfake.Options{Logger: quiet})
			fake.Info.FirmwareCode, fake.Info.FirmwareVars = c.code, c.vars
			host := fake.Ops()
			firmware, available := moveChecks(host, bhyve.New(bhyve.Options{Host: host, Logger: quiet}))
			if firmware == nil || available == nil {
				t.Fatal("a check is missing")
			}
			if err := firmware(ctx, models.VM{Firmware: c.firmware}); (err != nil) != c.refused {
				t.Fatalf("firmware: %v, want refused %v", err, c.refused)
			}
			if !c.code || !c.vars {
				if available(ctx) == nil {
					t.Fatal("bhyve is available without its firmware")
				}
			}
		})
	}
}
