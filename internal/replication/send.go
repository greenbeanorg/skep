package replication

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// sendSession is a running guest.replicate: the stream attaches to it once.
type sendSession struct {
	taskID   string
	attach   chan Conn
	attached bool
	// done is closed when the task has finished with the stream, and
	// finished when the task has returned.
	done     chan struct{}
	finished chan struct{}
}

// AttachSend hands the stream of GET /replications/{task_id}/send to its
// task, once, and returns when the task is done with it. A task that is
// not waiting, or already attached, is refused before anything is read.
func (s *Service) AttachSend(taskID string) (func(Conn), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sess := range s.sends {
		if sess.taskID != taskID {
			continue
		}
		if sess.attached {
			return nil, models.ReplicationRefused(models.ReasonBusy, "the replication's stream is already attached", nil)
		}
		sess.attached = true
		return func(c Conn) {
			if c == nil {
				return
			}
			select {
			case sess.attach <- c:
				<-sess.done
			case <-sess.done:
				c.Close(false)
			}
		}, nil
	}
	return nil, fmt.Errorf("replication task %s waiting for its stream: %w", taskID, models.ErrNotFound)
}

func baseOf(t hostops.Tree, n int64) (models.ReplicaBase, bool) {
	short, err := hostops.ReplicationSnapshotName(n)
	if err != nil {
		return models.ReplicaBase{}, false
	}
	b := models.ReplicaBase{Snapshot: short, GUIDs: map[string]string{}}
	snaps := t.SnapshotsNamed(short)
	if len(snaps) != len(t.Datasets) || len(snaps) == 0 {
		return b, false
	}
	for _, sn := range snaps {
		ds, _, _ := cutAt(sn.Name)
		b.GUIDs[t.Rel(ds)] = sn.GUID
	}
	return b, true
}

func cutAt(name string) (string, string, bool) {
	for i := range len(name) {
		if name[i] == '@' {
			return name[:i], name[i+1:], true
		}
	}
	return name, "", false
}

func numbers(t hostops.Tree, guestID string) []int64 {
	var out []int64
	for _, short := range hostops.ReplicationNames(t.Snapshots, guestID) {
		n, _ := hostops.ParseReplicationName(short)
		out = append(out, n)
	}
	return out
}

func (s *Service) register(guestID, taskID string) (*sendSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exclusive[guestID] > 0 {
		return nil, models.ReplicationRefused(models.ReasonBusy,
			"the guest is being deleted, rolled back or changed; replicate it when that has finished", nil)
	}
	sess := &sendSession{taskID: taskID, attach: make(chan Conn), done: make(chan struct{}), finished: make(chan struct{})}
	s.sends[guestID] = sess
	return sess, nil
}

func (s *Service) unregister(guestID string, sess *sendSession) {
	s.mu.Lock()
	if s.sends[guestID] == sess {
		delete(s.sends, guestID)
	}
	if s.slots[guestID] == sess.taskID {
		delete(s.slots, guestID)
	}
	s.mu.Unlock()
	close(sess.finished)
}

// runReplicate is guest.replicate (D7, D8).
func (s *Service) runReplicate(ctx context.Context, task tasks.Task, report tasks.Reporter) (any, error) {
	var p models.ReplicateRequest
	if err := json.Unmarshal(task.Payload, &p); err != nil {
		return nil, err
	}
	sess, err := s.register(p.GuestID, task.ID)
	if err != nil {
		return nil, failure(err)
	}
	defer s.unregister(p.GuestID, sess)
	defer close(sess.done)
	if s.opts.Ops.Repl == nil {
		return nil, refused(models.ReasonInvalid, "replication is not available on this host")
	}
	g, tree, err := s.replicable(ctx, p.Kind, p.GuestID)
	if err != nil {
		return nil, failure(err)
	}
	repl := s.opts.Ops.Repl
	// A move's last copy is of a stopped guest, whatever skep-api believes:
	// what the guest wrote after it would be lost (amendment 10). A guest
	// with a move row is not started, so it stays stopped.
	if p.LastCopy {
		if s.opts.Moves == nil {
			return nil, failure(models.MoveRefused(models.ReasonRunning, "this agent cannot say that the guest is stopped", nil))
		}
		if err := s.opts.Moves.CheckStopped(ctx, p.Kind, p.GuestID); err != nil {
			return nil, failure(err)
		}
	}

	from, n, mode := plan(tree, p.GuestID, p.Base)
	report.Progress("taking the replication snapshot", map[string]any{"snapshot": hostops.ReplicationPrefix + strconv.FormatInt(n, 10), "mode": mode})
	if err := repl.TakeReplicationSnapshot(ctx, g.pool, g.owner, n); err != nil {
		return nil, failure(err)
	}
	// Until the stream has started, a failure destroys the new snapshot.
	drop := func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if err := repl.DropReplication(cctx, g.pool, g.owner, n); err != nil {
			s.log.Error("the new replication snapshot was not destroyed", "guest_id", p.GuestID, "n", n, "error", err)
		}
	}
	// Review fix F3: the definition is read after the snapshot; a disk
	// added or removed in between fails the run.
	if changed, err := s.changed(ctx, &g, n); err != nil || changed {
		drop()
		if err != nil {
			return nil, failure(err)
		}
		return nil, failed(models.ReasonGuestChanged,
			"the guest's disks changed while its replication snapshot was taken; the next replication is consistent", p.GuestID)
	}
	hdr, err := s.header(ctx, g, p, mode, from, n)
	if err != nil {
		drop()
		return nil, failure(err)
	}
	report.Progress("waiting for the stream", nil)
	var conn Conn
	select {
	case conn = <-sess.attach:
	case <-time.After(AttachTimeout):
		drop()
		return nil, failed(models.ReasonNotAttached, "the stream was not attached within a minute", p.GuestID)
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
	started := time.Now()
	res, out := s.send(ctx, conn, hdr, g, from, n)
	switch out.kind {
	case outcomeAccepted:
		conn.Close(true)
		destroyed, err := s.settle(ctx, g, n)
		if err != nil {
			return nil, err
		}
		if p.MoveID != "" && s.opts.Moves != nil {
			// The target has the copy: a move that ended meanwhile (its row
			// is gone) does not make it a failure (review fix F10).
			err := s.opts.Moves.SetBase(ctx, p.GuestID, p.MoveID, *hdr.Base)
			if errors.Is(err, database.ErrMoveConflict) {
				s.log.Info("the move this copy was made for has ended; the copy stands", "guest_id", p.GuestID, "move_id", p.MoveID,
					"base", hdr.Base.Snapshot)
			} else if err != nil {
				return nil, err
			}
		}
		return models.ReplicateResult{GuestID: p.GuestID, Mode: mode, Bytes: res, Seconds: time.Since(started).Seconds(),
			Base: *hdr.Base, Destroyed: destroyed}, nil
	case outcomeUnknown:
		conn.Close(false)
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if err := repl.HoldReplication(cctx, g.pool, g.owner, n); err != nil {
			s.log.Error("the new replication snapshot was not held", "guest_id", p.GuestID, "error", err)
		}
		return nil, failed(models.ReasonOutcomeKnown,
			"the stream ended after the last message without the receiver's verdict; the next replication finds out which base the target has", p.GuestID)
	}
	conn.Close(false)
	drop()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if out.reason == models.ReasonStreamEnded || out.reason == "" {
		return nil, failed(models.ReasonStreamEnded, "the stream ended before every dataset was sent: "+out.text, p.GuestID)
	}
	return nil, &tasks.Failure{Code: models.CodeReplicationRefused, Message: "the receiver refused the copy: " + out.text,
		Details: map[string]any{"reason": out.reason, "guest_id": p.GuestID}}
}

// plan is the run's numbers and mode: n = max(the owner's numbers, the
// named base's) + 1 (D4); an increment from the base only when it equals
// one of the owner's replication snapshots (D6), else a full copy (from
// 0). The status read (step 9a-2c, D1) uses it too.
func plan(tree hostops.Tree, guestID string, base *models.ReplicaBase) (from, n int64, mode string) {
	nums := numbers(tree, guestID)
	if base != nil {
		m, _ := hostops.ParseReplicationName(base.Snapshot)
		if have, ok := baseOf(tree, m); ok && slices.Contains(nums, m) && have.Same(*base) {
			from = m
		}
		nums = append(nums, m)
	}
	n = slices.Max(append(nums, 0)) + 1
	mode = ModeFull
	if from != 0 {
		mode = ModeIncrement
	}
	return from, n, mode
}

// replicable loads a guest and its tree and refuses it as guest.replicate
// does: a directory pool, no ZFS disk, several pools, an encrypted
// dataset. The check (step 9a-2b, D16) uses it too.
func (s *Service) replicable(ctx context.Context, kind, id string) (guest, hostops.Tree, error) {
	g, err := s.loadGuest(ctx, kind, id)
	if err != nil {
		return g, hostops.Tree{}, err
	}
	tree, err := s.opts.Ops.Repl.ReplicationTree(ctx, g.pool, g.owner)
	if err != nil {
		return g, tree, err
	}
	return g, tree, CheckUnencrypted(tree, ReplicationRefusals)
}

// CheckUnencrypted refuses a tree with an encrypted dataset (A5).
func CheckUnencrypted(tree hostops.Tree, r Refusals) error {
	for _, d := range tree.Datasets {
		if d.Encryption != "" && d.Encryption != "off" {
			return r.Err(models.ReasonEncrypted,
				"the dataset "+d.Name+" is encrypted; encrypted guests cannot be "+r.Verb+" in this version", map[string]any{"dataset": d.Name})
		}
	}
	return nil
}

// zfsDisks is the sorted names, relative to the guest's top, of the
// datasets the definition says the guest has.
func zfsDisks(d Definition) []string {
	out := []string{""}
	if d.VM != nil {
		for _, disk := range d.VM.Disks {
			if disk.Media == "" {
				out = append(out, "disk"+strconv.Itoa(disk.Slot))
			}
		}
	}
	slices.Sort(out)
	return out
}

// changed reads the guest's definition into g and says whether its ZFS
// disks differ from the tree's datasets or from those that carry
// skep-repl-<n>.
func (s *Service) changed(ctx context.Context, g *guest, n int64) (bool, error) {
	later, err := s.loadGuest(ctx, g.owner.Kind, g.owner.ID)
	if err != nil {
		return false, err
	}
	tree, err := s.opts.Ops.Repl.ReplicationTree(ctx, g.pool, g.owner)
	if err != nil {
		return false, err
	}
	short, _ := hostops.ReplicationSnapshotName(n)
	var all, snapped []string
	for _, d := range tree.Datasets {
		all = append(all, tree.Rel(d.Name))
	}
	for _, sn := range tree.SnapshotsNamed(short) {
		ds, _, _ := cutAt(sn.Name)
		snapped = append(snapped, tree.Rel(ds))
	}
	slices.Sort(all)
	slices.Sort(snapped)
	want := zfsDisks(later.def)
	g.def = later.def
	return later.pool != g.pool || !slices.Equal(want, all) || !slices.Equal(want, snapped), nil
}

// header builds the stream's first message.
func (s *Service) header(ctx context.Context, g guest, p models.ReplicateRequest, mode string, from, n int64) (Message, error) {
	repl := s.opts.Ops.Repl
	tree, err := repl.ReplicationTree(ctx, g.pool, g.owner)
	if err != nil {
		return Message{}, err
	}
	base, ok := baseOf(tree, n)
	if !ok {
		return Message{}, errors.New("replication: the new snapshot is not on every dataset")
	}
	def, err := json.Marshal(g.def)
	if err != nil {
		return Message{}, err
	}
	hdr := Message{Type: msgHeader, GuestID: p.GuestID, Kind: p.Kind, Mode: mode, Base: &base, Definition: def,
		OriginNode: s.opts.NodeID}
	if from != 0 {
		hdr.From = p.Base
	}
	for _, d := range tree.Datasets {
		rel := tree.Rel(d.Name)
		size, err := repl.SendSize(ctx, g.pool, g.owner, rel, from, n)
		if err != nil {
			return Message{}, err
		}
		kind := "filesystem"
		if d.Type == "volume" {
			kind = "volume"
		}
		hdr.Datasets = append(hdr.Datasets, StreamDataset{Rel: rel, Kind: kind, Size: size})
	}
	return hdr, nil
}

const (
	outcomeAccepted = iota + 1
	outcomeFailed
	outcomeUnknown
)

type outcome struct {
	kind         int
	reason, text string
}

// send runs the sender's half of the stream and says which of D8's three
// outcomes it reached, with the bytes sent.
func (s *Service) send(ctx context.Context, conn Conn, hdr Message, g guest, from, n int64) (int64, outcome) {
	ended := func(err error) outcome {
		return outcome{kind: outcomeFailed, reason: models.ReasonStreamEnded, text: err.Error()}
	}
	if err := writeMsg(ctx, conn, hdr); err != nil {
		return 0, ended(err)
	}
	m, err := readMsg(ctx, conn)
	switch {
	case err != nil:
		return 0, ended(err)
	case m.Type == msgRefused:
		return 0, outcome{kind: outcomeFailed, reason: m.Reason, text: m.Text}
	case m.Type != msgGo:
		return 0, ended(fmt.Errorf("a %q message where go was due", m.Type))
	}
	var total int64
	for _, d := range hdr.Datasets {
		if err := writeMsg(ctx, conn, Message{Type: msgBegin, Rel: d.Rel}); err != nil {
			return total, ended(err)
		}
		sctx, cancel := context.WithCancel(ctx)
		w := newChunkWriter(sctx, conn, cancel)
		err := s.opts.Ops.Repl.Send(sctx, g.pool, g.owner, d.Rel, from, n, w)
		if err == nil {
			err = w.flush()
		}
		if err != nil {
			// After a failed Send no timed chunk follows.
			w.stop()
		}
		cancel()
		sent, wrErr := w.counts()
		total += sent
		if err != nil {
			if wrErr != nil {
				err = wrErr
			}
			return total, ended(err)
		}
		if err := writeMsg(ctx, conn, Message{Type: msgEnd, Rel: d.Rel, Bytes: sent, SHA256: w.digest()}); err != nil {
			return total, ended(err)
		}
	}
	if err := writeMsg(ctx, conn, Message{Type: msgLast}); err != nil {
		return total, ended(err)
	}
	// From here, an end without a verdict leaves the outcome unknown (c).
	m, err = readMsgWithin(ctx, conn, VerdictTimeout)
	switch {
	case err != nil:
		return total, outcome{kind: outcomeUnknown}
	case m.Type == msgVerdict && m.Accepted && m.Base != nil && m.Base.Same(*hdr.Base):
		return total, outcome{kind: outcomeAccepted}
	case m.Type == msgRefused || (m.Type == msgVerdict && !m.Accepted):
		return total, outcome{kind: outcomeFailed, reason: m.Reason, text: m.Text}
	}
	return total, outcome{kind: outcomeUnknown}
}

// settle is outcome (a): the new snapshot is held, every other replication
// snapshot of the guest released and destroyed.
func (s *Service) settle(ctx context.Context, g guest, n int64) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	repl := s.opts.Ops.Repl
	if err := repl.HoldReplication(ctx, g.pool, g.owner, n); err != nil {
		return nil, err
	}
	tree, err := repl.ReplicationTree(ctx, g.pool, g.owner)
	if err != nil {
		return nil, err
	}
	destroyed := []string{}
	for _, m := range numbers(tree, g.owner.ID) {
		if m == n {
			continue
		}
		if err := repl.DropReplication(ctx, g.pool, g.owner, m); err != nil {
			return destroyed, err
		}
		destroyed = append(destroyed, hostops.ReplicationPrefix+strconv.FormatInt(m, 10))
	}
	return destroyed, nil
}
