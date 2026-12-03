package main

import (
	"context"
	"fmt"
	"io"

	"github.com/greenbeanorg/skep/pkg/client"
	"github.com/greenbeanorg/skep/pkg/models"
)

const snapshotUsage = `usage:
  skepctl vm snapshot list VM [--json]
  skepctl vm snapshot create VM NAME [--description TEXT] [--wait] [--json]
  skepctl vm snapshot rollback VM SNAPSHOT [--destroy-newer] [--wait] [--json]
  skepctl vm snapshot delete VM SNAPSHOT [--wait] [--json]

VM is a VM's ID or name; SNAPSHOT is a snapshot's ID or name. A snapshot of
a running VM is crash-consistent. Rollback needs the VM stopped, and rolls
back to an older snapshot only with --destroy-newer, which destroys every
newer snapshot. Every command takes --server, and --node NODE: the node, by ID
or name, on which VM's name is looked up (default: the node skep-api runs on).`

// cloneNote is said wherever a clone is made (ADR 0010 decision 3).
const cloneNote = "Note: a clone is the same guest. It keeps the source's hostname, SSH host keys, and machine ID; change them inside the clone."

// guest is a VM or a jail as the snapshot commands name it.
type guest struct{ ID, Name string }

// snapshotKind is what the snapshot commands call for one kind of guest.
type snapshotKind struct {
	cmd, noun, usage, lookup string
	resolve                  func(ctx context.Context, c *client.Client, node, ref string) (guest, error)
	list                     func(*client.Client, context.Context, string) (models.SnapshotList, error)
	create                   func(*client.Client, context.Context, string, models.SnapshotCreate) (models.SnapshotCreated, error)
	rollback                 func(*client.Client, context.Context, string, string, models.SnapshotRollback) (models.Task, error)
	remove                   func(*client.Client, context.Context, string, string) (models.Task, error)
}

var vmSnapshots = snapshotKind{
	cmd: "vm", noun: "VM", usage: snapshotUsage, lookup: lookupUsage,
	resolve: func(ctx context.Context, c *client.Client, node, ref string) (guest, error) {
		vm, err := resolveVM(ctx, c, node, ref)
		return guest{vm.ID, vm.Name}, err
	},
	list: (*client.Client).Snapshots, create: (*client.Client).CreateSnapshot,
	rollback: (*client.Client).RollbackSnapshot, remove: (*client.Client).DeleteSnapshot,
}

func cmdSnapshot(ctx context.Context, args []string, e env) error {
	return cmdGuestSnapshot(ctx, args, e, vmSnapshots)
}

// cmdGuestSnapshot is "skepctl vm snapshot" and "skepctl jail snapshot".
func cmdGuestSnapshot(ctx context.Context, args []string, e env, k snapshotKind) error {
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, k.usage)
		return fmt.Errorf("missing %s snapshot command", k.cmd)
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		f := newReadFlags("skepctl "+k.cmd+" snapshot list", e)
		node := f.nodeFlag(k.lookup)
		pos, err := f.parse(rest, 1)
		if err != nil {
			return err
		}
		s, err := connect(e, *f.server)
		if err != nil {
			return err
		}
		defer s.client.Close()
		g, err := k.resolve(ctx, s.client, *node, pos[0])
		if err != nil {
			return s.explain(err)
		}
		list, err := k.list(s.client, ctx, g.ID)
		if err != nil {
			return s.explain(err)
		}
		return output(e, *f.json, list, func(w io.Writer) error { return printSnapshots(w, list) })
	case "create":
		f := newReadFlags("skepctl "+k.cmd+" snapshot create", e)
		node := f.nodeFlag(k.lookup)
		desc := f.set.String("description", "", "a description of the snapshot")
		wait := f.set.Bool("wait", false, "wait until the snapshot is taken")
		pos, err := f.parse(rest, 2)
		if err != nil {
			return err
		}
		s, err := connect(e, *f.server)
		if err != nil {
			return err
		}
		defer s.client.Close()
		g, err := k.resolve(ctx, s.client, *node, pos[0])
		if err != nil {
			return s.explain(err)
		}
		created, err := k.create(s.client, ctx, g.ID, models.SnapshotCreate{Name: pos[1], Description: *desc})
		if err != nil {
			return s.explain(err)
		}
		task := created.Task
		if *wait {
			if task, err = waitTask(ctx, s, task); err != nil {
				return err
			}
		}
		result := struct {
			Snapshot models.Snapshot `json:"snapshot"`
			Task     models.Task     `json:"task"`
		}{created.Snapshot, task}
		if err := output(e, *f.json, result, func(w io.Writer) error {
			fmt.Fprintf(w, "snapshot %s (%s) of %s, %s; task %s is %s\n", clean(created.Snapshot.Name), created.Snapshot.ID,
				clean(g.Name), consistencyText(created.Snapshot.Consistency), task.ID, task.Status)
			return nil
		}); err != nil {
			return err
		}
		return taskFailure(task)
	case "rollback", "delete":
		f := newReadFlags("skepctl "+k.cmd+" snapshot "+sub, e)
		node := f.nodeFlag(k.lookup)
		wait := f.set.Bool("wait", false, "wait until the task ends")
		var destroyNewer *bool
		if sub == "rollback" {
			destroyNewer = f.set.Bool("destroy-newer", false, "roll back to an older snapshot, destroying every newer one")
		}
		pos, err := f.parse(rest, 2)
		if err != nil {
			return err
		}
		s, err := connect(e, *f.server)
		if err != nil {
			return err
		}
		defer s.client.Close()
		g, err := k.resolve(ctx, s.client, *node, pos[0])
		if err != nil {
			return s.explain(err)
		}
		snap, err := k.resolveSnapshot(ctx, s.client, g, pos[1])
		if err != nil {
			return s.explain(err)
		}
		var task models.Task
		if sub == "rollback" {
			task, err = k.rollback(s.client, ctx, g.ID, snap.ID, models.SnapshotRollback{DestroyNewer: *destroyNewer})
		} else {
			task, err = k.remove(s.client, ctx, g.ID, snap.ID)
		}
		if err != nil {
			return s.explain(err)
		}
		if *wait {
			if task, err = waitTask(ctx, s, task); err != nil {
				return err
			}
		}
		if err := output(e, *f.json, task, func(w io.Writer) error {
			fmt.Fprintf(w, "%s %s of %s: task %s is %s\n", task.Type, clean(snap.Name), clean(g.Name), task.ID, task.Status)
			return nil
		}); err != nil {
			return err
		}
		return taskFailure(task)
	default:
		fmt.Fprintln(e.stderr, k.usage)
		return fmt.Errorf("unknown %s snapshot command %q", k.cmd, sub)
	}
}

// cmdClone is "skepctl vm clone VM NAME [--snapshot SNAPSHOT]".
func cmdClone(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl vm clone", e)
	node := f.nodeFlag(lookupUsage)
	snapRef := f.set.String("snapshot", "", "the snapshot to clone, by ID or name (default: take one now, named after the clone)")
	desc := f.set.String("description", "", "a description of the clone")
	wait := f.set.Bool("wait", false, "wait until the clone is provisioned")
	pos, err := f.parse(args, 2)
	if err != nil {
		return err
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	vm, err := resolveVM(ctx, s.client, *node, pos[0])
	if err != nil {
		return s.explain(err)
	}
	req := models.VMClone{Name: pos[1], Description: *desc}
	if *snapRef != "" {
		snap, err := vmSnapshots.resolveSnapshot(ctx, s.client, guest{vm.ID, vm.Name}, *snapRef)
		if err != nil {
			return s.explain(err)
		}
		req.SnapshotID = snap.ID
	}
	created, err := s.client.CloneVM(ctx, vm.ID, req)
	if err != nil {
		return s.explain(err)
	}
	task := created.Task
	if *wait {
		if task, err = waitTask(ctx, s, task); err != nil {
			return err
		}
	}
	result := struct {
		VM   models.VM   `json:"vm"`
		Task models.Task `json:"task"`
	}{created.VM, task}
	if err := output(e, *f.json, result, func(w io.Writer) error {
		fmt.Fprintf(w, "VM %s (%s) cloned from %s; task %s is %s\n", clean(created.VM.Name), created.VM.ID, clean(vm.Name), task.ID, task.Status)
		fmt.Fprintln(w, cloneNote)
		return nil
	}); err != nil {
		return err
	}
	if *f.json {
		// Said on stderr so the JSON stays parseable.
		fmt.Fprintln(e.stderr, cloneNote)
	}
	return taskFailure(task)
}

// resolveSnapshot finds a guest's snapshot by ID or by name.
func (k snapshotKind) resolveSnapshot(ctx context.Context, c *client.Client, g guest, ref string) (models.Snapshot, error) {
	list, err := k.list(c, ctx, g.ID)
	if err != nil {
		return models.Snapshot{}, err
	}
	for _, sn := range list.Items {
		if sn.ID == ref || sn.Name == ref {
			return sn, nil
		}
	}
	return models.Snapshot{}, fmt.Errorf("%s %s has no snapshot %q", k.noun, clean(g.Name), clean(ref))
}

func consistencyText(c string) string {
	if c == "crash_consistent" {
		return "crash-consistent (taken while running)"
	}
	return c
}

func printSnapshots(w io.Writer, l models.SnapshotList) error {
	t := newTable(w)
	fmt.Fprintln(t, "NAME\tCREATED\tCONSISTENCY\tUSED\tCLONES\tID")
	for _, sn := range l.Items {
		name := clean(sn.Name)
		if !sn.Provisioned {
			name += " (not provisioned)"
		}
		used := "-"
		if sn.Observed != nil {
			used = fmtBytes(uint64(sn.Observed.UsedBytes))
			if !sn.Observed.Exists {
				used = "missing"
			}
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%d\t%s\n", name, fmtTime(sn.CreatedAt), sn.Consistency, used, len(sn.Clones), sn.ID)
	}
	return t.Flush()
}
