package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/greenbeanorg/skep/internal/apidb"
	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/config"
	"github.com/greenbeanorg/skep/internal/ids"
)

const nodeKeyUsage = `usage:
  skep-api nodekey rotate [flags]   make a new API node key; the running skep-api registers it and switches to it
  skep-api nodekey status [flags]   print the pins of the API node key and of a waiting new one
  skep-api nodekey remove [flags]   delete the API node key ("skep-cluster leave --wipe" runs this)`

// Audit actions of the API node key (step 8e-2b).
const (
	actionNodeKeyRotate   = "nodekey.rotate"
	actionNodeKeyRemove   = "nodekey.remove"
	actionNodeKeySwitched = "nodekey.switched"
	nodeKeyResource       = "nodekey"
)

// nodeKeyDir is the API node key's directory.
func nodeKeyDir(cfg config.API) string { return filepath.Join(cfg.StateDir(), "nodekey") }

// runNodeKey dispatches the "nodekey" commands (step 8e-2b, D15, D22).
// Like the other local commands they give up root for the owner of the
// state directory; no pin is changed by them, only the key files.
func runNodeKey(ctx context.Context, args []string, e env) error {
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, nodeKeyUsage)
		return errors.New("missing nodekey command")
	}
	commands := map[string]func(context.Context, config.API, env) error{
		"rotate": nodeKeyRotate, "status": nodeKeyStatus, "remove": nodeKeyRemove,
	}
	run, ok := commands[args[0]]
	if !ok {
		fmt.Fprintln(e.stderr, nodeKeyUsage)
		return fmt.Errorf("unknown nodekey command %q", args[0])
	}
	cfg, err := newLocalFlags("skep-api nodekey "+args[0], e.stderr).prepare(args[1:], e)
	if err != nil {
		return err
	}
	return run(ctx, cfg, e)
}

// auditNodeKey opens the access audit log and records the intent; the
// returned function records the outcome and closes the log. A change whose
// intent cannot be recorded does not happen.
func auditNodeKey(ctx context.Context, cfg config.API, e env, action string, details map[string]any) (func(map[string]any, error) error, error) {
	opID, err := ids.NewUUID()
	if err != nil {
		return nil, err
	}
	db, err := openDatabase(ctx, cfg, quietLogger(e.stderr))
	if err != nil {
		return nil, err
	}
	record := func(phase audit.Phase, outcome audit.Outcome, d map[string]any) error {
		d["phase"], d["operation_id"] = string(phase), opID
		return apidb.NewAccessLog(db).Write(ctx, audit.AccessEntry{ActorName: audit.LocalActor(e.uid), Action: action,
			ResourceType: nodeKeyResource, Outcome: outcome, Details: d})
	}
	if err := record(audit.Requested, audit.Success, details); err != nil {
		db.Close()
		return nil, fmt.Errorf("the change could not be recorded, so nothing was changed: %w", err)
	}
	return func(d map[string]any, opErr error) error {
		defer db.Close()
		outcome := audit.Success
		if opErr != nil {
			outcome, d["error"] = audit.Failure, opErr.Error()
		}
		if err := record(audit.Finished, outcome, d); err != nil {
			return errors.Join(opErr, fmt.Errorf("the intent is recorded, but the outcome could not be written: %w", err))
		}
		return opErr
	}, nil
}

// nodeKeyRotate writes a new key to node.key.next. The running skep-api
// registers its pin and switches to it.
func nodeKeyRotate(ctx context.Context, cfg config.API, e env) error {
	dir := nodeKeyDir(cfg)
	if !nodekey.Exists(dir) {
		return errors.New("refused: this host has no API node key: it has no listen address; nothing was changed")
	}
	if _, err := os.Lstat(filepath.Join(dir, nodekey.NextKeyFile)); err == nil {
		return errors.New("refused: a replacement is already waiting; nothing was changed")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	old, err := nodekey.FilePin(dir, nodekey.KeyFile)
	if err != nil {
		return err
	}
	finish, err := auditNodeKey(ctx, cfg, e, actionNodeKeyRotate, map[string]any{"old_pin": old})
	if err != nil {
		return err
	}
	next, err := nodekey.CreateNext(dir)
	d := map[string]any{"old_pin": old}
	if err == nil {
		d["new_pin"] = next
		fmt.Fprintf(e.stdout, "old_pin %s\nnew_pin %s\n", old, next)
	}
	return finish(d, err)
}

// nodeKeyStatus prints the pins of the two keys.
func nodeKeyStatus(_ context.Context, cfg config.API, e env) error {
	for _, f := range []struct{ label, name string }{{"key", nodekey.KeyFile}, {"next", nodekey.NextKeyFile}} {
		pin, err := nodekey.FilePin(nodeKeyDir(cfg), f.name)
		if errors.Is(err, fs.ErrNotExist) {
			pin, err = "none", nil
		}
		if err != nil {
			return err
		}
		fmt.Fprintln(e.stdout, f.label, pin)
	}
	return nil
}

// nodeKeyRemove deletes the key files, the waiting key first. It is done
// when there was nothing to delete.
func nodeKeyRemove(ctx context.Context, cfg config.API, e env) error {
	dir := nodeKeyDir(cfg)
	if _, err := os.Lstat(cfg.StateDir()); errors.Is(err, fs.ErrNotExist) {
		return nil // skep-api never ran here: nothing to delete, no log
	}
	d := func() map[string]any {
		m := map[string]any{}
		for k, name := range map[string]string{"pin": nodekey.KeyFile, "next_pin": nodekey.NextKeyFile} {
			if pin, err := nodekey.FilePin(dir, name); err == nil {
				m[k] = pin
			}
		}
		return m
	}()
	finish, err := auditNodeKey(ctx, cfg, e, actionNodeKeyRemove, d)
	if err != nil {
		return err
	}
	remove := func() error {
		if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		for _, name := range []string{nodekey.NextKeyFile, nodekey.KeyFile, nodekey.CertFile} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		return layout.SyncDir(dir)
	}
	return finish(d, remove())
}
