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

const moveUsage = `usage:
  skepctl %[1]s move %[2]s --to NODE [--discard-snapshots [--yes]] [--wait] [--json]
  skepctl %[1]s move show %[2]s [--json]
  skepctl %[1]s move abort %[2]s [--json]

move moves the %[3]s to its replication target NODE (by ID or name): it is
copied once more while it runs, stopped, copied a last time, and started
there if it ran; its old copy becomes the new replica. The %[3]s must have no
snapshots of its own, or --discard-snapshots destroys them on the old node
(skepctl lists them and asks for the %[3]s's name typed back, unless --yes).
--wait prints each step and ends 0 only when the %[3]s moved and started (if
it ran before). show prints the move under way and the last move; abort
asks the move to stop before the owner changes (the %[3]s stays here and
runs again if it ran). Every command takes --server, and --node NODE: the
node, by ID or name, on which %[2]s's name is looked up. A %[3]s named "show"
or "abort" is named by its ID.`

// movePoll is how often --wait reads the move; moveQuiet is how long it
// waits through errors (skep-api restarting, the owner changing) before it
// gives up.
var (
	movePoll  = time.Second
	moveQuiet = 3 * time.Minute
)

// cmdMove is "skepctl vm move" and "skepctl jail move" (step 9b-1a, D32).
func cmdMove(ctx context.Context, args []string, e env, k replicationKind) error {
	arg := "VM"
	if k.apiKind == "container" {
		arg = "JAIL"
	}
	usage := fmt.Sprintf(moveUsage, k.cmd, arg, k.noun)
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, usage)
		return fmt.Errorf("missing %s move argument", k.cmd)
	}
	sub, rest := "start", args
	if args[0] == "show" || args[0] == "abort" {
		sub, rest = args[0], args[1:]
	}
	name := "skepctl " + k.cmd + " move"
	if sub != "start" {
		name += " " + sub
	}
	f := newReadFlags(name, e)
	node := f.nodeFlag(k.lookup)
	var to *string
	var discard, yes, wait *bool
	if sub == "start" {
		to = f.set.String("to", "", "the node to move to, by ID or name: the replication target")
		discard = f.set.Bool("discard-snapshots", false, "destroy the guest's own snapshots on this node")
		yes = f.set.Bool("yes", false, "with --discard-snapshots: do not ask for the guest's name")
		wait = f.set.Bool("wait", false, "wait until the move ends, printing each step")
	}
	pos, err := f.parse(rest, 1)
	if err != nil {
		return err
	}
	if to != nil && *to == "" {
		return fmt.Errorf("%s: --to is required", name)
	}
	if yes != nil && *yes && !*discard {
		return fmt.Errorf("%s: --yes goes with --discard-snapshots", name)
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
		v, err := s.client.MoveView(ctx, k.apiKind, g.ID)
		if err != nil {
			return s.explain(err)
		}
		return output(e, *f.json, v, func(w io.Writer) error { return printMove(w, g, v) })
	case "abort":
		v, err := s.client.MoveView(ctx, k.apiKind, g.ID)
		if err != nil {
			return s.explain(err)
		}
		if !v.Moving {
			return fmt.Errorf("%s is not moving; nothing was sent", clean(g.Name))
		}
		res, err := s.client.AbortMove(ctx, k.apiKind, g.ID, v.MoveID)
		if err != nil {
			return s.explain(err)
		}
		return output(e, *f.json, res, func(w io.Writer) error {
			fmt.Fprintf(w, "the move %s of %s aborts; skepctl %s move show %s prints how it ends\n", res.MoveID, clean(g.Name), k.cmd, clean(g.Name))
			return nil
		})
	}
	if *discard && !*yes {
		if err := confirmDiscard(ctx, e, s, k, g); err != nil {
			return err
		}
	}
	res, err := s.client.Move(ctx, k.apiKind, g.ID, models.MoveRequest{To: *to, DiscardSnapshots: *discard})
	if err != nil {
		return s.explain(err)
	}
	if !*wait {
		return output(e, *f.json, res, func(w io.Writer) error { return printMoveStarted(w, g, res) })
	}
	if !*f.json {
		if err := printMoveStarted(e.stdout, g, res); err != nil {
			return err
		}
	}
	v, err := waitMove(ctx, e, s, k, g, res.MoveID, !*f.json)
	if err != nil {
		return err
	}
	if *f.json {
		if err := printJSON(e.stdout, v); err != nil {
			return err
		}
	} else if err := printMove(e.stdout, g, v); err != nil {
		return err
	}
	return moveFailure(g, v)
}

// confirmDiscard prints the guest's own snapshots that the move destroys
// and asks for its name typed back.
func confirmDiscard(ctx context.Context, e env, s *session, k replicationKind, g guest) error {
	l, err := k.list(s.client, ctx, g.ID)
	if err != nil {
		return s.explain(err)
	}
	fmt.Fprintf(e.stdout, "Moving %s destroys its own snapshots on this node:\n", clean(g.Name))
	if len(l.Items) == 0 {
		fmt.Fprintln(e.stdout, "  (none now)")
	}
	for _, sn := range l.Items {
		fmt.Fprintf(e.stdout, "  %s\n", clean(sn.Name))
	}
	got, err := e.readLine(ctx, "Type the "+k.noun+"'s name to confirm: ")
	if err != nil {
		return fmt.Errorf("%w; or pass --yes", err)
	}
	if strings.TrimSpace(got) != g.Name {
		return errors.New("the name typed is not the " + k.noun + "'s; nothing was sent")
	}
	return nil
}

// waitMove reads the move until the cluster state records moveID as the
// guest's last move. The route goes to the guest's owner, so the reads
// follow the guest across the owner change; an error is waited through
// for moveQuiet.
func waitMove(ctx context.Context, e env, s *session, k replicationKind, g guest, moveID string, steps bool) (models.MoveView, error) {
	var seen []string
	var failingSince time.Time
	for {
		v, err := s.client.MoveView(ctx, k.apiKind, g.ID)
		switch {
		case err != nil:
			if failingSince.IsZero() {
				failingSince = time.Now()
			} else if time.Since(failingSince) > moveQuiet {
				return v, s.explain(err)
			}
		default:
			failingSince = time.Time{}
			if steps && v.Step != "" && (len(seen) == 0 || seen[len(seen)-1] != v.Step) {
				seen = append(seen, v.Step)
				fmt.Fprintf(e.stdout, "%s: %s\n", v.Step, clean(v.Message))
			}
			if l := v.LastMove; l != nil && l.MoveID == moveID && !v.Moving && !v.ActivationPending {
				return v, nil
			}
		}
		select {
		case <-ctx.Done():
			return v, ctx.Err()
		case <-time.After(movePoll):
		}
	}
}

// moveFailure is --wait's end: nil only for a completed move whose guest
// started (or did not run before).
func moveFailure(g guest, v models.MoveView) error {
	l := v.LastMove
	switch {
	case l == nil:
		return fmt.Errorf("%s has no recorded move", clean(g.Name))
	case l.Result != "completed":
		return fmt.Errorf("the move of %s was %s (%s); it stays on its node", clean(g.Name), l.Result, cmpOr(l.Detail, "no detail"))
	case v.StartFailed:
		return fmt.Errorf("%s moved but did not start on its new node", clean(g.Name))
	}
	return nil
}

func printMoveStarted(w io.Writer, g guest, r models.MoveStarted) error {
	fmt.Fprintf(w, "moving %s from %s to %s: move %s\n", clean(g.Name), r.From, r.To, r.MoveID)
	if len(r.MediaDropped) > 0 {
		fmt.Fprintf(w, "media left behind: %s\n", clean(strings.Join(r.MediaDropped, ", ")))
	}
	if r.SnapshotsDiscarded > 0 {
		fmt.Fprintf(w, "snapshots destroyed on the old node: %d\n", r.SnapshotsDiscarded)
	}
	return nil
}

func printMove(w io.Writer, g guest, v models.MoveView) error {
	if v.Moving {
		fmt.Fprintf(w, "%s is moving from %s to %s (move %s)\n", clean(g.Name), v.From, v.To, v.MoveID)
	} else if v.ActivationPending {
		fmt.Fprintf(w, "%s has moved; its activation on its new node is pending\n", clean(g.Name))
	} else {
		fmt.Fprintf(w, "%s is not moving\n", clean(g.Name))
	}
	if v.Step != "" {
		since := ""
		if v.Since != nil {
			since = " since " + v.Since.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(w, "step: %s%s: %s\n", v.Step, since, clean(v.Message))
	}
	if l := v.LastMove; l != nil {
		detail := ""
		if l.Detail != "" {
			detail = " (" + l.Detail + ")"
		}
		fmt.Fprintf(w, "last move: %s from %s to %s%s, move %s\n", l.Result, l.From, l.To, detail, l.MoveID)
	}
	return nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
