package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/greenbeanorg/skep/pkg/client"
	"github.com/greenbeanorg/skep/pkg/models"
)

const jailUsage = `usage:
  skepctl jail list [--node NODE] [--json]
  skepctl jail show JAIL [--json]
  skepctl jail create -f FILE [--node NODE] [--wait] [--json]    FILE is a JSON jail definition, - for stdin
  skepctl jail start JAIL [--wait] [--json]
  skepctl jail stop JAIL [--timeout SECONDS] [--wait] [--json]
  skepctl jail restart JAIL [--timeout SECONDS] [--wait] [--json]
  skepctl jail delete JAIL [--wait] [--json]        destroys the jail's dataset and its snapshots
  skepctl jail clone JAIL NAME [--snapshot SNAPSHOT] [--wait] [--json]
  skepctl jail console-log JAIL [--json]            the end of the console log of its last start
  skepctl jail snapshot list|create|rollback|delete ...   see "skepctl jail snapshot"
  skepctl jail replication show|set|off|run ...          see "skepctl jail replication"
  skepctl jail ha show|on|off ...                        see "skepctl jail ha"
  skepctl jail move JAIL --to NODE | move show|abort JAIL see "skepctl jail move"
  skepctl jail backup create JAIL [--wait] [--json]        see "skepctl jail backup"

JAIL is a jail's ID or its name. NODE is another node of the cluster, by ID
or name: "jail list" lists its jails, "jail create" creates the jail on it,
and every other command takes --node NODE too, to say on which node JAIL's
name is looked up (default: the node skep-api runs on). The operation itself
goes by the jail's ID, which the server routes to the node that has the jail.
There is no force stop: --timeout is the seconds between SIGTERM and SIGKILL.
--wait follows the task until it ends and fails when the task fails. Every
command takes --server.`

const jailSnapshotUsage = `usage:
  skepctl jail snapshot list JAIL [--json]
  skepctl jail snapshot create JAIL NAME [--description TEXT] [--wait] [--json]
  skepctl jail snapshot rollback JAIL SNAPSHOT [--destroy-newer] [--wait] [--json]
  skepctl jail snapshot delete JAIL SNAPSHOT [--wait] [--json]

JAIL is a jail's ID or name; SNAPSHOT is a snapshot's ID or name. Rollback
needs the jail stopped, and rolls back to an older snapshot only with
--destroy-newer, which destroys every newer snapshot. Every command takes
--server, and --node NODE: the node, by ID or name, on which JAIL's name is
looked up (default: the node skep-api runs on).`

// jailLookupUsage is the usage of --node on a command that names a jail.
const jailLookupUsage = "the node on which the jail's name is looked up, by ID or name (default: the node skep-api runs on)"

// jailCloneNote is said wherever a jail clone is made (ADR 0010 decision 3).
const jailCloneNote = "Note: a clone is the same guest. Its SSH host keys (/etc/ssh) and /etc/hostid are the source's; regenerate the host keys inside the clone before it shares a network with the source."

var jailSnapshots = snapshotKind{
	cmd: "jail", noun: "jail", usage: jailSnapshotUsage, lookup: jailLookupUsage,
	resolve: func(ctx context.Context, c *client.Client, node, ref string) (guest, error) {
		j, err := resolveJail(ctx, c, node, ref)
		return guest{j.ID, j.Name}, err
	},
	list: (*client.Client).ContainerSnapshots, create: (*client.Client).CreateContainerSnapshot,
	rollback: (*client.Client).RollbackContainerSnapshot, remove: (*client.Client).DeleteContainerSnapshot,
}

func cmdJail(ctx context.Context, args []string, e env) error {
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, jailUsage)
		return errors.New("missing jail command")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "snapshot":
		return cmdGuestSnapshot(ctx, rest, e, jailSnapshots)
	case "replication":
		return cmdReplication(ctx, rest, e, jailReplication)
	case "move":
		return cmdMove(ctx, rest, e, jailReplication)
	case "ha":
		return cmdGuestHA(ctx, rest, e, jailReplication)
	case "backup":
		return cmdGuestBackup(ctx, rest, e, jailReplication)
	case "clone":
		return cmdJailClone(ctx, rest, e)
	case "list":
		f := newReadFlags("skepctl jail list", e)
		node := f.nodeFlag("list the jails of this node, by ID or name (default: the node skep-api runs on)")
		if _, err := f.parse(rest, 0); err != nil {
			return err
		}
		s, err := connect(e, *f.server)
		if err != nil {
			return err
		}
		defer s.client.Close()
		list, err := allJails(ctx, s.client.Node(*node))
		if err != nil {
			return s.explain(err)
		}
		return output(e, *f.json, list, func(w io.Writer) error { return printJails(w, list) })
	case "show", "console-log":
		f := newReadFlags("skepctl jail "+sub, e)
		node := f.nodeFlag(jailLookupUsage)
		pos, err := f.parse(rest, 1)
		if err != nil {
			return err
		}
		s, err := connect(e, *f.server)
		if err != nil {
			return err
		}
		defer s.client.Close()
		j, err := resolveJail(ctx, s.client, *node, pos[0])
		if err != nil {
			return s.explain(err)
		}
		if sub == "show" {
			return output(e, *f.json, j, func(w io.Writer) error { return printJail(w, j) })
		}
		log, err := s.client.ContainerConsoleLog(ctx, j.ID)
		if err != nil {
			return s.explain(err)
		}
		if log.Truncated && !*f.json {
			// On stderr, so that standard output is the log alone.
			fmt.Fprintln(e.stderr, "(only the end of the console log; its beginning was cut)")
		}
		return output(e, *f.json, log, func(w io.Writer) error {
			_, err := io.WriteString(w, log.Text)
			if err == nil && log.Text != "" && !strings.HasSuffix(log.Text, "\n") {
				_, err = io.WriteString(w, "\n")
			}
			return err
		})
	case "create":
		f := newReadFlags("skepctl jail create", e)
		node := f.nodeFlag("the node to create the jail on, by ID or name (default: the node skep-api runs on)")
		file := f.set.String("f", "", "the jail definition: a JSON file, or - for standard input")
		wait := f.set.Bool("wait", false, "wait until the jail is provisioned")
		if _, err := f.parse(rest, 0); err != nil {
			return err
		}
		if *file == "" {
			return errors.New("-f FILE is required")
		}
		req, err := readJailDefinition(e, *file)
		if err != nil {
			return err
		}
		s, err := connect(e, *f.server)
		if err != nil {
			return err
		}
		defer s.client.Close()
		created, err := s.client.Node(*node).CreateContainer(ctx, req)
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
			Container models.Container `json:"container"`
			Task      models.Task      `json:"task"`
		}{created.Container, task}
		if err := output(e, *f.json, result, func(w io.Writer) error {
			fmt.Fprintf(w, "jail %s (%s) created; task %s is %s\n", clean(created.Container.Name), created.Container.ID, task.ID, task.Status)
			return nil
		}); err != nil {
			return err
		}
		return taskFailure(task)
	case "start", "stop", "restart", "delete":
		f := newReadFlags("skepctl jail "+sub, e)
		node := f.nodeFlag(jailLookupUsage)
		wait := f.set.Bool("wait", false, "wait until the task ends")
		var timeout *int
		if sub == "stop" || sub == "restart" {
			timeout = f.set.Int("timeout", 0, "seconds between SIGTERM and SIGKILL (default: the host's containers.stop_timeout_seconds, at most 300)")
		}
		pos, err := f.parse(rest, 1)
		if err != nil {
			return err
		}
		s, err := connect(e, *f.server)
		if err != nil {
			return err
		}
		defer s.client.Close()
		j, err := resolveJail(ctx, s.client, *node, pos[0])
		if err != nil {
			return s.explain(err)
		}
		var task models.Task
		if sub == "delete" {
			task, err = s.client.DeleteContainer(ctx, j.ID)
		} else {
			act := models.ContainerAction{Action: sub}
			if timeout != nil && *timeout != 0 {
				act.Timeout = timeout
			}
			task, err = s.client.ContainerAction(ctx, j.ID, act)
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
			fmt.Fprintf(w, "%s %s: task %s is %s\n", task.Type, clean(j.Name), task.ID, task.Status)
			return nil
		}); err != nil {
			return err
		}
		return taskFailure(task)
	default:
		fmt.Fprintln(e.stderr, jailUsage)
		return fmt.Errorf("unknown jail command %q", sub)
	}
}

// cmdJailClone is "skepctl jail clone JAIL NAME [--snapshot SNAPSHOT]".
func cmdJailClone(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl jail clone", e)
	node := f.nodeFlag(jailLookupUsage)
	snapRef := f.set.String("snapshot", "", "the snapshot to clone, by ID or name (default: take one now, named after the clone)")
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
	j, err := resolveJail(ctx, s.client, *node, pos[0])
	if err != nil {
		return s.explain(err)
	}
	req := models.ContainerClone{Name: pos[1]}
	if *snapRef != "" {
		snap, err := jailSnapshots.resolveSnapshot(ctx, s.client, guest{j.ID, j.Name}, *snapRef)
		if err != nil {
			return s.explain(err)
		}
		req.SnapshotID = snap.ID
	}
	created, err := s.client.CloneContainer(ctx, j.ID, req)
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
		Container models.Container `json:"container"`
		Task      models.Task      `json:"task"`
	}{created.Container, task}
	if err := output(e, *f.json, result, func(w io.Writer) error {
		fmt.Fprintf(w, "jail %s (%s) cloned from %s; task %s is %s\n", clean(created.Container.Name), created.Container.ID, clean(j.Name), task.ID, task.Status)
		fmt.Fprintln(w, jailCloneNote)
		return nil
	}); err != nil {
		return err
	}
	if *f.json {
		// Said on stderr so the JSON stays parseable.
		fmt.Fprintln(e.stderr, jailCloneNote)
	}
	return taskFailure(task)
}

// readJailDefinition reads a jail definition, refusing unknown fields so
// that a typo is an error and not a silently ignored setting.
func readJailDefinition(e env, file string) (models.ContainerCreate, error) {
	var r io.Reader = e.stdin
	if file != "-" {
		fh, err := os.Open(file)
		if err != nil {
			return models.ContainerCreate{}, err
		}
		defer fh.Close()
		r = fh
	}
	dec := json.NewDecoder(io.LimitReader(r, maxDefinitionBytes))
	dec.DisallowUnknownFields()
	var req models.ContainerCreate
	if err := dec.Decode(&req); err != nil {
		return models.ContainerCreate{}, fmt.Errorf("the jail definition is not valid: %w", err)
	}
	return req, nil
}

// allJails reads every page of a node's jail list.
func allJails(ctx context.Context, n client.Node) (models.ContainerList, error) {
	var all models.ContainerList
	cursor := ""
	for {
		page, err := n.Containers(ctx, models.ContainerListOptions{Limit: 200, Cursor: cursor})
		if err != nil {
			return models.ContainerList{}, err
		}
		all.Items = append(all.Items, page.Items...)
		if page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
}

// resolveJail finds a jail by ID, or by its name on a node ("": the node
// the client talks to).
func resolveJail(ctx context.Context, c *client.Client, node, ref string) (models.Container, error) {
	if uuidRE.MatchString(ref) {
		return c.Container(ctx, ref)
	}
	list, err := allJails(ctx, c.Node(node))
	if err != nil {
		return models.Container{}, err
	}
	for _, j := range list.Items {
		if j.Name == ref {
			return j, nil
		}
	}
	return models.Container{}, fmt.Errorf("no jail is named %q", ref)
}

func printJails(w io.Writer, l models.ContainerList) error {
	t := newTable(w)
	fmt.Fprintln(t, "NAME\tSTATE\tDESIRED\tTEMPLATE\tJID\tID")
	for _, j := range l.Items {
		state := j.State
		if !j.Provisioned {
			state += " (provisioning)"
		}
		jid := "-"
		if j.JID != nil {
			jid = fmt.Sprint(*j.JID)
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", clean(j.Name), clean(state), clean(j.DesiredState), clean(j.TemplateName), jid, clean(j.ID))
	}
	return t.Flush()
}

func printJail(w io.Writer, j models.Container) error {
	t := newTable(w)
	fmt.Fprintf(t, "Name:\t%s\n", clean(j.Name))
	fmt.Fprintf(t, "ID:\t%s\n", clean(j.ID))
	fmt.Fprintf(t, "Hostname:\t%s\n", clean(j.Hostname))
	fmt.Fprintf(t, "Template:\t%s (%s)\n", clean(j.TemplateName), clean(j.TemplateID))
	fmt.Fprintf(t, "Release:\t%s\n", clean(dash(j.Release)))
	fmt.Fprintf(t, "Pool:\t%s\n", clean(j.Pool))
	fmt.Fprintf(t, "Provisioned:\t%v\n", j.Provisioned)
	fmt.Fprintf(t, "Started once:\t%v\n", j.StartedOnce)
	fmt.Fprintf(t, "Desired state:\t%s\n", clean(j.DesiredState))
	fmt.Fprintf(t, "State:\t%s\n", clean(j.State))
	if j.StateDetail != "" {
		fmt.Fprintf(t, "Detail:\t%s\n", clean(j.StateDetail))
	}
	if j.JID != nil {
		fmt.Fprintf(t, "JID:\t%d\n", *j.JID)
	}
	fmt.Fprintf(t, "Options:\tsysvipc %v, mlock %v\n", j.Options.SysVIPC, j.Options.Mlock)
	fmt.Fprintf(t, "Limits:\t%s\n", jailLimits(j.Limits))
	fmt.Fprintf(t, "SSH key:\t%s\n", map[bool]string{true: "set", false: "none"}[j.SSHAuthorizedKey != ""])
	if j.ClonedFromSnapshotID != "" {
		fmt.Fprintf(t, "Cloned from:\tsnapshot %s\n", clean(j.ClonedFromSnapshotID))
	}
	if len(j.Nameservers) > 0 {
		fmt.Fprintf(t, "Nameservers:\t%s\n", clean(strings.Join(j.Nameservers, ", ")))
	}
	fmt.Fprintf(t, "Created:\t%s\n", fmtTime(j.CreatedAt))
	if err := t.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w, "\nNetwork:")
	t = newTable(w)
	fmt.Fprintln(t, "  SLOT\tINTERFACE\tBRIDGE\tMAC\tIPV4\tHOST END")
	for _, n := range j.NICs {
		ip := n.IPv4.Mode
		if n.IPv4.Address != "" {
			ip += " " + n.IPv4.Address
		}
		if n.IPv4.Gateway != "" {
			ip += " via " + n.IPv4.Gateway
		}
		fmt.Fprintf(t, "  %d\t%s\t%s\t%s\t%s\t%s\n", n.Slot, clean(n.Interface), clean(n.Bridge), clean(n.MACAddress), clean(ip), clean(dash(n.HostInterface)))
	}
	return t.Flush()
}

// jailLimits lists the limits that are set.
func jailLimits(l models.ContainerLimits) string {
	var out []string
	if l.Memory > 0 {
		out = append(out, "memory "+fmtBytes(uint64(l.Memory)))
	}
	if l.CPUPercent > 0 {
		out = append(out, fmt.Sprintf("cpu %d%%", l.CPUPercent))
	}
	if l.MaxProcesses > 0 {
		out = append(out, fmt.Sprintf("processes %d", l.MaxProcesses))
	}
	if l.OpenFiles > 0 {
		out = append(out, fmt.Sprintf("open files %d", l.OpenFiles))
	}
	if l.DiskQuota > 0 {
		out = append(out, "disk quota "+fmtBytes(uint64(l.DiskQuota)))
	}
	if l.LockedMemory > 0 {
		out = append(out, "locked memory "+fmtBytes(uint64(l.LockedMemory)))
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, ", ")
}
