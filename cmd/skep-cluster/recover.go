package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/service"
	"github.com/greenbeanorg/skep/internal/sysaccount"
)

// maxPlanInput bounds a recover stage's standard input (the lists and the
// fingerprint).
const maxPlanInput = 1 << 20

// refuseUnfinished is D10 of step 8g-2: a command that changes the data
// directory refuses while a recover or a restore has not finished, naming
// the command to run again. As root it looks at names with lstat only.
func refuseUnfinished(dataDir string) error {
	for _, f := range []struct{ name, again string }{
		{layout.RecoverMarker, "a recover did not finish: run \"skep-cluster recover\" again with the same lists"},
		{layout.RestoreMarker, "a restore did not finish: run \"skep-cluster db restore\" again"},
	} {
		p := filepath.Join(dataDir, f.name)
		if ok, err := layout.Exists(p); err != nil || ok {
			if err == nil {
				err = fmt.Errorf("%s exists: %s. Nothing was changed", p, f.again)
			}
			return err
		}
	}
	return nil
}

// refuseRunning refuses while the service's socket answers (D1, D15);
// rule is the sentence that says when the command is run.
func refuseRunning(ctx context.Context, socket, rule string) error {
	if _, err := localapi.NewClient(socket).Health(ctx); answers(err) {
		return fmt.Errorf("skep_cluster is running: stop it on this host first (service skep_cluster stop); %s. Nothing was changed", rule)
	}
	return nil
}

// stopDropped is decision A1 of 2026-12-04: dropped hosts that are a
// majority of the old configuration elect a leader of it again.
const stopDropped = "Before you start any kept host, stop skep_cluster on every dropped host and keep it stopped (sysrc skep_cluster_enable=NO), or power it off: dropped hosts that are a majority of the old cluster elect a leader of it again."

// writeNotice writes line to syslog at daemon.notice; a failure is a
// warning (D7).
func writeNotice(e env, line string) {
	if e.notice == nil {
		fmt.Fprintf(e.stderr, "skep-cluster: warning: no syslog on this system; the line was not written\n")
	} else if err := e.notice(termSafe(line)); err != nil {
		fmt.Fprintf(e.stderr, "skep-cluster: warning: the syslog line was not written: %v\n", err)
	}
}

// stageStrict runs a stage as the service account and decodes its one
// line strictly (D24): the output is bounded by runAsAccount.
func stageStrict(ctx context.Context, e env, acct sysaccount.Account, args []string, stdin []byte) (stageResult, error) {
	out, err := e.runAsAccount(ctx, acct.UID, acct.GID, append([]string{stageCommand}, args...), stdin)
	var res stageResult
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(out)))
	dec.DisallowUnknownFields()
	if derr := dec.Decode(&res); derr != nil || dec.More() {
		if err == nil {
			err = fmt.Errorf("the stage's answer is not valid: %v", derr)
		}
		return stageResult{}, fmt.Errorf("the part of the command that runs as the service account failed: %w", err)
	}
	if res.Outcome != "ok" {
		return res, errors.New(termSafe(res.Message))
	}
	return res, nil
}

// serviceAccount looks up the service account, never root.
func serviceAccount(e env, account string) (sysaccount.Account, error) {
	acct, err := e.lookup(account)
	if err != nil {
		return acct, fmt.Errorf("the service account: %w", err)
	}
	if acct.UID == 0 {
		return acct, errors.New("the service account must not be root")
	}
	return acct, nil
}

// listFlag is a comma-separated list flag.
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	for _, n := range strings.Split(v, ",") {
		if n = strings.TrimSpace(n); n != "" {
			*l = append(*l, n)
		}
	}
	return nil
}

// runRecover is "skep-cluster recover" (ADR 0013 B4, amendment 14; step
// 8g-2, D1 to D9): root, local, on every surviving host while its
// skep_cluster is stopped. It never stops or starts a service.
func runRecover(ctx context.Context, args []string, e env) error {
	flags := flag.NewFlagSet("skep-cluster recover", flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	var keep, drop listFlag
	flags.Var(&keep, "keep", "the members to keep: names or node IDs, comma-separated; this host is one of them")
	flags.Var(&drop, "drop", "the members to drop: names or node IDs, comma-separated; they must be gone for good")
	var (
		check      = flags.Bool("check", false, "show the table, the position and the fingerprint; change nothing")
		clusterID  = flags.String("cluster-id", "", "confirm the cluster without a terminal: must equal the cluster ID")
		configPath = flags.String("config", clusterconf.DefaultPath, "path to cluster.json")
		dataDir    = flags.String("data-dir", clusterconf.DefaultDataDir, "data directory of the service")
		socket     = flags.String("socket", clusterconf.DefaultSocket, "Unix socket of the service")
		account    = flags.String("account", clusterconf.Account, "the service account")
	)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", termSafe(flags.Arg(0)))
	}
	if e.euid != 0 {
		return errNeedsRoot("recover")
	}
	if err := refuseRunning(ctx, *socket, "recover is run on every surviving host while its skep_cluster is stopped"); err != nil {
		return err
	}
	err := recoverHost(ctx, e, keep, drop, *check, *clusterID, *configPath, *dataDir, *account)
	return errors.Join(err, checkNoRootFiles(e, *dataDir))
}

func recoverHost(ctx context.Context, e env, keepArgs, dropArgs []string, check bool, confirm, configPath, dataDir, account string) error {
	cfg, err := clusterconf.Load(configPath)
	if err != nil {
		return err
	}
	acct, err := serviceAccount(e, account)
	if err != nil {
		return err
	}
	base := []string{"-config", configPath, "-data-dir", dataDir}
	res, err := stageStrict(ctx, e, acct, append([]string{"recover-read"}, base...), nil)
	if err != nil {
		return err
	}
	if res.Recover == nil {
		return errors.New("the stage did not answer the read")
	}
	info := *res.Recover
	keep, drop, err := info.RecoverLists(keepArgs, dropArgs, cfg.NodeID)
	if err != nil {
		return errors.New(termSafe(err.Error()))
	}
	fp := service.RecoverFingerprint(info.ClusterID, info.NewEpoch(), info.Position, keep, drop)
	if m := info.Marker; m != nil && fp != m.Fingerprint {
		return fmt.Errorf("an earlier recover with other lists did not finish (keep %s, drop %s, fingerprint %s): run it again with those lists; nothing was changed",
			termSafe(strings.Join(m.Keep, ",")), termSafe(strings.Join(m.Drop, ",")), termSafe(m.Fingerprint))
	}
	printRecover(e.stdout, info, keep)
	fmt.Fprintf(e.stdout, "Position: term %d index %d\n", info.Position.Term, info.Position.Index)
	fmt.Fprintf(e.stdout, "Fingerprint: %s\n", fp)
	if check {
		fmt.Fprintln(e.stdout, stopDropped)
		fmt.Fprintf(e.stdout, "Every kept host must print this fingerprint before any is started. Nothing was changed.\n")
		return nil
	}
	if info.Marker != nil {
		fmt.Fprintf(e.stdout, "A recover with these lists was begun and did not finish; finishing it.\n")
	} else {
		fmt.Fprintf(e.stdout, "Entries stored on this host and not yet committed become committed.\n")
		fmt.Fprintf(e.stdout, "A dropped node must be gone for good, and must be wiped (\"skep-cluster leave --wipe\") before it returns: recovering both halves of a split makes two clusters.\n")
		fmt.Fprintln(e.stdout, stopDropped)
		if err := confirmClusterID(e, "Recover this cluster with the lists above?", info.ClusterID, confirm); err != nil {
			return err
		}
	}
	plan, err := json.Marshal(service.RecoverPlan{Keep: keep, Drop: drop, Fingerprint: fp, Operator: "root"})
	if err != nil {
		return err
	}
	// D7: the audit event first (its failure stops here), then syslog.
	if _, err := stageStrict(ctx, e, acct, append([]string{"recover-started"}, base...), plan); err != nil {
		return fmt.Errorf("%w; nothing was changed", err)
	}
	line := fmt.Sprintf("skep-cluster recover started: cluster=%s keep=%s drop=%s old_epoch=%d new_epoch=%d position=%d/%d fingerprint=%s operator=root",
		info.ClusterID, strings.Join(keep, ","), strings.Join(drop, ","), info.OldEpoch(), info.NewEpoch(), info.Position.Term, info.Position.Index, fp)
	writeNotice(e, line)
	if _, err := stageStrict(ctx, e, acct, append([]string{"recover"}, base...), plan); err != nil {
		return fmt.Errorf("%w; skep_cluster refuses to start until recover, run again with the same lists, finishes", err)
	}
	fmt.Fprintf(e.stdout, "Recovered: cluster %s, epoch %d, fingerprint %s.\n", info.ClusterID, info.NewEpoch(), fp)
	fmt.Fprintf(e.stdout, "Compare the fingerprint on every kept host, then start skep_cluster on each: service skep_cluster start\n")
	return nil
}

func printRecover(w io.Writer, info service.RecoverInfo, keep []string) {
	fmt.Fprintf(w, "Cluster: %s\nEpoch: %d, after the recover %d\n", termSafe(info.ClusterID), info.OldEpoch(), info.NewEpoch())
	fmt.Fprintf(w, "%-32s %-36s %-9s %-5s %s\n", "NAME", "NODE ID", "STATE", "LIST", "GUESTS/RESERVATIONS")
	for _, m := range info.Members {
		list := "drop"
		for _, k := range keep {
			if k == m.ID {
				list = "keep"
			}
		}
		fmt.Fprintf(w, "%-32s %-36s %-9s %-5s %d/%d\n", termSafe(m.Name), termSafe(m.ID), termSafe(m.State), list, m.Guests, m.Reservations)
	}
	var servers []string
	for _, s := range info.Servers {
		v := "non-voter"
		if s.Voter {
			v = "voter"
		}
		servers = append(servers, termSafe(s.ID)+" "+v)
	}
	fmt.Fprintf(w, "Stored Raft configuration: %s\n", strings.Join(servers, ", "))
}

// readPlan reads a recover stage's standard input, bounded and strictly.
func readPlan(r io.Reader) (service.RecoverPlan, error) {
	var p service.RecoverPlan
	if r == nil {
		return p, errors.New("the recover stage needs its plan on its standard input")
	}
	b, err := io.ReadAll(io.LimitReader(r, maxPlanInput+1))
	if err != nil {
		return p, err
	}
	if len(b) > maxPlanInput {
		return p, fmt.Errorf("the plan on the standard input is larger than %d bytes", maxPlanInput)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil || dec.More() {
		return p, fmt.Errorf("the plan on the standard input is not valid: %v", err)
	}
	return p, nil
}

// stageRecover runs the three recover actions as the service account.
func stageRecover(e env, action, configPath, dataDir string) stageResult {
	cfg, err := clusterconf.Load(configPath)
	if err != nil {
		return fail(err.Error())
	}
	if action == "recover-read" {
		info, err := service.ReadRecoverInfo(dataDir, cfg.NodeID)
		if err != nil {
			return fail(err.Error())
		}
		return stageResult{Outcome: "ok", Recover: &info}
	}
	plan, err := readPlan(e.stdin)
	if err != nil {
		return fail(err.Error())
	}
	if action == "recover-started" {
		if err := service.RecoverStarted(dataDir, cfg.NodeID, plan); err != nil {
			return fail("the cluster audit did not record the start of the recover: " + err.Error())
		}
		return stageResult{Outcome: "ok"}
	}
	m, err := service.Recover(dataDir, cfg.NodeID, plan, time.Now())
	if err != nil {
		return fail(err.Error())
	}
	return stageResult{Outcome: "ok", RecoverMarker: &m}
}
