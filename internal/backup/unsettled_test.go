package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Review fixes G1 to G4 of the step 9a-3b merge run.

// labVarsSize is the size of uefi-vars.fd on the lab (540,672 bytes):
// about 720 KiB as base64, more than tasks.MaxPayloadBytes.
const labVarsSize = 540672

// varsFiles keeps the VMs' UEFI variable stores in a directory, as the
// host's persistent state directory does.
type varsFiles struct {
	hostops.Files
	dir string
}

func (f varsFiles) StateFilePath(vmID, name string) (string, error) {
	return filepath.Join(f.dir, vmID+"-"+name), nil
}

func randomVars(t *testing.T) []byte {
	t.Helper()
	b := make([]byte, labVarsSize)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// varsRig is an overRig whose vmA has a real-size variable store: varsA
// when it was backed up, other bytes now.
func varsRig(t *testing.T) (*overRig, []byte) {
	t.Helper()
	r := newRig(t)
	files := varsFiles{dir: t.TempDir()}
	r.svc.o.Ops.Files = files
	path, _ := files.StateFilePath(vmA, hostops.VMVarsFile)
	varsA := randomVars(t)
	if err := os.WriteFile(path, varsA, 0o600); err != nil {
		t.Fatal(err)
	}
	o := overRigOf(r)
	if err := os.WriteFile(path, randomVars(t), 0o600); err != nil {
		t.Fatal(err)
	}
	return o, varsA
}

func (o *overRig) varsOf(id string) []byte {
	o.host.mu.Lock()
	defer o.host.mu.Unlock()
	return o.host.vars[id]
}

// G1 (V1): a VM whose variable store is the lab's size is restored over
// the original and as a new guest through the real engine and its payload
// limit; the variables never travel in a payload.
func TestRestoreRealSizeUEFIVars(t *testing.T) {
	ctx := context.Background()
	o, varsA := varsRig(t)
	started, err := o.over()
	if err != nil {
		t.Fatalf("restore over refused: %v", err)
	}
	task := o.wait(started.Task.ID)
	if task.Status != models.TaskSucceeded {
		t.Fatalf("restore over: %s %s", task.Status, task.ErrorMessage)
	}
	if n := len(task.Payload); n >= 64<<10 {
		t.Errorf("the restore over's payload is %d bytes", n)
	}
	if !bytes.Equal(o.varsOf(vmA), varsA) {
		t.Errorf("the variables written over are %d bytes, not the backup's", len(o.varsOf(vmA)))
	}
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsideKept || string(r[0].NewRows) != "{}" {
		t.Errorf("set_aside %+v", r)
	}

	ns, err := o.restore(models.AgentRestoreRequest{BackupID: o.backupID, Kind: "vm", Name: "web-copy"})
	if err != nil {
		t.Fatalf("restore as new refused: %v", err)
	}
	if task := o.wait(ns.Task.ID); task.Status != models.TaskSucceeded {
		t.Fatalf("restore as new: %s %s", task.Status, task.ErrorMessage)
	} else if n := len(task.Payload); n >= 64<<10 {
		t.Errorf("the restore as new's payload is %d bytes", n)
	}
	if !bytes.Equal(o.varsOf(ns.GuestID), varsA) {
		t.Errorf("the new guest's variables are %d bytes, not the backup's", len(o.varsOf(ns.GuestID)))
	}
	if l, err := o.svc.SetAsides(ctx); err != nil || len(l.Items) != 1 {
		t.Fatalf("list %+v %v", l, err)
	} else if b, _ := json.Marshal(l); bytes.Contains(b, []byte("uefi")) || bytes.Contains(b, []byte("definition")) ||
		bytes.Contains(b, []byte("new_rows")) {
		t.Errorf("the list shows rows or a definition: %s", b)
	}
}

// G1 (V1): after a crash once the restored datasets are in place, the
// finish rule writes the real-size variables from the intent row.
func TestRestoreRealSizeUEFIVarsAfterACrash(t *testing.T) {
	o, varsA := varsRig(t)
	o.crashAt("keep row")
	r := o.rows()
	if len(r) != 1 || r[0].State != models.SetAsidePending {
		t.Fatalf("rows %+v", r)
	}
	var rows overRows
	if err := json.Unmarshal(r[0].NewRows, &rows); err != nil || !bytes.Equal(rows.UEFIVars, varsA) {
		t.Fatalf("the intent row holds %d bytes of variables (%v)", len(rows.UEFIVars), err)
	}
	o.host.mu.Lock()
	delete(o.host.vars, vmA)
	o.host.mu.Unlock()
	o.svc.SweepSetAside(context.Background())
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsideKept {
		t.Fatalf("rows %+v", r)
	}
	if !bytes.Equal(o.varsOf(vmA), varsA) {
		t.Errorf("the finish rule wrote %d bytes of variables", len(o.varsOf(vmA)))
	}
	o.noDestroy()
}

// changed drops the reads from a list of host calls.
func changed(calls []string) []string {
	var out []string
	for _, c := range calls {
		if c != "set-aside place" {
			out = append(out, c)
		}
	}
	return out
}

// G3 (V3): the finish rule leaves a running guest's rows alone, logs it
// once and the health check names it; it applies on the pass after the
// guest stops.
func TestSettleWaitsForAStoppedGuest(t *testing.T) {
	ctx := context.Background()
	o := newOverRig(t)
	logs := &logBuffer{}
	o.svc.log = slog.New(slog.NewTextHandler(logs, nil))
	o.failKeep(2)
	o.failedOver()
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending {
		t.Fatalf("rows %+v", r)
	}
	o.gmu.Lock()
	o.running[vmA] = true
	o.gmu.Unlock()
	o.clearCalls()
	for range 3 {
		o.svc.SweepSetAside(ctx)
	}
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending {
		t.Fatalf("a running guest's row was settled: %+v", r)
	}
	if vm, _ := o.vms.Get(ctx, vmA); vm.Disks[0].ID != "d0" {
		t.Fatal("a running guest's rows were replaced")
	}
	if c := changed(o.host.took()); len(c) != 0 {
		t.Errorf("the passes called %v while the guest ran", c)
	}
	if n := logs.count("the guest is running"); n != 1 {
		t.Errorf("logged %d times", n)
	}
	if p := o.svc.SetAsideProbe(ctx); !strings.Contains(p, "an unfinished restore over the original was left as it is") || !strings.Contains(p, "web") {
		t.Errorf("probe %q", p)
	}
	o.gmu.Lock()
	o.running[vmA] = false
	o.gmu.Unlock()
	o.svc.SweepSetAside(ctx)
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsideKept {
		t.Fatalf("not settled after the stop: %+v", r)
	}
	if vm, _ := o.vms.Get(ctx, vmA); vm.Disks[0].ID == "d0" {
		t.Error("the rows were not replaced after the stop")
	}
	o.noDestroy()
}

// G4 (V3): with the guest's rows gone, neither the undo rule nor the
// finish rule applies: the row is left, logged once, named by health.
func TestSettleLeavesAGuestWithoutRows(t *testing.T) {
	for _, c := range []struct{ name, crash string }{{"the copy only (undo)", "finish"}, {"both exist (finish)", "keep row"}} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			o := newOverRig(t)
			logs := &logBuffer{}
			o.svc.log = slog.New(slog.NewTextHandler(logs, nil))
			o.crashAt(c.crash)
			delete(o.guests.vms, vmA)
			if err := o.vms.Delete(ctx, vmA); err != nil {
				t.Fatal(err)
			}
			copies, present := o.copies(), o.present()
			o.clearCalls()
			for range 3 {
				o.svc.SweepSetAside(ctx)
			}
			if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending {
				t.Fatalf("rows %+v", r)
			}
			if o.copies() != copies || (present == nil) != (o.present() == nil) {
				t.Errorf("copies %d (was %d), guest %v (was %v)", o.copies(), copies, o.present(), present)
			}
			if _, err := o.vms.Get(ctx, vmA); err == nil {
				t.Error("the guest's rows came back")
			}
			if cl := changed(o.host.took()); len(cl) != 0 {
				t.Errorf("the passes called %v", cl)
			}
			if n := logs.count("the guest's rows are gone"); n != 1 {
				t.Errorf("logged %d times", n)
			}
			if p := o.svc.SetAsideProbe(ctx); !strings.Contains(p, "left as it is") || !strings.Contains(p, "web") {
				t.Errorf("probe %q", p)
			}
		})
	}
}
