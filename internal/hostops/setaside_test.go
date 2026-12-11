package hostops

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

const copyName = vmA + "-20261210T160000Z"

// D6 (amendment 6): a copy's name is the guest's ID and the UTC second;
// only a name that parses names a dataset, under <root>/setaside.
func TestSetAsideNames(t *testing.T) {
	name, err := SetAsideName(vmA, time.Date(2026, 12, 10, 17, 0, 0, 0, time.FixedZone("x", 3600)))
	if err != nil || name != copyName {
		t.Fatalf("%q %v", name, err)
	}
	if _, err := SetAsideName("x", time.Now()); err == nil {
		t.Error("a bad guest ID")
	}
	for in, want := range map[string]bool{
		copyName: true,
		strings.ToUpper(vmA) + "-20261210T160000Z": false,
		copyName + "x":                  false,
		vmA + "-20261310T160000Z":       false,
		vmA + "20261210T160000Z":        false,
		vmA + "-20261210T160000Z/disk0": false,
		"../" + copyName:                false,
		"":                              false,
	} {
		if got, ok := ParseSetAsideName(in); ok != want || (ok && got != vmA) {
			t.Errorf("%q: %q %v", in, got, ok)
		}
		ds, err := testConf(t).SetAsideDataset("skeptest", in)
		if (err == nil) != want || (want && ds != "skeptest/skep/setaside/"+copyName) {
			t.Errorf("%q: %q %v", in, ds, err)
		}
	}
	if g, ok := setAsideGuest("skeptest/skep/setaside/" + copyName + "/disk0"); !ok || g != vmA {
		t.Error("setAsideGuest")
	}
	if _, ok := setAsideGuest("skeptest/skep/vm/" + vmA); ok {
		t.Error("setAsideGuest of a guest")
	}
}

// copyTreeLines is the copy of the VM vmA (two disks), with owner.
func copyTreeLines(top, owner string) string {
	return fsys(top, owner, 10) + vol(top+"/disk0", owner, diskA, 11) + vol(top+"/disk1", owner, diskA1, 12)
}

// V3, D6 step 4: a VM set aside is the container (made once), one rename
// of the top dataset, and a replica's protection on each dataset; the
// owner properties stay (no skep:replica_of, no inherit).
func TestSetAsideVMCommands(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	h, run, ds := vmTree(t, "")
	top := "skeptest/skep/setaside/" + copyName
	list := "zfs list -H -p -t filesystem,volume -o " + listCols + " "
	run.answers[list+"-r "+top] = []any{noSuchDataset(), copyTreeLines(top, vmA)}
	run.answers[list+"skeptest/skep/setaside"] = noSuchDataset()
	got, err := h.SetAsideGuest(ctx, "skeptest", o, copyName)
	if err != nil || got != top {
		t.Fatalf("%q %v", got, err)
	}
	want := []string{
		"zfs create -o canmount=off -o mountpoint=none skeptest/skep/setaside",
		"zfs rename " + ds + " " + top,
		"zfs set canmount=off " + top, "zfs set readonly=on " + top, "zfs set exec=off " + top, "zfs set setuid=off " + top,
		"zfs set devices=off " + top,
		"zfs set readonly=on " + top + "/disk0", "zfs set volmode=none " + top + "/disk0",
		"zfs set readonly=on " + top + "/disk1", "zfs set volmode=none " + top + "/disk1",
	}
	if m := mutations(run.calls); !reflect.DeepEqual(m, want) {
		t.Errorf("commands =\n%s\nwant\n%s", strings.Join(m, "\n"), strings.Join(want, "\n"))
	}
	// A copy already there: refused before any change.
	h, run, _ = vmTree(t, "")
	run.answers[list+"-r "+top] = copyTreeLines(top, vmA)
	if _, err := h.SetAsideGuest(ctx, "skeptest", o, copyName); err == nil {
		t.Error("set aside over a copy")
	}
	// Another guest's name: refused before any zfs call.
	h, run, _ = vmTree(t, "")
	if _, err := h.SetAsideGuest(ctx, "skeptest", o, vmB+"-20261210T160000Z"); err == nil {
		t.Error("another guest's name")
	}
	if m := mutations(run.calls); len(m) != 0 {
		t.Errorf("ran %v", m)
	}
}

// D7: the undo gives the VM's own properties back and renames the copy
// back, only into an empty place.
func TestUndoSetAsideCommands(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	top := "skeptest/skep/setaside/" + copyName
	final := "skeptest/skep/vm/" + vmA
	list := "zfs list -H -p -t filesystem,volume -o " + listCols + " "
	run := &script{answers: map[string]any{list + "-r " + top: copyTreeLines(top, vmA), list + final: noSuchDataset()}}
	h := testHost(t, run, true)
	if err := h.UndoSetAside(ctx, "skeptest", o, copyName); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"zfs inherit exec " + top, "zfs inherit setuid " + top, "zfs inherit devices " + top, "zfs inherit readonly " + top,
		"zfs set volmode=dev " + top + "/disk0", "zfs inherit readonly " + top + "/disk0",
		"zfs set volmode=dev " + top + "/disk1", "zfs inherit readonly " + top + "/disk1",
		"zfs rename " + top + " " + final,
	}
	if m := mutations(run.calls); !reflect.DeepEqual(m, want) {
		t.Errorf("commands =\n%s\nwant\n%s", strings.Join(m, "\n"), strings.Join(want, "\n"))
	}
	run = &script{answers: map[string]any{list + "-r " + top: copyTreeLines(top, vmA), list + final: fsys(final, vmA, 20)}}
	h = testHost(t, run, true)
	if err := h.UndoSetAside(ctx, "skeptest", o, copyName); err == nil {
		t.Error("renamed back over a dataset")
	}
	if m := mutations(run.calls); len(m) != 0 {
		t.Errorf("ran %v", m)
	}
}

// V9 (D17): a discard destroys only the one dataset a parsed name gives,
// under <root>/setaside, whose owner property names the guest: Skep's
// holds released first, a foreign hold or a clone refused, never -R or -f.
func TestDiscardSetAsideCommands(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	top := "skeptest/skep/setaside/" + copyName
	list := "zfs list -H -p -t filesystem,volume -o " + listCols + " -r " + top
	snaps := "zfs list -H -p -t snapshot -o " + listCols + " -r " + top
	snap := func(ds, refs, clones string) string {
		kv := []string{"createtxg", "100", "skep:vm_id", vmA, "userrefs", refs}
		if clones != "" {
			kv = append(kv, "clones", clones)
		}
		return zline(ds+"@skep-repl-1", "snapshot", kv...)
	}
	// Names refused before any zfs call.
	for _, name := range []string{"x", vmB + "-20261210T160000Z", copyName + "/disk0", "../vm/" + vmA, copyName + " -R"} {
		run := &script{answers: map[string]any{}}
		if _, err := testHost(t, run, true).DiscardSetAside(ctx, "skeptest", o, name); err == nil {
			t.Errorf("%q accepted", name)
		}
		if len(run.calls) != 0 {
			t.Errorf("%q: ran %v", name, run.calls)
		}
	}
	for _, c := range []struct {
		name      string
		answers   map[string]any
		want      []string
		reason    string
		notFound  bool
		released  []string
		otherFail bool
	}{
		{name: "release first", answers: map[string]any{list: copyTreeLines(top, vmA),
			snaps: snap(top, "0", "") + snap(top+"/disk0", "1", ""),
			"zfs holds -H " + top + "/disk0@skep-repl-1": top + "/disk0@skep-repl-1\tskep-repl\tThu Dec 10 16:00 2026\n"},
			want: []string{"zfs holds -H " + top + "/disk0@skep-repl-1", "zfs release skep-repl " + top + "/disk0@skep-repl-1",
				"zfs destroy -r " + top}, released: []string{top + "/disk0@skep-repl-1"}},
		{name: "foreign hold", answers: map[string]any{list: copyTreeLines(top, vmA), snaps: snap(top, "2", ""),
			"zfs holds -H " + top + "@skep-repl-1": top + "@skep-repl-1\tskep-repl\tx\n" + top + "@skep-repl-1\tkeep\tx\n"},
			want: []string{"zfs holds -H " + top + "@skep-repl-1"}, reason: models.ReasonHeld},
		{name: "clones", answers: map[string]any{list: copyTreeLines(top, vmA), snaps: snap(top+"/disk0", "0", "tank/skep/vm/x/disk0")},
			reason: models.ReasonHasClones},
		{name: "owner mismatch", answers: map[string]any{list: copyTreeLines(top, vmB)}, otherFail: true},
		{name: "a dataset of another shape", answers: map[string]any{list: copyTreeLines(top, vmA) + fsys(top+"/junk", vmA, 13)}, otherFail: true},
		{name: "gone", answers: map[string]any{list: noSuchDataset()}, notFound: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := &script{answers: c.answers}
			released, err := testHost(t, run, true).DiscardSetAside(ctx, "skeptest", o, copyName)
			switch {
			case c.reason != "":
				var me *models.Error
				if !errors.As(err, &me) || me.Code != models.CodeSetAsideRefused || me.Details["reason"] != c.reason {
					t.Fatalf("err %v", err)
				}
			case c.notFound:
				if !errors.Is(err, models.ErrNotFound) {
					t.Fatalf("err %v", err)
				}
			case c.otherFail:
				if err == nil {
					t.Fatal("accepted")
				}
			default:
				if err != nil || !reflect.DeepEqual(released, c.released) {
					t.Fatalf("%v %v", released, err)
				}
			}
			if m := mutations(run.calls); !reflect.DeepEqual(m, c.want) {
				t.Errorf("commands =\n%s\nwant\n%s", strings.Join(m, "\n"), strings.Join(c.want, "\n"))
			}
			for _, call := range run.calls {
				if strings.Contains(call, " -R") || strings.Contains(call, " -f") {
					t.Errorf("ran %s", call)
				}
			}
		})
	}
}

// D11: a snapshot delete refused for a clone under setaside says so in
// plain words, naming the copy's guest and the discard.
func TestHasClonesNamesTheSetAsideCopy(t *testing.T) {
	err := hasClones([]string{"skeptest/skep/setaside/" + vmB + "-20261210T160000Z/disk0"})
	if err == nil || !strings.Contains(err.Error(), "set-aside copy") || !strings.Contains(err.Error(), vmB) ||
		!strings.Contains(err.Error(), "skepctl ha set-aside discard") {
		t.Errorf("%v", err)
	}
}
