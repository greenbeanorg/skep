package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/greenbeanorg/skep/pkg/models"
)

const replicaUsage = `usage: skepctl replica <command>

commands:
  list [--node N]                 the replicas a node holds, with their role
  discard GUEST_ID [--node N]     discard a left-over replica (asks for the guest ID)`

// cmdReplica is "skepctl replica list|discard" (step 9a-2c, D17).
func cmdReplica(ctx context.Context, args []string, e env) error {
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, replicaUsage)
		return errors.New("missing replica command")
	}
	switch args[0] {
	case "list":
		return replicaList(ctx, args[1:], e)
	case "discard":
		return replicaDiscard(ctx, args[1:], e)
	case "help", "-h", "-help", "--help":
		fmt.Fprintln(e.stdout, replicaUsage)
		return nil
	}
	fmt.Fprintln(e.stderr, replicaUsage)
	return fmt.Errorf("unknown replica command %q", args[0])
}

func replicaList(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl replica list", e)
	node := f.nodeFlag("list the replicas of this node, by ID or name (default: the node skep-api runs on)")
	if _, err := f.parse(args, 0); err != nil {
		return err
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	l, err := s.client.Node(*node).Replicas(ctx)
	if err != nil {
		return s.explain(err)
	}
	return output(e, *f.json, l, func(w io.Writer) error { return printReplicas(w, l) })
}

func printReplicas(w io.Writer, l models.NodeReplicaList) error {
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "no replicas")
		return nil
	}
	t := newTable(w)
	fmt.Fprintln(t, "GUEST\tKIND\tNAME\tROLE\tSTATE\tBASE\tBYTES\tORIGIN")
	for _, r := range l.Items {
		origin := r.OriginName
		if origin == "" {
			origin = r.OriginNode
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n", r.GuestID, r.Kind, clean(r.Name), r.Role, r.State, clean(r.Base), r.Bytes, clean(origin))
	}
	if err := t.Flush(); err != nil {
		return err
	}
	for _, r := range l.Items {
		if len(r.MissingBridges) > 0 {
			fmt.Fprintf(w, "%s: the node lacks the bridges %s\n", r.GuestID, strings.Join(r.MissingBridges, ", "))
		}
	}
	return nil
}

func replicaDiscard(ctx context.Context, args []string, e env) error {
	f := newReadFlags("skepctl replica discard", e)
	node := f.nodeFlag("the node that holds the replica, by ID or name (default: the node skep-api runs on)")
	typedID := f.set.String("guest-id", "", "the guest ID, typed back; without it skepctl asks on the terminal")
	pos, err := f.parse(args, 1)
	if err != nil {
		return err
	}
	s, err := connect(e, *f.server)
	if err != nil {
		return err
	}
	defer s.client.Close()
	id := pos[0]
	n := s.client.Node(*node)
	if *typedID == "" {
		l, err := n.Replicas(ctx)
		if err != nil {
			return s.explain(err)
		}
		var r *models.NodeReplica
		for i := range l.Items {
			if l.Items[i].GuestID == id {
				r = &l.Items[i]
			}
		}
		if r == nil {
			return fmt.Errorf("the node holds no replica of guest %s", clean(id))
		}
		fmt.Fprintf(e.stdout, "Discard the replica of %s %s (%s): %s at %s, %d bytes, from %s, role %s.\n", r.Kind, clean(r.Name),
			r.GuestID, r.State, clean(r.Base), r.Bytes, clean(r.OriginName+" "+r.OriginNode), r.Role)
		fmt.Fprintln(e.stdout, "Its datasets and its stored definition are destroyed. If the guest is gone, this replica may be its only copy.")
		typed, err := e.readLine(ctx, "Type the guest ID to confirm: ")
		if err != nil {
			return fmt.Errorf("%w; or pass --guest-id", err)
		}
		*typedID = strings.TrimSpace(typed)
	}
	if *typedID != id {
		return errors.New("the guest ID typed does not match; nothing was sent")
	}
	t, err := n.DiscardReplica(ctx, id)
	if err != nil {
		return s.explain(err)
	}
	return output(e, *f.json, t, func(w io.Writer) error {
		fmt.Fprintf(w, "discarding the replica of %s: task %s\n", id, t.ID)
		return nil
	})
}
