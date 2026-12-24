package replication

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// receiveSession is an open receive, or a discard, of one guest.
type receiveSession struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// refusal is the receiver's answer that is not "accepted".
type refusal struct{ reason, text string }

func (r *refusal) Error() string { return r.reason + ": " + r.text }

func refuse(reason, format string, args ...any) error {
	return &refusal{reason: reason, text: fmt.Sprintf(format, args...)}
}

// Receive runs the receiver's half of the stream of GET
// /replicas/{id}/receive (D12 to D14) and closes the stream. It is audited
// when it opens and when it ends, with the origin node and the bytes.
func (s *Service) Receive(ctx context.Context, conn Conn, who Caller, guestID string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	entry := audit.Entry{ActorID: who.Actor.ID, ActorName: who.Actor.Name, PeerUID: who.PeerUID, RequestID: who.RequestID,
		Action: "replica.receive", ResourceType: ResourceReplica, ResourceID: guestID}
	var hdr Message
	var bytes int64
	opened := false
	err := func() error {
		var err error
		if hdr, err = readMsg(ctx, conn); err != nil {
			return err
		}
		if hdr.Type != msgHeader || hdr.GuestID != guestID {
			return refuse(models.ReasonInvalid, "the first message must be the header of this guest's stream")
		}
		// Step 9a-2b, D9: the origin the caller names (skep-api, from the
		// node envelope it checked) is recorded, not the header's; the
		// header's is kept only when the caller names none (root).
		if who.OriginNode != "" {
			hdr.OriginNode = who.OriginNode
		}
		entry.Phase, entry.Outcome = audit.Requested, audit.Success
		entry.Details = map[string]any{"origin_node": hdr.OriginNode, "mode": hdr.Mode, "kind": hdr.Kind}
		if who.Envelope != "" {
			entry.Details["envelope"] = who.Envelope
		}
		if err := s.opts.Audit.Write(ctx, entry); err != nil {
			return err
		}
		opened = true
		release, err := s.openReceive(guestID, cancel)
		if err != nil {
			return err
		}
		defer release()
		bytes, err = s.receive(ctx, conn, hdr)
		return err
	}()
	entry.Phase, entry.Outcome = audit.Finished, audit.Success
	entry.Details = map[string]any{"origin_node": hdr.OriginNode, "mode": hdr.Mode, "bytes": bytes}
	var r *refusal
	switch {
	case errors.As(err, &r):
		entry.Outcome, entry.Details["reason"] = audit.Failure, r.reason
		_ = writeMsg(ctx, conn, Message{Type: msgRefused, Reason: r.reason, Text: r.text})
		conn.Close(false)
	case err != nil:
		entry.Outcome, entry.Details["reason"] = audit.Failure, models.ReasonStreamEnded
		conn.Close(false)
		s.log.Warn("a receive ended", "guest_id", guestID, "error", err)
	default:
		conn.Close(true)
	}
	if opened {
		actx, acancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer acancel()
		if err := s.opts.Audit.Write(actx, entry); err != nil {
			s.log.Error("the end of a receive was not audited", "guest_id", guestID, "error", err)
		}
	}
}

func (s *Service) openReceive(guestID string, cancel context.CancelFunc) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, open := s.receives[guestID]; open {
		return nil, refuse(models.ReasonBusy, "a receive or a discard of this guest is already open")
	}
	if len(s.receives) >= MaxReceives {
		return nil, refuse(models.ReasonBusy, "this node already has %d receives open", MaxReceives)
	}
	sess := &receiveSession{cancel: cancel, done: make(chan struct{})}
	s.receives[guestID] = sess
	return func() {
		s.mu.Lock()
		delete(s.receives, guestID)
		s.mu.Unlock()
		close(sess.done)
	}, nil
}

// checkHeader refuses a header that does not describe a guest's tree.
func checkHeader(h Message) error {
	bad := func(what string) error { return refuse(models.ReasonInvalid, "invalid header: %s", what) }
	switch {
	case !hostops.ValidID(h.GuestID):
		return bad("guest ID")
	case h.Kind != hostops.OwnerVM && h.Kind != hostops.OwnerContainer:
		return bad("kind")
	case h.Mode != ModeFull && h.Mode != ModeIncrement:
		return bad("mode")
	case h.Base == nil || len(h.Datasets) == 0 || len(h.Base.GUIDs) != len(h.Datasets):
		return bad("base")
	case (h.Mode == ModeIncrement) != (h.From != nil):
		return bad("from")
	case h.Kind == hostops.OwnerContainer && len(h.Datasets) != 1:
		return bad("a container has one dataset")
	}
	n, ok := hostops.ParseReplicationName(h.Base.Snapshot)
	if !ok {
		return bad("base snapshot")
	}
	if h.From != nil {
		if m, ok := hostops.ParseReplicationName(h.From.Snapshot); !ok || m >= n {
			return bad("from snapshot")
		}
	}
	seen := map[string]bool{}
	for i, d := range h.Datasets {
		disk := d.Rel != "" && hostops.ValidTreeName(h.Kind, d.Rel)
		switch {
		case seen[d.Rel], h.Base.GUIDs[d.Rel] == "":
			return bad("datasets")
		case i == 0 && (d.Rel != "" || d.Kind != "filesystem"):
			return bad("the first dataset is the guest's top filesystem")
		case i > 0 && (!disk || d.Kind != "volume"):
			return bad("dataset " + d.Rel)
		}
		seen[d.Rel] = true
	}
	return nil
}

// receive checks the header, answers go or a refusal, and receives.
func (s *Service) receive(ctx context.Context, conn Conn, hdr Message) (int64, error) {
	if err := checkHeader(hdr); err != nil {
		return 0, err
	}
	def, err := parseDefinition(hdr.Definition)
	if err != nil || def.Kind != hdr.Kind {
		return 0, refuse(models.ReasonInvalid, "invalid definition")
	}
	id, pool := hdr.GuestID, s.opts.Pool
	if owner, err := s.opts.Store.GuestExists(ctx, id); err != nil {
		return 0, err
	} else if owner {
		return 0, refuse(models.ReasonIsOwner, "this node holds the guest itself; a guest is never replicated to its owner")
	}
	if moving, err := s.moving(ctx, id); err != nil {
		return 0, err
	} else if moving {
		return 0, refuse(models.ReasonMoving, "the guest is moving on this node; its replica is left alone until the move has ended")
	}
	if pool == "" || s.opts.Ops.Repl == nil {
		return 0, refuse(models.ReasonNoReplicaPool, "this node has no ZFS pool for replicas (replication.pool)")
	}
	if err := s.sweep(ctx, id); err != nil {
		return 0, err
	}
	rec, have, err := s.opts.Store.Replica(ctx, id)
	if err != nil {
		return 0, err
	}
	if hdr.Mode == ModeIncrement {
		if !have || rec.State != models.ReplicaReady || rec.Base == nil || !rec.Base.Same(*hdr.From) {
			return 0, refuse(models.ReasonBaseMismatch, "the increment's base is not the replica's base; send a full copy")
		}
	} else {
		for _, mac := range def.MACAddresses {
			if err := s.opts.Store.MACHeld(ctx, mac); err != nil {
				var me *models.Error
				if errors.As(err, &me) {
					return 0, refuse(models.ReasonMACInUse, "the MAC address %s is held by a guest of this node", mac)
				}
				return 0, err
			}
		}
	}
	if have && rec.Kind != hdr.Kind {
		return 0, refuse(models.ReasonInvalid, "the replica is of another kind")
	}
	copy := database.ReplicaCopy{Base: *hdr.Base, Definition: hdr.Definition, MACs: def.MACAddresses, OriginNode: hdr.OriginNode}
	if hdr.Mode == ModeIncrement {
		return s.receiveIncrement(ctx, conn, hdr, rec, copy)
	}
	return s.receiveFull(ctx, conn, hdr, rec, have, copy)
}

// datasets receives every dataset of the stream into the slot and checks
// that each one's new snapshot has the header's GUID: ZFS skips a stream of
// a snapshot it already has and exits 0 (job 1L, Z4). After each one the
// slot must hold exactly the header's datasets so far (checkSlot).
//
// A refusal after go is sent only after the sender's messages up to its
// last one were read and dropped: the sender reads nothing while it sends,
// so a refusal sent at once would meet a write failure on its side and
// reach it as a stream that ended, not as the reason.
func (s *Service) datasets(ctx context.Context, conn Conn, hdr Message, slot hostops.ReplicaSlot) (total int64, err error) {
	if err := writeMsg(ctx, conn, Message{Type: msgGo}); err != nil {
		return 0, err
	}
	last := false
	defer func() {
		var r *refusal
		if !last && errors.As(err, &r) {
			drainToLast(ctx, conn)
		}
	}()
	for i, d := range hdr.Datasets {
		m, err := readMsg(ctx, conn)
		if err != nil {
			return total, err
		}
		if m.Type != msgBegin || m.Rel != d.Rel {
			return total, refuse(models.ReasonInvalid, "the datasets do not come in the header's order")
		}
		n, err := s.dataset(ctx, conn, hdr.GuestID, slot, d)
		total += n
		if err != nil {
			return total, err
		}
		want := hdr.Datasets
		if slot == hostops.ReplicaNext {
			want = hdr.Datasets[:i+1]
		}
		t, err := s.checkSlot(ctx, hdr.GuestID, slot, want)
		if err != nil {
			return total, err
		}
		got := ""
		for _, sn := range t.Snapshots {
			if sn.Name == t.Top+suffix(d.Rel)+"@"+hdr.Base.Snapshot {
				got = sn.GUID
			}
		}
		if got != hdr.Base.GUIDs[d.Rel] {
			return total, refuse(models.ReasonReceiveFailed, "dataset %q: the received snapshot is not the one sent", d.Rel)
		}
	}
	m, err := readMsg(ctx, conn)
	if err != nil {
		return total, err
	}
	if m.Type != msgLast {
		return total, refuse(models.ReasonInvalid, "a %q message where last was due", m.Type)
	}
	last = true
	return total, nil
}

// checkSlot is review fix F1 (a): what a stream brought is chosen by the
// caller of the receive route, so the slot must hold exactly want, the top
// a filesystem and each disk<slot> a volume, and nothing else. A full
// copy's slot holds the header's datasets received so far; an increment's
// holds them all from the start.
func (s *Service) checkSlot(ctx context.Context, id string, slot hostops.ReplicaSlot, want []StreamDataset) (hostops.Tree, error) {
	t, err := s.opts.Ops.Repl.ReplicaContents(ctx, s.opts.Pool, id, slot)
	if err != nil {
		return t, err
	}
	kinds := map[string]string{}
	for _, d := range want {
		kinds[d.Rel] = d.Kind
	}
	for _, d := range t.Datasets {
		k, ok := kinds[t.Rel(d.Name)]
		switch {
		case !ok:
			return t, refuse(models.ReasonReceiveFailed, "the copy brought the dataset %s, which the header does not name", d.Name)
		case k != d.Type:
			return t, refuse(models.ReasonReceiveFailed, "the dataset %s is a %s, not a %s", d.Name, d.Type, k)
		}
		delete(kinds, t.Rel(d.Name))
	}
	for _, d := range want {
		if _, missing := kinds[d.Rel]; missing {
			return t, refuse(models.ReasonReceiveFailed, "the dataset %q is missing from the replica", d.Rel)
		}
	}
	return t, nil
}

// drainToLast reads and drops messages until the sender's last one, an
// error, or a silence of IdleTimeout.
func drainToLast(ctx context.Context, conn Conn) {
	for {
		bin, data, err := read(ctx, conn)
		if err != nil {
			return
		}
		var m Message
		if !bin && json.Unmarshal(data, &m) == nil && m.Type == msgLast {
			return
		}
	}
}

func suffix(rel string) string {
	if rel == "" {
		return ""
	}
	return "/" + rel
}

// dataset feeds one dataset's binary messages to zfs receive. The last
// chunk is held back until the end message's byte count and SHA-256 are
// checked: on a mismatch the stream is cut short instead, and ZFS keeps
// nothing of an incomplete stream (job 1L, Z5).
func (s *Service) dataset(ctx context.Context, conn Conn, guestID string, slot hostops.ReplicaSlot, d StreamDataset) (int64, error) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	result := make(chan error, 1)
	go func() {
		err := s.opts.Ops.Repl.Receive(rctx, s.opts.Pool, guestID, slot, d.Rel, d.Kind, pr)
		pr.CloseWithError(errors.New("zfs receive ended"))
		result <- err
	}()
	sum := sha256.New()
	var n int64
	var held []byte
	var zfsErr error
	feed := func(b []byte) {
		if zfsErr == nil && len(b) > 0 {
			if _, err := pw.Write(b); err != nil {
				zfsErr = err
			}
		}
	}
	for {
		bin, data, err := read(ctx, conn)
		if err != nil {
			pw.CloseWithError(err)
			cancel()
			<-result
			return n, err
		}
		if bin {
			sum.Write(data)
			n += int64(len(data))
			feed(held)
			held = append(held[:0], data...)
			continue
		}
		m, err := decode(data)
		if err != nil || m.Type != msgEnd || m.Rel != d.Rel {
			pw.CloseWithError(errors.New("unexpected message"))
			<-result
			return n, refuse(models.ReasonInvalid, "a message other than the dataset's end inside its data")
		}
		if m.Bytes != n || m.SHA256 != hex.EncodeToString(sum.Sum(nil)) {
			pw.CloseWithError(errors.New("checksum"))
			<-result
			return n, refuse(models.ReasonChecksum, "dataset %q: the data received does not match its byte count and SHA-256", d.Rel)
		}
		feed(held)
		pw.Close()
		err = <-result
		if err == nil && zfsErr != nil {
			err = zfsErr
		}
		if err != nil {
			return n, refuse(models.ReasonReceiveFailed, "dataset %q: %v", d.Rel, err)
		}
		return n, nil
	}
}

// receiveFull is D13: the copy goes into <G>.next, then R1 to R5.
func (s *Service) receiveFull(ctx context.Context, conn Conn, hdr Message, rec database.ReplicaRecord, have bool, c database.ReplicaCopy) (int64, error) {
	repl, pool, id := s.opts.Ops.Repl, s.opts.Pool, hdr.GuestID
	if err := repl.EnsureReplicaParent(ctx, pool); err != nil {
		return 0, err
	}
	if !have {
		rec = database.ReplicaRecord{GuestID: id, Kind: hdr.Kind, State: models.ReplicaReceiving, OriginNode: hdr.OriginNode}
		if err := s.opts.Store.PutReplica(ctx, rec); err != nil {
			return 0, err
		}
	}
	n, err := s.datasets(ctx, conn, hdr, hostops.ReplicaNext)
	if err == nil {
		_, err = s.checkSlot(ctx, id, hostops.ReplicaNext, hdr.Datasets)
	}
	if err != nil {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if derr := repl.DestroyReplica(cctx, pool, id, hostops.ReplicaNext); derr != nil {
			s.log.Error("a partial copy was not destroyed", "guest_id", id, "error", derr)
		}
		if !have {
			_ = s.opts.Store.DeleteReplica(cctx, id)
		}
		return n, err
	}
	c.Bytes = n
	// R1: the record says replacing, with the new base and definition.
	rec.State, rec.Pending = models.ReplicaReplacing, &c
	if err := s.opts.Store.PutReplica(ctx, rec); err != nil {
		return n, err
	}
	// R2 to R4, each durable before the next; then the verdict, then R5.
	if err := s.replace(ctx, id, false); err != nil {
		return n, err
	}
	if err := writeMsg(ctx, conn, Message{Type: msgVerdict, Accepted: true, Base: hdr.Base}); err != nil {
		s.log.Warn("the verdict was not delivered; the sender's next run finds the base", "guest_id", id, "error", err)
	}
	// Review fix F4: the copy is accepted; an old copy left is the sweep's.
	if err := s.replace(ctx, id, true); err != nil {
		s.log.Error("the old copy was not destroyed; the sweep destroys it", "guest_id", id, "error", err)
	}
	return n, nil
}

// receiveIncrement is D14: into <G> without -F, after bringing back to the
// base any dataset whose newest snapshot is not the base.
func (s *Service) receiveIncrement(ctx context.Context, conn Conn, hdr Message, rec database.ReplicaRecord, c database.ReplicaCopy) (int64, error) {
	repl, pool, id := s.opts.Ops.Repl, s.opts.Pool, hdr.GuestID
	tree, err := repl.ReplicaTree(ctx, pool, id, hostops.ReplicaMain)
	if err != nil {
		return 0, err
	}
	old, _ := hostops.ParseReplicationName(rec.Base.Snapshot)
	have, ok := baseOf(tree, old)
	if !ok || !have.Same(*rec.Base) || len(tree.Datasets) != len(hdr.Datasets) {
		return 0, refuse(models.ReasonBaseMismatch, "the replica's datasets do not hold its base; send a full copy")
	}
	for _, d := range tree.Datasets {
		if newerThan(tree, d.Name, rec.Base.Snapshot) {
			if err := repl.RollbackReplica(ctx, pool, id, tree.Rel(d.Name), old); err != nil {
				return 0, err
			}
		}
	}
	n, err := s.datasets(ctx, conn, hdr, hostops.ReplicaMain)
	if err == nil {
		_, err = s.checkSlot(ctx, id, hostops.ReplicaMain, hdr.Datasets)
	}
	if err != nil {
		// Back to the base: what the stream brought is destroyed (F1 c).
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if terr := s.tidy(cctx, id); terr != nil {
			s.log.Error("a refused increment was not cleared; the sweep clears it", "guest_id", id, "error", terr)
		}
		return n, err
	}
	// The record's base and definition change in one statement; until
	// then the old base stands.
	c.Bytes = n
	rec.Base, rec.Definition, rec.MACs, rec.OriginNode, rec.Bytes, rec.ReceivedAt = &c.Base, c.Definition, c.MACs, c.OriginNode, n, time.Now().UTC()
	if err := s.opts.Store.PutReplica(ctx, rec); err != nil {
		return n, err
	}
	next, _ := hostops.ParseReplicationName(c.Base.Snapshot)
	if err := repl.HoldReplica(ctx, pool, id, hostops.ReplicaMain, next); err != nil {
		return n, err
	}
	if err := repl.DropReplicaSnapshot(ctx, pool, id, hostops.ReplicaMain, old); err != nil {
		return n, err
	}
	if err := writeMsg(ctx, conn, Message{Type: msgVerdict, Accepted: true, Base: &c.Base}); err != nil {
		s.log.Warn("the verdict was not delivered; the sender's next run finds the base", "guest_id", id, "error", err)
	}
	return n, nil
}

func decode(data []byte) (Message, error) {
	var m Message
	err := json.Unmarshal(data, &m)
	return m, err
}
