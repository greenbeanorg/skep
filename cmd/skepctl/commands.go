package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/greenbeanorg/skep/pkg/client"
	"github.com/greenbeanorg/skep/pkg/models"
)

// readFlags are the flags of every read-only command.
type readFlags struct {
	set    *flag.FlagSet
	server *string
	json   *bool
}

func newReadFlags(name string, e env) *readFlags {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(e.stderr)
	return &readFlags{
		set:    set,
		server: set.String("server", "", "address of skep-api (default: the server of the last login)"),
		json:   set.Bool("json", false, "print the API response as JSON"),
	}
}

// parse parses args and checks the number of positional arguments.
func (f *readFlags) parse(args []string, positional int) ([]string, error) {
	pos, err := parseInterspersed(f.set, args)
	if err != nil {
		return nil, err
	}
	if len(pos) > positional {
		return nil, fmt.Errorf("unexpected argument %q", pos[positional])
	}
	if len(pos) < positional {
		return nil, errors.New("missing argument")
	}
	return pos, nil
}

// printJSON writes v as indented JSON.
func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// output prints v as JSON or with its text printer.
func output(e env, asJSON bool, v any, text func(io.Writer) error) error {
	if asJSON {
		return printJSON(e.stdout, v)
	}
	// Every line is cleaned once more as a whole: some values (states,
	// IDs, task types) are printed as the API sent them, and with --node
	// the API passes on another node's answer (step 8e-2a, D16).
	// Line by line, so that a printer's lines on stderr stay in order.
	c := &cleanWriter{w: e.stdout}
	err := text(c)
	if _, werr := io.WriteString(c.w, clean(c.rest)); err == nil {
		err = werr
	}
	return err
}

// cleanWriter cleans every full line and passes it on; rest is the line
// that has not ended.
type cleanWriter struct {
	w    io.Writer
	rest string
}

func (c *cleanWriter) Write(p []byte) (int, error) {
	s := c.rest + string(p)
	end := strings.LastIndexByte(s, '\n') + 1
	c.rest = s[end:]
	if _, err := io.WriteString(c.w, cleanLines(s[:end])); err != nil {
		return 0, err
	}
	return len(p), nil
}

// cleanLines is clean for text of more than one line.
func cleanLines(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = clean(lines[i])
	}
	return strings.Join(lines, "\n")
}

// nodeFlag adds --node: another node of the cluster, by node ID or name
// (step 8e-2a, D15).
func (f *readFlags) nodeFlag(usage string) *string { return f.set.String("node", "", usage) }

func cmdSystem(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl system", e)
	node := f.nodeFlag("the node to ask, by ID or name (default: the node skep-api runs on)")
	if _, err := f.parse(args, 0); err != nil {
		return err
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	sys, err := s.client.Node(*node).System(ctx)
	if err != nil {
		return s.explain(err)
	}
	return output(e, *f.json, sys, func(w io.Writer) error { return printSystem(w, sys) })
}

func cmdHardware(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl hardware", e)
	node := f.nodeFlag("the node, by ID or name (default: the node skep-api runs on)")
	if _, err := f.parse(args, 0); err != nil {
		return err
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	nodeID := *node
	if nodeID == "" {
		sys, err := s.client.System(ctx)
		if err != nil {
			return s.explain(err)
		}
		nodeID = sys.NodeID
	} else if !uuidRE.MatchString(nodeID) {
		if nodeID, err = resolveNode(ctx, s.client, nodeID); err != nil {
			return s.explain(err)
		}
	}
	hw, err := s.client.Hardware(ctx, nodeID)
	if err != nil {
		return s.explain(err)
	}
	return output(e, *f.json, hw, func(w io.Writer) error { return printHardware(w, hw) })
}

// resolveNode finds a member's node ID by its name in GET /cluster: the
// hardware route takes an ID only.
func resolveNode(ctx context.Context, c *client.Client, name string) (string, error) {
	cl, err := c.Cluster(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range cl.Members {
		if m.Name == name {
			return m.ID, nil
		}
	}
	return "", fmt.Errorf("no node is named %q in this cluster", clean(name))
}

const tasksUsage = `usage:
  skepctl tasks list [--node NODE] [--status S] [--limit N] [--cursor C] [--json] [--server HOST]
  skepctl tasks show ID [--node NODE] [--json] [--server HOST]

NODE is another node of the cluster, by ID or name: its tasks, not those of
the node skep-api runs on.`

func cmdTasks(ctx context.Context, args []string, e env) error {
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, tasksUsage)
		return errors.New("missing tasks command")
	}
	switch args[0] {
	case "list":
		f := newReadFlags("skepctl tasks list", e)
		node := f.nodeFlag("list the tasks of this node, by ID or name (default: the node skep-api runs on)")
		status := f.set.String("status", "", "only tasks in this status: pending, running, succeeded, failed, cancelled, or interrupted")
		limit := f.set.Int("limit", 0, "number of tasks per page (default: the server's)")
		cursor := f.set.String("cursor", "", "the cursor printed with the previous page")
		if _, err := f.parse(args[1:], 0); err != nil {
			return err
		}
		s, err := connect(e, *f.server)
		if err != nil {
			return err
		}
		defer s.client.Close()
		list, err := s.client.Node(*node).Tasks(ctx, models.TaskListOptions{Status: models.TaskStatus(*status), Limit: *limit, Cursor: *cursor})
		if err != nil {
			return s.explain(err)
		}
		return output(e, *f.json, list, func(w io.Writer) error {
			if err := printTasks(w, list); err != nil {
				return err
			}
			more := "tasks list"
			if *node != "" {
				more += " --node " + clean(*node)
			}
			printNextPage(e.stderr, more, list.NextCursor)
			return nil
		})
	case "show":
		f := newReadFlags("skepctl tasks show", e)
		node := f.nodeFlag("the node that runs the task, by ID or name (default: the node skep-api runs on)")
		pos, err := f.parse(args[1:], 1)
		if err != nil {
			return err
		}
		s, err := connect(e, *f.server)
		if err != nil {
			return err
		}
		defer s.client.Close()
		task, err := s.client.Node(*node).Task(ctx, pos[0])
		if err != nil {
			return s.explain(err)
		}
		return output(e, *f.json, task, func(w io.Writer) error { return printTask(w, task) })
	default:
		fmt.Fprintln(e.stderr, tasksUsage)
		return fmt.Errorf("unknown tasks command %q", args[0])
	}
}

const auditUsage = `usage:
  skepctl audit list [--limit N] [--cursor C] [--json] [--server HOST]`

func cmdAudit(ctx context.Context, args []string, e env) error {
	if len(args) == 0 || args[0] != "list" {
		fmt.Fprintln(e.stderr, auditUsage)
		if len(args) == 0 {
			return errors.New("missing audit command")
		}
		return fmt.Errorf("unknown audit command %q", args[0])
	}
	f := newReadFlags("skepctl audit list", e)
	limit := f.set.Int("limit", 0, "number of entries per page (default: the server's)")
	cursor := f.set.String("cursor", "", "the cursor printed with the previous page")
	if _, err := f.parse(args[1:], 0); err != nil {
		return err
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	list, err := s.client.Audit(ctx, client.AuditOptions{Limit: *limit, Cursor: *cursor})
	if err != nil {
		return s.explain(err)
	}
	return output(e, *f.json, list, func(w io.Writer) error {
		if err := printAudit(w, list); err != nil {
			return err
		}
		printNextPage(e.stderr, "audit list", list.NextCursor)
		return nil
	})
}
