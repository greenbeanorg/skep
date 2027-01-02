package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/greenbeanorg/skep/pkg/client"
	"github.com/greenbeanorg/skep/pkg/models"
)

const guestHAUsage = `usage:
  skepctl %[1]s ha show %[2]s [--json]
  skepctl %[1]s ha on %[2]s [--json]
  skepctl %[1]s ha off %[2]s [--json]

on turns high availability on for the %[3]s. It needs replication to another
node with a ready replica, three voting members, and ha.allow_without_watchdog
in agent.json of both nodes: Skep has no watchdog yet, and that setting is
unsafe outside a test. With HA on, the %[3]s starts only while its node holds a
lease from the cluster, its replication cannot be turned off or given another
target, and it cannot be deleted or restored over.

This version neither stops nor restarts a guest by itself when a node fails.

off turns it off again; the %[3]s is not touched by either. show prints the
setting, whether another node could take the %[3]s over, and the mark its host
holds. Every command takes --server, and --node NODE: the node, by ID or name,
on which %[2]s's name is looked up.`

// Said after "ha on" (ADR 0014 amendments 12 and 13).
const (
	haInVMNote = "Note: HA on a host that is itself a virtual machine is not supported outside a lab: such a host can be paused, and its clocks with it."
	haYetNote  = "Note: this version neither stops nor restarts a guest by itself yet. HA now only holds the guest's start back while its node has no lease."
)

// cmdGuestHA is "skepctl vm ha" and "skepctl jail ha".
func cmdGuestHA(ctx context.Context, args []string, e env, k replicationKind) error {
	arg := "VM"
	if k.apiKind == "container" {
		arg = "JAIL"
	}
	usage := fmt.Sprintf(guestHAUsage, k.cmd, arg, k.noun)
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, usage)
		return fmt.Errorf("missing %s ha command", k.cmd)
	}
	sub := args[0]
	if sub == "help" {
		fmt.Fprintln(e.stdout, usage)
		return nil
	}
	if sub != "show" && sub != "on" && sub != "off" {
		fmt.Fprintln(e.stderr, usage)
		return fmt.Errorf("unknown %s ha command %q", k.cmd, sub)
	}
	f := newReadFlags("skepctl "+k.cmd+" ha "+sub, e)
	node := f.nodeFlag(k.lookup)
	pos, err := f.parse(args[1:], 1)
	if err != nil {
		return err
	}
	s, err := connectTimeout(e, *f.server, client.HATimeout)
	if err != nil {
		return err
	}
	defer s.client.Close()
	g, err := k.resolve(ctx, s.client, *node, pos[0])
	if err != nil {
		return s.explain(err)
	}
	var v models.HAView
	if sub == "show" {
		v, err = s.client.GuestHA(ctx, k.apiKind, g.ID)
	} else {
		v, err = s.client.SetGuestHA(ctx, k.apiKind, g.ID, sub == "on")
	}
	if err != nil {
		return s.explain(err)
	}
	if err := output(e, *f.json, v, func(w io.Writer) error { return printGuestHA(w, g, v) }); err != nil {
		return err
	}
	if sub == "on" {
		// To stderr, so that --json prints one document.
		fmt.Fprintln(e.stderr, haInVMNote)
		fmt.Fprintln(e.stderr, haYetNote)
	}
	return nil
}

func printGuestHA(w io.Writer, g guest, v models.HAView) error {
	if v.Outcome == "unchanged" {
		fmt.Fprintln(w, "unchanged")
	}
	name := clean(g.Name)
	switch {
	case !v.On:
		fmt.Fprintf(w, "HA is off for %s\n", name)
	case v.Protected:
		fmt.Fprintf(w, "HA is on for %s, and another node could take it over\n", name)
	default:
		fmt.Fprintf(w, "HA is on for %s\n", name)
	}
	for _, r := range v.NotProtected {
		fmt.Fprintf(w, "not protected: %s (%s)\n", clean(r.Message), clean(r.Reason))
	}
	switch {
	case v.HostError != nil:
		fmt.Fprintf(w, "its host's mark is not known: %s\n", clean(v.HostError.Message))
	case v.Host != nil:
		fmt.Fprintf(w, "its host's mark: %s since %s\n", clean(v.Host.State), v.Host.Since.UTC().Format(time.RFC3339))
	default:
		fmt.Fprintln(w, "its host's mark: none")
	}
	if v.MarkLeft != nil {
		fmt.Fprintf(w, "HA is off; the host's mark is still there and is removed later: %s\n", clean(v.MarkLeft.Message))
	}
	return nil
}
