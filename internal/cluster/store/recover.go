package store

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hashicorp/raft"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
)

// Position is the term and index of the last entry stored in a log, or of
// the latest snapshot when the log holds nothing after it (step 8g-2, D2).
type Position struct {
	Term  uint64 `json:"term"`
	Index uint64 `json:"index"`
}

// position reads the store's position.
func (b *backends) position() (Position, error) {
	var p Position
	if metas, err := b.snaps.List(); err != nil {
		return p, fmt.Errorf("store: snapshots: %w", err)
	} else if len(metas) > 0 {
		p = Position{Term: metas[0].Term, Index: metas[0].Index}
	}
	last, err := b.bolt.LastIndex()
	if err != nil {
		return p, err
	}
	if last > p.Index {
		var l raft.Log
		if err := b.bolt.GetLog(last, &l); err != nil {
			return p, fmt.Errorf("store: log entry %d: %w", last, err)
		}
		p = Position{Term: l.Term, Index: l.Index}
	}
	return p, nil
}

// ReadRecover is recover's read (D2): the store opened read-only, the
// latest snapshot and every stored entry, committed or not, replayed into a
// new machine without a membership writer or an audit, the latest Raft
// configuration and the position. Unlike ReadMachine it reads a node that
// is not alone. A replay that stalls shows in the machine's view.
func ReadRecover(dir, nodeID string) (*clusterstate.Machine, []Server, Position, error) {
	return readOffline(dir, nodeID, false)
}

// Recover runs the library's RecoverCluster on the store in dir (D8b):
// the latest snapshot and every stored entry are replayed into a new
// machine, transform changes it, and a snapshot of the result is written
// with servers as the Raft configuration (every one a voter at its
// address, as raftAddress gives it); then the whole log is deleted. It can
// be repeated: a second run finds the snapshot it wrote and no entry after
// it (hashicorp/raft v1.8.0 api.go RecoverCluster).
func Recover(dir, nodeID string, servers []Server, transform func(*clusterstate.Machine) error) error {
	if !Exists(dir) {
		return fmt.Errorf("%s: %w", dir, ErrNotInitialised)
	}
	var cfg raft.Configuration
	for _, s := range servers {
		cfg.Servers = append(cfg.Servers, raft.Server{Suffrage: raft.Voter, ID: raft.ServerID(s.ID), Address: raftAddress(s.Address)})
	}
	b, err := openBackends(dir, true)
	if err != nil {
		return err
	}
	defer b.bolt.Close()
	_, trans := raft.NewInmemTransport(raft.ServerAddress("recover-" + nodeID))
	defer trans.Close()
	f := &recoverFSM{machine: clusterstate.New(), transform: transform}
	if err := raft.RecoverCluster(raftConfig(nodeID, true), f, b.bolt, b.bolt, b.snaps, trans, cfg); err != nil {
		return fmt.Errorf("store: recover: %w", err)
	}
	return nil
}

// recoverFSM is RecoverCluster's state machine: entries are applied as the
// running node would (no writer, no audit), and the snapshot is taken after
// the transform.
type recoverFSM struct {
	machine   *clusterstate.Machine
	transform func(*clusterstate.Machine) error
}

func (f *recoverFSM) Apply(l *raft.Log) any { return f.machine.Apply(l.Index, l.Data) }

func (f *recoverFSM) Snapshot() (raft.FSMSnapshot, error) {
	if v := f.machine.View(); v.Stalled != nil {
		return nil, fmt.Errorf("the replay stopped at index %d: %s", v.Stalled.Index, v.Stalled.Reason)
	}
	if err := f.transform(f.machine); err != nil {
		return nil, err
	}
	b, err := f.machine.Snapshot()
	if err != nil {
		return nil, err
	}
	return fsmSnapshot(b), nil
}

func (f *recoverFSM) Restore(rc io.ReadCloser) error {
	defer rc.Close()
	return f.machine.Restore(rc)
}

// WriteRestored makes a new store in dir for a restore (D20): an empty log
// and one file snapshot holding state at index, term 1, with this node
// alone as a voter (its address as Bootstrap gives it) committed at index
// 1. Nothing is stored in the stable store: NewRaft starts from the
// snapshot, at term 0, and a single voter elects itself in term 1. dir
// must not exist.
func WriteRestored(dir, nodeID, peerAddress string, index uint64, state []byte) error {
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("store: %s already exists", dir)
	}
	if index == 0 {
		return errors.New("store: a restored state needs an applied index")
	}
	if err := makeDir(dir); err != nil {
		return fmt.Errorf("store: create %s: %w", dir, err)
	}
	b, err := openBackends(dir, true)
	if err != nil {
		return err
	}
	defer b.bolt.Close()
	addr := raftAddress(peerAddress)
	_, trans := raft.NewInmemTransport(addr)
	defer trans.Close()
	cfg := raft.Configuration{Servers: []raft.Server{{Suffrage: raft.Voter, ID: raft.ServerID(nodeID), Address: addr}}}
	sink, err := b.snaps.Create(1, index, 1, cfg, 1, trans)
	if err != nil {
		return fmt.Errorf("store: create the snapshot: %w", err)
	}
	if err := fsmSnapshot(state).Persist(sink); err != nil {
		return fmt.Errorf("store: write the snapshot: %w", err)
	}
	for _, d := range []string{filepath.Join(dir, "snapshots"), dir} {
		if err := syncDirPath(d); err != nil {
			return err
		}
	}
	return nil
}

func syncDirPath(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}
