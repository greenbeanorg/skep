package forward

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
)

// The replacement of the API node key (step 8e-2b, D16 to D19). It is one
// step with no second pin and no abort: node.key.next is written by
// "skep-api nodekey rotate", its pin is registered, and then the file is
// renamed to node.key, synced, loaded and adopted. Nothing here deletes
// node.key.next, and no key is used before the rename that made it
// node.key is synced.

// checkKey completes a switch this process began and then holds the key
// in memory against node.key on disk (D19): it is used only while the two
// are the same key. False means nothing else may be done in this step.
func (n *Node) checkKey(ctx context.Context, a peerapi.PeersAnswer) bool {
	n.mu.Lock()
	key, switching := n.key, n.switching
	n.mu.Unlock()
	if key == nil {
		return true
	}
	pin, err := nodekey.FilePin(n.o.KeyDir, nodekey.KeyFile)
	if switching != "" {
		if err == nil && pin == switching {
			return n.finishSwitch(ctx, a, key)
		}
		n.mu.Lock()
		n.switching, n.nextErr = "", nil // not this process's file any more
		n.mu.Unlock()
	}
	switch {
	case err == nil && pin == key.Pin():
		n.mu.Lock()
		n.keyErr = nil
		n.mu.Unlock()
		return true
	case errors.Is(err, fs.ErrNotExist):
		n.log.Warn("the API node key's file is gone; the key in memory is forgotten", "dir", n.o.KeyDir, "pin", key.Pin())
		n.mu.Lock()
		n.key, n.keyErr, n.nextPin, n.nextErr = nil, nil, "", nil
		n.mu.Unlock()
		n.cutOff()
		return true
	case err == nil:
		err = fmt.Errorf("%s holds another key than the one in use; restart skep-api", filepath.Join(n.o.KeyDir, nodekey.KeyFile))
	}
	n.mu.Lock()
	first := n.keyErr == nil
	n.keyErr = err
	n.mu.Unlock()
	if first {
		n.log.Error("the API node key may not be used; forwarding is off and nothing is deleted", "error", err)
	}
	n.cutOff()
	return false
}

// cutOff closes the listener and ends every stream: the key they were
// opened with may not be used.
func (n *Node) cutOff() {
	n.closeListener()
	n.streams.endAll(false)
	n.replStreams.endAll(false)
}

// replaceKey does D16's work while node.key.next exists: it registers the
// next key's pin, and once this node's member entry carries it, switches.
// False means there is no next key, and the current one's pin may be
// registered; while there is one, or a switch is not complete, it never
// is.
func (n *Node) replaceKey(ctx context.Context, a peerapi.PeersAnswer, key *nodekey.Key) bool {
	pin, err := nodekey.FilePin(n.o.KeyDir, nodekey.NextKeyFile)
	if errors.Is(err, fs.ErrNotExist) {
		n.mu.Lock()
		n.nextPin, n.nextErr = "", nil
		n.mu.Unlock()
		return false
	}
	n.mu.Lock()
	n.nextPin, n.nextErr = pin, err
	n.mu.Unlock()
	if err != nil {
		return true
	}
	n.register(ctx, a, pin)
	if cur, ok := maySetPin(a); !ok || cur != pin {
		return true
	}
	if err := os.Rename(filepath.Join(n.o.KeyDir, nodekey.NextKeyFile), filepath.Join(n.o.KeyDir, nodekey.KeyFile)); err != nil {
		n.mu.Lock()
		n.nextErr = err
		n.mu.Unlock()
		return true
	}
	n.mu.Lock()
	n.switching, n.nextPin = pin, ""
	n.mu.Unlock()
	n.finishSwitch(ctx, a, key)
	return true
}

// finishSwitch completes a switch after its rename: the directory is
// synced, and only then the key is loaded (a certificate is issued for
// it), checked against the registered pin and adopted in place; every
// stream ends. It reports whether it is complete; if not, the next step
// does it again.
func (n *Node) finishSwitch(ctx context.Context, a peerapi.PeersAnswer, key *nodekey.Key) bool {
	n.mu.Lock()
	want := n.switching
	n.mu.Unlock()
	err := n.syncKeyDir()
	var next *nodekey.Key
	if err == nil {
		next, _, err = nodekey.LoadRepairPrefix(n.o.KeyDir, nodekey.PrefixAPI, a.NodeID, n.now())
	}
	if err == nil && next.Pin() != want {
		err = fmt.Errorf("the key in %s is not the registered one", nodekey.KeyFile)
	}
	if err != nil {
		n.mu.Lock()
		if n.nextErr == nil || n.nextErr.Error() != err.Error() {
			n.log.Error("the new API node key is registered but the switch to it is not complete; retrying", "error", err)
		}
		n.nextErr = err
		n.mu.Unlock()
		return false
	}
	old := key.Pin()
	key.Adopt(next)
	n.mu.Lock()
	n.switching, n.nextErr, n.keyErr, n.lastRenew = "", nil, nil, n.now()
	n.mu.Unlock()
	n.streams.endAll(false)
	n.replStreams.endAll(false)
	if n.o.Switched != nil {
		n.o.Switched(ctx, old, want)
	}
	n.log.Info("the API node key was replaced; every stream of this node ends", "old_pin", old, "new_pin", want)
	return true
}
