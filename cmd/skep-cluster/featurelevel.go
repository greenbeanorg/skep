package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strconv"

	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
)

const featureLevelUsage = "usage: skep-cluster feature-level show | skep-cluster feature-level raise [-cluster-id ID] N\n"

// runFeatureLevel is "skep-cluster feature-level show" and "skep-cluster
// feature-level raise N" (step 8g-1, D9, D10): root, through the socket
// only; it reads no file of the data directory and ends with the check for
// root-owned files, as every root command does (D23).
func runFeatureLevel(ctx context.Context, args []string, e env) error {
	if len(args) == 0 || (args[0] != "show" && args[0] != "raise") {
		fmt.Fprint(e.stderr, featureLevelUsage)
		return &exitCodeError{code: 2}
	}
	flags := flag.NewFlagSet("skep-cluster feature-level "+args[0], flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	var (
		socket    = flags.String("socket", clusterconf.DefaultSocket, "Unix socket of the service")
		dataDir   = flags.String("data-dir", clusterconf.DefaultDataDir, "data directory (checked for root-owned files at the end)")
		clusterID = flags.String("cluster-id", "", "raise: confirm the cluster without a terminal")
	)
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if e.euid != 0 {
		return errNeedsRoot("feature-level")
	}
	client := localapi.NewClient(*socket)
	var err error
	if args[0] == "show" {
		if flags.NArg() > 0 || *clusterID != "" {
			return errors.New("feature-level show takes no argument")
		}
		err = showFeatureLevel(ctx, e, client)
	} else {
		err = raiseFeatureLevel(ctx, e, client, flags.Args(), *clusterID)
	}
	return errors.Join(err, checkNoRootFiles(e, *dataDir))
}

// showFeatureLevel prints the cluster's level, this build's highest,
// every member's asked now, and what a raise to this build's highest level
// would answer.
func showFeatureLevel(ctx context.Context, e env, client *localapi.Client) error {
	a, err := client.Features(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "Feature level:  %d\n", a.FeatureLevel)
	fmt.Fprintf(e.stdout, "This build:     supports up to %d\n", a.MaxFeatureLevel)
	fmt.Fprintf(e.stdout, "Members (asked now):\n")
	for _, m := range a.Members {
		if m.MaxFeatureLevel < 1 {
			fmt.Fprintf(e.stdout, "  %s  %s  unknown: %s\n", termSafe(m.Name), termSafe(m.NodeID), termSafe(m.Note))
			continue
		}
		fmt.Fprintf(e.stdout, "  %s  %s  supports up to %d\n", termSafe(m.Name), termSafe(m.NodeID), m.MaxFeatureLevel)
	}
	fmt.Fprintf(e.stdout, "A raise to %d:  %s\n", a.MaxFeatureLevel, termSafe(a.RaiseToMax))
	return nil
}

// raiseFeatureLevel asks for the cluster ID typed back (or -cluster-id):
// a raise cannot be undone. The client never repeats the call.
func raiseFeatureLevel(ctx context.Context, e env, client *localapi.Client, args []string, given string) error {
	if len(args) != 1 {
		return errors.New("feature-level raise needs the level, as one argument")
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || n < 1 {
		return fmt.Errorf("%q is not a feature level (an integer of at least 1)", termSafe(args[0]))
	}
	st, err := client.Status(ctx)
	if err != nil {
		return err
	}
	what := fmt.Sprintf("Raising cluster %s from feature level %d to %d. A raise cannot be undone: every member must keep a build that supports level %d.",
		termSafe(st.ClusterID), st.FeatureLevel, n, n)
	if err := confirmClusterID(e, what, st.ClusterID, given); err != nil {
		return err
	}
	res, err := client.RaiseFeatureLevel(ctx, n)
	if err != nil {
		return err
	}
	switch res.Outcome {
	case "unchanged":
		fmt.Fprintf(e.stdout, "Cluster %s is at feature level %d already: nothing was written.\n", termSafe(res.ClusterID), res.After)
	default:
		fmt.Fprintf(e.stdout, "Cluster %s: feature level %d, then %d (log index %d, operation %s, %s).\n",
			termSafe(res.ClusterID), res.Before, res.After, res.Index, termSafe(res.OpID), termSafe(res.Outcome))
	}
	return nil
}
