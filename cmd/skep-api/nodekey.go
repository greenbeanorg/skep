package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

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

// An unfinished next key is replaced only when it is at least this old and
// no larger than this; see unfinishedNext.
const (
	unfinishedNextAge = time.Minute
	maxNextKeyBytes   = 64 << 10
)

// lockNodeKeyDir takes an flock(2) on the key directory itself, so that of
// two "nodekey rotate" run at once the second never takes the first one's
// new key for the unfinished one it saw. Closing releases it.
func lockNodeKeyDir(dir string) (io.Closer, error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	for {
		if err = syscall.Flock(int(d.Fd()), syscall.LOCK_EX); !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		d.Close()
		return nil, fmt.Errorf("lock %s: %w", dir, err)
	}
	return d, nil
}

// unfinishedNext looks at node.key.next before a rotation. False and no
// error: there is none. True: it is an unfinished key, what a host that
// lost power while it was written keeps: a regular file that this command
// read in full, that is no usable key, and that nothing has written to for a
// minute. Everything else is refused, a valid waiting key above all.
func unfinishedNext(dir string, now time.Time) (bool, error) {
	path := filepath.Join(dir, nodekey.NextKeyFile)
	refuse := func(why string) (bool, error) {
		return false, fmt.Errorf("refused: %s %s; nothing was changed", nodekey.NextKeyFile, why)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return refuse("is not a regular file")
	}
	n, readErr := readNext(path)
	_, pinErr := nodekey.FilePin(dir, nodekey.NextKeyFile)
	var pathErr *fs.PathError
	switch {
	case pinErr == nil:
		return false, errors.New("refused: a replacement is already waiting; nothing was changed")
	case errors.Is(pinErr, fs.ErrNotExist):
		return false, nil // the running skep-api has just switched to it
	case readErr != nil:
		return refuse("cannot be read: " + readErr.Error())
	case errors.As(pinErr, &pathErr):
		return refuse("cannot be read: " + pinErr.Error())
	case n > maxNextKeyBytes:
		return refuse("is larger than 64 KiB")
	case info.ModTime().After(now):
		return refuse("has a modification time in the future; check this host's clock")
	case now.Sub(info.ModTime()) <= unfinishedNextAge:
		return false, errors.New("refused: a new key is being written or was interrupted less than a minute ago; try again in a minute; nothing was changed")
	}
	return true, nil
}

// readNext reads the file, at most one byte over the limit, and returns
// how much there was.
func readNext(path string) (int64, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return io.Copy(io.Discard, io.LimitReader(f, maxNextKeyBytes+1))
}

// nodeKeyRotate writes a new key to node.key.next. The running skep-api
// registers its pin and switches to it. An unfinished next key is replaced.
func nodeKeyRotate(ctx context.Context, cfg config.API, e env) error {
	dir := nodeKeyDir(cfg)
	if !nodekey.Exists(dir) {
		return errors.New("refused: this host has no API node key: it has no listen address; nothing was changed")
	}
	lock, err := lockNodeKeyDir(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	unfinished, err := unfinishedNext(dir, time.Now())
	if err != nil {
		return err
	}
	old, err := nodekey.FilePin(dir, nodekey.KeyFile)
	if err != nil {
		return err
	}
	requested := map[string]any{"old_pin": old}
	if unfinished {
		requested["replaced_unfinished_next"] = true
	}
	finish, err := auditNodeKey(ctx, cfg, e, actionNodeKeyRotate, requested)
	if err != nil {
		return err
	}
	d := map[string]any{"old_pin": old}
	if unfinished {
		err := os.Remove(filepath.Join(dir, nodekey.NextKeyFile))
		if err == nil {
			err = layout.SyncDir(dir)
		}
		if err != nil {
			return finish(d, err)
		}
	}
	next, err := nodekey.CreateNext(dir)
	if err == nil {
		d["new_pin"] = next
		fmt.Fprintf(e.stdout, "old_pin %s\nnew_pin %s\n", old, next)
		if unfinished {
			fmt.Fprintf(e.stderr, "an unfinished key file (%s) was replaced\n", nodekey.NextKeyFile)
		}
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
