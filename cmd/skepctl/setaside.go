package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

const haUsage = `usage: skepctl ha set-aside <command>

commands:
  list [--node N]                     a node's set-aside copies of guests
  discard ID --node N [--guest-id G] [--wait]
                                      destroy one copy (asks for its guest ID)

A set-aside copy is a guest's disks and snapshots as they were before a
restore over the original. Skep keeps it, and the node's health names it,
until an administrator discards it; nothing else destroys it, not even the
guest's delete. discard asks for the copy's guest ID typed back, or takes
--guest-id without a terminal. Every command takes --server and --json.`

// cmdHA is "skepctl ha set-aside list|discard" (ADR 0014 amendment 6, D19).
func cmdHA(ctx context.Context, args []string, e env) error {
	if len(args) == 0 || args[0] != "set-aside" {
		if len(args) > 0 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
			fmt.Fprintln(e.stdout, haUsage)
			return nil
		}
		fmt.Fprintln(e.stderr, haUsage)
		return errors.New("missing or unknown ha command")
	}
	args = args[1:]
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, haUsage)
		return errors.New("missing set-aside command")
	}
	switch args[0] {
	case "list":
		return setAsideList(ctx, args[1:], e)
	case "discard":
		return setAsideDiscard(ctx, args[1:], e)
	case "help", "-h", "-help", "--help":
		fmt.Fprintln(e.stdout, haUsage)
		return nil
	}
	fmt.Fprintln(e.stderr, haUsage)
	return fmt.Errorf("unknown set-aside command %q", args[0])
}

func setAsideList(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl ha set-aside list", e)
	node := f.nodeFlag("list the set-aside copies of this node, by ID or name (default: the node skep-api runs on)")
	if _, err := f.parse(args, 0); err != nil {
		return err
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	l, err := s.client.Node(*node).SetAsides(ctx)
	if err != nil {
		return s.explain(err)
	}
	return output(e, *f.json, l, func(w io.Writer) error { return printSetAsides(w, l) })
}

func printSetAsides(w io.Writer, l models.SetAsideList) error {
	if len(l.Items) == 0 && len(l.Unfinished) == 0 {
		fmt.Fprintln(w, "no set-aside copies")
		return nil
	}
	t := newTable(w)
	fmt.Fprintln(t, "ID\tGUEST\tNAME\tKIND\tREASON\tSET ASIDE\tBYTES\tBACKUP\tDATASET")
	for _, c := range l.Items {
		size := "-"
		if c.UsedBytes != nil {
			size = fmt.Sprint(*c.UsedBytes)
		}
		name := clean(c.GuestName)
		if !c.GuestExists {
			name += " (the guest no longer exists)"
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", c.ID, c.GuestID, name, c.Kind, c.Reason,
			c.SetAsideAt.UTC().Format(time.RFC3339), size, c.BackupID, clean(c.Dataset))
	}
	if err := t.Flush(); err != nil {
		return err
	}
	for _, c := range l.Unfinished {
		fmt.Fprintf(w, "unfinished: %s of %s (%s): a restore over the original that has not settled\n", c.ID, clean(c.GuestName), c.GuestID)
	}
	return nil
}

func setAsideDiscard(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl ha set-aside discard", e)
	node := f.nodeFlag("the node that holds the copy, by ID or name")
	typedID := f.set.String("guest-id", "", "the copy's guest ID, typed back; without it skepctl asks on the terminal")
	wait := f.set.Bool("wait", false, "wait until the discard ends")
	pos, err := f.parse(args, 1)
	if err != nil {
		return err
	}
	if *node == "" {
		return errors.New("skepctl ha set-aside discard: --node is required")
	}
	if !uuidRE.MatchString(pos[0]) {
		return fmt.Errorf("skepctl ha set-aside discard: %q is not a set-aside copy's ID", pos[0])
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	id := pos[0]
	n := s.client.Node(*node)
	if *typedID == "" {
		l, err := n.SetAsides(ctx)
		if err != nil {
			return s.explain(err)
		}
		var c *models.SetAsideCopy
		for i := range l.Items {
			if l.Items[i].ID == id {
				c = &l.Items[i]
			}
		}
		if c == nil {
			return fmt.Errorf("the node holds no set-aside copy %s", clean(id))
		}
		fmt.Fprintf(e.stdout, "Discard the set-aside copy %s of the %s %s (%s), set aside %s by a %s: %s.\n", c.ID, c.Kind, clean(c.GuestName),
			c.GuestID, c.SetAsideAt.UTC().Format(time.RFC3339), c.Reason, clean(c.Dataset))
		fmt.Fprintln(e.stdout, "Its datasets and snapshots are destroyed. They may hold data written after the backup that replaced them.")
		typed, err := e.readLine(ctx, "Type the guest ID to confirm: ")
		if err != nil {
			return fmt.Errorf("%w; or pass --guest-id", err)
		}
		if strings.TrimSpace(typed) != c.GuestID {
			return errors.New("the ID typed is not the copy's guest ID; nothing was sent")
		}
		*typedID = c.GuestID
	}
	t, err := n.DiscardSetAside(ctx, id, *typedID)
	if err != nil {
		return s.explain(err)
	}
	if *wait {
		if t, err = waitTask(ctx, s, t); err != nil {
			return err
		}
	}
	if err := output(e, *f.json, t, func(w io.Writer) error {
		fmt.Fprintf(w, "discarding the set-aside copy %s: task %s is %s\n", id, t.ID, t.Status)
		return nil
	}); err != nil {
		return err
	}
	return taskFailure(t)
}
