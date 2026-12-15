package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

const guestBackupUsage = `usage:
  skepctl %[1]s backup create %[2]s [--wait] [--json]
  skepctl %[1]s backup job show %[2]s [--json]
  skepctl %[1]s backup job set %[2]s [--keep N] [--json]
  skepctl %[1]s backup job off %[2]s [--json]

create backs the %[3]s up now into its node's backup directory: one file that
holds every disk's contents in full. A running %[3]s is backed up as it is at
one instant (crash-consistent). --wait follows the task and prints the file's
name and size, and what keep N removed.

job set gives the %[3]s a daily backup at its node's backup.daily_hour (UTC),
keeping the newest N of its backup files (--keep, 1 to 365, default 7): after
every backup of the %[3]s, by hand too, older files of it are removed. job off
ends the daily backup and removes no file. job show prints the job, the hour,
the last daily backup and the next. Every command takes --server, and --node
NODE: the node, by ID or name, on which %[2]s's name is looked up.`

const backupUsage = `usage: skepctl backup <command>

commands:
  list [--node N]                                   the backup files a node's directory holds
  restore BACKUP_ID --node N [--name NAME] [--pool P] [--wait]
                                                    restore a backup as a new guest on node N
  restore BACKUP_ID --node N --over [--guest-name NAME] [--wait]
                                                    restore it over the stopped guest it was made from

restore creates a new guest from the file with a new ID and new MAC addresses,
named NAME (default: the backup's name), in pool P (default: the backup's pool
when node N has it). It changes nothing that exists, so it asks for no
confirmation.

restore --over puts the backup's disks and settings on the guest it was made
from, which must be stopped, on node N, the node that owns it; the guest keeps
its ID, name and MAC addresses. Its present disks and snapshots are set aside,
not destroyed (see "skepctl ha set-aside"). It asks for the guest's name typed
back, or takes --guest-name without a terminal. Every command takes --server
and --json.`

// cmdGuestBackup is "skepctl vm backup" and "skepctl jail backup" (ADR
// 0014 amendment 5).
func cmdGuestBackup(ctx context.Context, args []string, e env, k replicationKind) error {
	arg := "VM"
	if k.apiKind == "container" {
		arg = "JAIL"
	}
	usage := fmt.Sprintf(guestBackupUsage, k.cmd, arg, k.noun)
	if len(args) > 0 && args[0] == "job" {
		return cmdGuestBackupJob(ctx, args[1:], e, k, usage)
	}
	if len(args) == 0 || args[0] != "create" {
		fmt.Fprintln(e.stderr, usage)
		if len(args) == 0 {
			return fmt.Errorf("missing %s backup command", k.cmd)
		}
		return fmt.Errorf("unknown %s backup command %q", k.cmd, args[0])
	}
	f := newReadFlags("skepctl "+k.cmd+" backup create", e)
	node := f.nodeFlag(k.lookup)
	wait := f.set.Bool("wait", false, "wait until the backup ends")
	pos, err := f.parse(args[1:], 1)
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
	started, err := s.client.BackupGuest(ctx, k.apiKind, g.ID)
	if err != nil {
		return s.explain(err)
	}
	t := started.Task
	if *wait {
		if t, err = waitTask(ctx, s, t); err != nil {
			return err
		}
	}
	var doc any = t
	if *f.json && !*wait {
		doc = started
	}
	if err := output(e, *f.json, doc, func(w io.Writer) error {
		fmt.Fprintf(w, "backing up %s: task %s is %s\n", clean(g.Name), t.ID, t.Status)
		var res models.BackupResult
		if t.Status == models.TaskSucceeded && decodeResult(t.Result, &res) == nil && res.File != "" {
			fmt.Fprintf(w, "file %s, %d bytes\n", clean(res.File), res.SizeBytes)
			printKeep(w, res.Keep)
		}
		if started.KeepNotApplied != "" {
			fmt.Fprintln(w, clean(started.KeepNotApplied))
		}
		return nil
	}); err != nil {
		return err
	}
	return taskFailure(t)
}

// printKeep prints what keep N did (step 9a-3c, D25).
func printKeep(w io.Writer, k *models.BackupKeep) {
	if k == nil {
		return
	}
	switch {
	case k.Problem != "":
		fmt.Fprintf(w, "keep %d: %s\n", k.Keep, clean(k.Problem))
	case len(k.Removed) == 0:
		fmt.Fprintf(w, "keep %d: nothing removed\n", k.Keep)
	default:
		fmt.Fprintf(w, "keep %d: removed %d older backup file(s):\n", k.Keep, len(k.Removed))
		for _, r := range k.Removed {
			fmt.Fprintf(w, "  %s (backup %s, %d bytes)\n", clean(r.File), r.BackupID, r.Bytes)
		}
	}
	if k.LeftAlone > 0 {
		fmt.Fprintf(w, "left alone: %d entr(ies) of the guest's subdirectory that are not its backup files as Skep names them\n", k.LeftAlone)
	}
	for _, n := range k.NotRemoved {
		fmt.Fprintf(w, "not removed: %s: %s\n", clean(n.File), clean(n.Error))
	}
}

// cmdGuestBackupJob is "skepctl vm|jail backup job show|set|off" (step
// 9a-3c, D25).
func cmdGuestBackupJob(ctx context.Context, args []string, e env, k replicationKind, usage string) error {
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, usage)
		return fmt.Errorf("missing %s backup job command", k.cmd)
	}
	sub := args[0]
	f := newReadFlags("skepctl "+k.cmd+" backup job "+sub, e)
	node := f.nodeFlag(k.lookup)
	var keep *int
	switch sub {
	case "show", "off":
	case "set":
		keep = f.set.Int("keep", models.DefaultBackupKeep, "how many of the guest's backup files to keep, 1 to 365")
	default:
		fmt.Fprintln(e.stderr, usage)
		return fmt.Errorf("unknown %s backup job command %q", k.cmd, sub)
	}
	pos, err := f.parse(args[1:], 1)
	if err != nil {
		return err
	}
	if keep != nil && (*keep < models.MinBackupKeep || *keep > models.MaxBackupKeep) {
		return fmt.Errorf("skepctl %s backup job set: --keep must be from 1 to 365", k.cmd)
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
	var v models.BackupJobView
	switch sub {
	case "show":
		v, err = s.client.BackupJob(ctx, k.apiKind, g.ID)
	case "set":
		v, err = s.client.SetBackupJob(ctx, k.apiKind, g.ID, models.BackupJobSetRequest{Enabled: boolPtr(true), Keep: keep})
	case "off":
		v, err = s.client.SetBackupJob(ctx, k.apiKind, g.ID, models.BackupJobSetRequest{Enabled: boolPtr(false)})
	}
	if err != nil {
		return s.explain(err)
	}
	return output(e, *f.json, v, func(w io.Writer) error { return printBackupJob(w, g, v, sub, time.Now()) })
}

func boolPtr(b bool) *bool { return &b }

func printBackupJob(w io.Writer, g guest, v models.BackupJobView, sub string, now time.Time) error {
	if v.Outcome == "unchanged" {
		fmt.Fprintln(w, "unchanged")
	}
	if v.Job == nil {
		fmt.Fprintf(w, "%s has no daily backup job\n", clean(g.Name))
		if sub == "off" {
			fmt.Fprintln(w, "no backup file was removed")
		}
	} else {
		fmt.Fprintf(w, "%s is backed up daily at %02d:00 UTC, keeping its newest %d backup files\n", clean(g.Name), v.DailyHour, v.Job.Keep)
	}
	sc := v.Schedule
	if sc == nil {
		return nil
	}
	if l := sc.LastDaily; l != nil {
		at := ""
		if l.StartedAt != nil {
			at = " started " + l.StartedAt.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(w, "last daily backup: task %s%s, %s", l.TaskID, at, l.Status)
		if l.Status != models.TaskSucceeded && (l.Reason != "" || l.ErrorCode != "") {
			fmt.Fprintf(w, " (%s)", clean(firstOf(l.Reason, l.ErrorCode)))
		}
		fmt.Fprintln(w)
	} else if v.Job != nil {
		fmt.Fprintln(w, "last daily backup: none yet")
	}
	if r := sc.LastRefusal; r != nil {
		fmt.Fprintf(w, "last refused: %s %s: %s\n", r.At.UTC().Format(time.RFC3339), clean(r.Reason), clean(r.Message))
	}
	if sc.FailuresInARow > 0 {
		fmt.Fprintf(w, "failures in a row: %d\n", sc.FailuresInARow)
	}
	switch {
	case v.Job == nil:
	case sc.Waiting != "":
		fmt.Fprintf(w, "next daily backup: waiting (%s): %s\n", sc.Waiting, clean(sc.WaitingMessage))
	case sc.NextRunAt != nil:
		fmt.Fprintf(w, "next daily backup: %s\n", sc.NextRunAt.UTC().Format(time.RFC3339))
	default:
		fmt.Fprintln(w, "next daily backup: after the backup that runs now")
	}
	return nil
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// decodeResult reads a task's result into v.
func decodeResult(result any, v any) error {
	b, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// cmdBackup is "skepctl backup list|restore".
func cmdBackup(ctx context.Context, args []string, e env) error {
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, backupUsage)
		return errors.New("missing backup command")
	}
	switch args[0] {
	case "list":
		return backupList(ctx, args[1:], e)
	case "restore":
		return backupRestore(ctx, args[1:], e)
	case "help", "-h", "-help", "--help":
		fmt.Fprintln(e.stdout, backupUsage)
		return nil
	}
	fmt.Fprintln(e.stderr, backupUsage)
	return fmt.Errorf("unknown backup command %q", args[0])
}

func backupList(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl backup list", e)
	node := f.nodeFlag("list the backup files of this node, by ID or name (default: the node skep-api runs on)")
	if _, err := f.parse(args, 0); err != nil {
		return err
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	l, err := s.client.Node(*node).Backups(ctx)
	if err != nil {
		return s.explain(err)
	}
	return output(e, *f.json, l, func(w io.Writer) error { return printBackups(w, l) })
}

func printBackups(w io.Writer, l models.BackupList) error {
	switch {
	case !l.Configured:
		fmt.Fprintln(w, "this node has no backup directory (backup.directory in agent.json)")
		return nil
	case l.Directory != nil && !l.Directory.OK:
		fmt.Fprintf(w, "the backup directory %s is not safe: %s\n", clean(l.Directory.Directory), clean(l.Directory.Problem))
	}
	if len(l.Items) == 0 && len(l.Unfinished) == 0 {
		fmt.Fprintln(w, "no backup files")
		return nil
	}
	t := newTable(w)
	fmt.Fprintln(t, "BACKUP\tNAME\tKIND\tCREATED\tBYTES\tNODE")
	for _, b := range l.Items {
		if b.Error != "" {
			continue
		}
		created := ""
		if b.Created != nil {
			created = b.Created.UTC().Format(time.RFC3339)
		}
		dup := ""
		if b.Duplicate {
			dup = " (duplicate)"
		}
		fmt.Fprintf(t, "%s%s\t%s\t%s\t%s\t%d\t%s\n", b.BackupID, dup, clean(b.Name), b.Kind, created, b.SizeBytes, clean(b.NodeName))
	}
	if err := t.Flush(); err != nil {
		return err
	}
	for _, b := range l.Items {
		if b.Error != "" {
			fmt.Fprintf(w, "unreadable: %s (%d bytes): %s\n", clean(b.Path), b.SizeBytes, clean(b.Error))
		}
	}
	for _, u := range l.Unfinished {
		fmt.Fprintf(w, "unfinished: %s (%d bytes)\n", clean(u.Path), u.SizeBytes)
	}
	return nil
}

func backupRestore(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl backup restore", e)
	node := f.nodeFlag("the node whose backup directory holds the file, by ID or name; the guest is made there")
	name := f.set.String("name", "", "the new guest's name (default: the backup's name)")
	pool := f.set.String("pool", "", "the pool for the new guest (default: the backup's pool, when the node has it)")
	over := f.set.Bool("over", false, "restore over the stopped guest the backup was made from")
	typedName := f.set.String("guest-name", "", "with --over: the guest's name, typed back; without it skepctl asks on the terminal")
	wait := f.set.Bool("wait", false, "wait until the restore ends")
	pos, err := f.parse(args, 1)
	if err != nil {
		return err
	}
	if *node == "" {
		return errors.New("skepctl backup restore: --node is required")
	}
	if !uuidRE.MatchString(pos[0]) {
		return fmt.Errorf("skepctl backup restore: %q is not a backup ID", pos[0])
	}
	if *over && (*name != "" || *pool != "") {
		return errors.New("skepctl backup restore: --over takes no --name or --pool: the guest is the one the backup was made from; nothing was sent")
	}
	if !*over && *typedName != "" {
		return errors.New("skepctl backup restore: --guest-name goes with --over")
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	req := models.RestoreRequest{BackupID: pos[0], Mode: models.RestoreNew, Name: *name, Pool: *pool}
	if *over {
		req.Mode = models.RestoreOver
		if err := confirmOver(ctx, e, s, *node, pos[0], typedName); err != nil {
			return err
		}
	}
	res, err := s.client.Node(*node).Restore(ctx, req)
	if err != nil {
		return s.explain(err)
	}
	t := res.Task
	if *wait {
		if t, err = waitTask(ctx, s, t); err != nil {
			return err
		}
		res.Task = t
	}
	if err := output(e, *f.json, res, func(w io.Writer) error {
		if res.Mode == models.RestoreOver {
			fmt.Fprintf(w, "restoring backup %s over the %s %s (%s) on %s, its present datasets set aside as %s: task %s is %s\n", pos[0],
				res.Kind, clean(res.Name), res.GuestID, clean(*node), res.SetAsideID, t.ID, t.Status)
			return nil
		}
		fmt.Fprintf(w, "restoring backup %s as the new %s %s (%s) in pool %s on %s: task %s is %s\n", pos[0], res.Kind, clean(res.Name),
			res.GuestID, clean(res.Pool), clean(*node), t.ID, t.Status)
		return nil
	}); err != nil {
		return err
	}
	return taskFailure(t)
}

// confirmOver prints what a restore over the original does and asks for
// the guest's name typed back (D19), unless --guest-name gave it.
func confirmOver(ctx context.Context, e env, s *session, node, backupID string, typed *string) error {
	l, err := s.client.Node(node).Backups(ctx)
	if err != nil {
		return s.explain(err)
	}
	var b *models.BackupFile
	for i := range l.Items {
		if l.Items[i].BackupID == backupID {
			b = &l.Items[i]
		}
	}
	if b == nil {
		return fmt.Errorf("the node's backup directory has no backup %s; nothing was sent", backupID)
	}
	if *typed == "" {
		taken := "at an unknown time"
		if b.Created != nil {
			taken = b.Created.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(e.stdout, "Restore backup %s of %s, taken %s, over the %s %s (%s) on %s.\n", backupID,
			clean(b.Name), taken, b.Kind, clean(b.Name), b.GuestID, clean(node))
		fmt.Fprintln(e.stdout, "The guest must be stopped. Its present disks and snapshots are set aside, not destroyed;")
		fmt.Fprintln(e.stdout, "they stay until you discard them (skepctl ha set-aside list --node "+clean(node)+").")
		got, err := e.readLine(ctx, "Type the guest's name to confirm: ")
		if err != nil {
			return fmt.Errorf("%w; or pass --guest-name", err)
		}
		*typed = strings.TrimSpace(got)
	}
	if *typed != b.Name {
		return errors.New("the name typed is not the guest's; nothing was sent")
	}
	return nil
}
