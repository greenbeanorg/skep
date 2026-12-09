package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

const replicationUsage = `usage:
  skepctl %[1]s replication show %[2]s [--json]
  skepctl %[1]s replication set %[2]s --target NODE [--interval DURATION] [--json]
  skepctl %[1]s replication off %[2]s [--json]
  skepctl %[1]s replication run %[2]s [--wait] [--json]

%[2]s is a %[3]s's ID or name. set copies the %[3]s to another node (by ID or name)
every DURATION (default 15m, at least 1m) and starts the first copy at once;
off stops replicating it and removes its replication snapshots on its node;
run copies it now. Every command takes --server, and --node NODE: the node,
by ID or name, on which %[2]s's name is looked up.`

// replicationKind is the kind of guest the replication commands name.
type replicationKind struct {
	snapshotKind
	// apiKind is the guest kind of the API: "vm" or "container".
	apiKind string
}

var (
	vmReplication   = replicationKind{vmSnapshots, "vm"}
	jailReplication = replicationKind{jailSnapshots, "container"}
)

// cmdReplication is "skepctl vm replication" and "skepctl jail
// replication" (ADR 0014 amendment 3).
func cmdReplication(ctx context.Context, args []string, e env, k replicationKind) error {
	arg := "VM"
	if k.apiKind == "container" {
		arg = "JAIL"
	}
	usage := fmt.Sprintf(replicationUsage, k.cmd, arg, k.noun)
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, usage)
		return fmt.Errorf("missing %s replication command", k.cmd)
	}
	sub, rest := args[0], args[1:]
	f := newReadFlags("skepctl "+k.cmd+" replication "+sub, e)
	node := f.nodeFlag(k.lookup)
	var target *string
	var interval *time.Duration
	var wait *bool
	switch sub {
	case "show", "off":
	case "set":
		target = f.set.String("target", "", "the node to copy to, by ID or name")
		interval = f.set.Duration("interval", 15*time.Minute, "how often to copy (at least 1m)")
	case "run":
		wait = f.set.Bool("wait", false, "wait until the copy ends")
	default:
		fmt.Fprintln(e.stderr, usage)
		return fmt.Errorf("unknown %s replication command %q", k.cmd, sub)
	}
	pos, err := f.parse(rest, 1)
	if err != nil {
		return err
	}
	if target != nil {
		if *target == "" {
			return fmt.Errorf("skepctl %s replication set: --target is required", k.cmd)
		}
		if *interval < time.Minute || *interval%time.Second != 0 {
			return fmt.Errorf("skepctl %s replication set: --interval must be whole seconds, at least 1m", k.cmd)
		}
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
	switch sub {
	case "show":
		v, err := s.client.Replication(ctx, k.apiKind, g.ID)
		if err != nil {
			return s.explain(err)
		}
		return output(e, *f.json, v, func(w io.Writer) error { return printReplication(w, g, v, time.Now()) })
	case "set", "off":
		req := models.ReplicationSetRequest{}
		if sub == "set" {
			secs := int64(*interval / time.Second)
			req.Target, req.IntervalS = target, &secs
		}
		res, err := s.client.SetReplication(ctx, k.apiKind, g.ID, req)
		if err != nil {
			return s.explain(err)
		}
		return output(e, *f.json, res, func(w io.Writer) error { return printReplicationSet(w, g, res) })
	}
	t, err := s.client.RunReplication(ctx, k.apiKind, g.ID)
	if err != nil {
		return s.explain(err)
	}
	if *wait {
		if t, err = waitTask(ctx, s, t); err != nil {
			return err
		}
	}
	if err := output(e, *f.json, t, func(w io.Writer) error {
		fmt.Fprintf(w, "copying %s to its replication target: task %s is %s\n", clean(g.Name), t.ID, t.Status)
		return nil
	}); err != nil {
		return err
	}
	return taskFailure(t)
}

func printReplication(w io.Writer, g guest, v models.ReplicationView, now time.Time) error {
	if v.Setting == nil {
		fmt.Fprintf(w, "%s is not replicated\n", clean(g.Name))
		return nil
	}
	fmt.Fprintf(w, "%s is copied to %s (%s) every %s\n", clean(g.Name), clean(v.Setting.TargetName), v.Setting.Target,
		time.Duration(v.Setting.IntervalS)*time.Second)
	switch {
	case v.Replica == nil && v.ReplicaError != nil:
		fmt.Fprintf(w, "replica: unknown (%s: %s)\n", v.ReplicaError.Code, clean(v.ReplicaError.Message))
	case v.Replica == nil || v.Replica.State == "none":
		fmt.Fprintln(w, "replica: none yet")
	default:
		base := "none"
		if v.Replica.Base != nil {
			base = v.Replica.Base.Snapshot
		}
		age := ""
		if v.Replica.ReceivedAt != nil {
			age = ", received " + now.Sub(*v.Replica.ReceivedAt).Truncate(time.Second).String() + " ago"
		}
		fmt.Fprintf(w, "replica: %s at %s%s\n", v.Replica.State, base, age)
		if len(v.Replica.MissingBridges) > 0 {
			fmt.Fprintf(w, "the target lacks the bridges: %v\n", v.Replica.MissingBridges)
		}
	}
	if v.RunTaskID != "" {
		fmt.Fprintf(w, "a copy is in progress: task %s\n", v.RunTaskID)
	}
	printSchedule(w, v, now)
	return nil
}

// fullCopyNote is printed when the replica is ready and the next copy
// will be a full one.
const fullCopyNote = "the next copy will be a full copy: this node no longer holds the snapshot the replica is at " +
	"(after a rollback of the guest, for one); until then the replica can hold newer data than the guest. " +
	"A full copy needs room for two copies on the target."

// printSchedule prints the schedule part of replication show: the age of
// the replica, whether it is late, the next copy or why it waits (the
// reason, then its message), the
// last failed run, and the full-copy note.
func printSchedule(w io.Writer, v models.ReplicationView, now time.Time) {
	sc := v.Schedule
	if sc == nil {
		return
	}
	switch {
	case sc.AgeS != nil:
		late := ""
		if sc.Late {
			late = " (late)"
		}
		fmt.Fprintf(w, "last accepted copy: %s ago%s\n", (time.Duration(*sc.AgeS) * time.Second).String(), late)
	case sc.Late:
		fmt.Fprintln(w, "last accepted copy: none (late)")
	}
	switch {
	case v.RunTaskID != "":
	case sc.Waiting != "" && sc.WaitingMessage != "":
		fmt.Fprintf(w, "next copy: waiting (%s): %s\n", clean(sc.Waiting), clean(sc.WaitingMessage))
	case sc.Waiting != "":
		fmt.Fprintf(w, "next copy: waiting (%s)\n", clean(sc.Waiting))
	case sc.NextRunAt != nil:
		in := sc.NextRunAt.Sub(now).Truncate(time.Second)
		if in <= 0 {
			fmt.Fprintln(w, "next copy: due now")
		} else {
			fmt.Fprintf(w, "next copy: in %s\n", in)
		}
	}
	if r := sc.LastRun; r != nil && r.Status != models.TaskSucceeded && r.Status.Terminal() && r.Status != models.TaskCancelled {
		why := r.ErrorCode
		if r.Reason != "" {
			why += " (" + r.Reason + ")"
		}
		fmt.Fprintf(w, "last run failed: task %s: %s\n", r.TaskID, clean(why))
	}
	if sc.FailuresInARow > 1 {
		fmt.Fprintf(w, "failures in a row: %d\n", sc.FailuresInARow)
	}
	if sc.NextMode == "full" && v.Replica != nil && v.Replica.State == models.ReplicaReady {
		fmt.Fprintln(w, fullCopyNote)
	}
}

func printReplicationSet(w io.Writer, g guest, res models.ReplicationSetResult) error {
	switch {
	case res.Setting == nil && res.Outcome == "unchanged":
		fmt.Fprintf(w, "%s was not replicated; nothing changed\n", clean(g.Name))
	case res.Setting == nil:
		fmt.Fprintf(w, "%s is no longer replicated", clean(g.Name))
		if res.TaskID != "" {
			fmt.Fprintf(w, "; task %s removes its replication snapshots", res.TaskID)
		}
		fmt.Fprintln(w)
	default:
		fmt.Fprintf(w, "%s: copied to %s every %s (%s)\n", clean(g.Name), clean(res.Setting.TargetName),
			time.Duration(res.Setting.IntervalS)*time.Second, res.Outcome)
		if res.TaskID != "" {
			fmt.Fprintf(w, "the first copy is task %s\n", res.TaskID)
		}
	}
	if res.FirstRunRefused != nil {
		fmt.Fprintf(w, "the copy did not start: %s: %s\n", res.FirstRunRefused.Code, clean(res.FirstRunRefused.Message))
	}
	if res.ClearRefused != nil {
		fmt.Fprintf(w, "its replication snapshots were not cleared: %s: %s\n", res.ClearRefused.Code, clean(res.ClearRefused.Message))
	}
	if l := res.ReplicaLeft; l != nil {
		fmt.Fprintf(w, "replica left on %s (%s): %s\n", clean(l.TargetName), clean(l.Reason), clean(l.Message))
	}
	return nil
}
