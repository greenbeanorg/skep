package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
	"github.com/greenbeanorg/skep/internal/cluster/store"
)

// OnSettingsChanged is installed as the state machine's settings hook: it
// wakes the ha-read long polls (step 9a-2b, D1).
func (s *Service) OnSettingsChanged() {
	s.haMu.Lock()
	if s.haCh != nil {
		close(s.haCh)
		s.haCh = nil
	}
	s.haMu.Unlock()
}

func (s *Service) settingsChanged() <-chan struct{} {
	s.haMu.Lock()
	defer s.haMu.Unlock()
	if s.haCh == nil {
		s.haCh = make(chan struct{})
	}
	return s.haCh
}

// HARead implements localapi.Backend (D1): it waits up to wait for the
// settings index to differ from after, then answers. Guests are answered
// only when current by peers-read's rule; a joining, removed, stalled or
// not current node answers none.
func (s *Service) HARead(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error) {
	a := haapi.Answer{NodeID: s.cfg.NodeID, Guests: []haapi.Guest{}}
	if r := s.removedRecord(); r != nil {
		a.ClusterID, a.Removed = r.ClusterID, true
		return a, nil
	}
	if wait > haapi.MaxWait {
		wait = haapi.MaxWait
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for s.joinState() == nil && s.machine.HA(s.cfg.NodeID).Index == after {
		ch := s.settingsChanged()
		if s.machine.HA(s.cfg.NodeID).Index != after {
			break
		}
		select {
		case <-ch:
			continue
		case <-deadline.C:
		case <-ctx.Done():
		}
		break
	}
	st := s.getStore()
	if s.removedRecord() != nil || st == nil {
		a.Removed = true
		return a, nil
	}
	if js := s.joinState(); js != nil {
		a.Joining, a.ClusterID = true, js.Admission.ClusterID
		return a, nil
	}
	covered := s.leaseCovered(st) // before the state is read (D8)
	view := s.machine.View()
	ha := s.machine.HA(s.cfg.NodeID)
	a.ClusterID, a.Index, a.FeatureLevel, a.Stalled = ha.ClusterID, ha.Index, ha.FeatureLevel, view.Stalled != nil
	a.Epoch, a.Applied = ha.Epoch, ha.Applied
	a.Current = s.acceptedNow().source == "state machine" && upToDate(st, view)
	a.Confirmed = covered && a.Current
	if a.Stalled || !a.Current {
		return a, nil
	}
	for _, g := range ha.Guests {
		a.Guests = append(a.Guests, haapi.Guest{ID: g.Guest.ID, Kind: g.Guest.Kind, Name: g.Guest.Name, Owner: g.Guest.Owner,
			Replication: g.Settings.Replication, ReplicaReady: g.Settings.ReplicaReady, BackupJob: g.Settings.BackupJob,
			Moving: g.Settings.Moving, Activation: g.Settings.Activation, LastMove: g.Settings.LastMove, HA: g.Settings.HA})
	}
	return a, nil
}

// HAWrite implements localapi.Backend (D2): one guest.replication,
// guest.replica_ready or guest.backup_job (step 9a-3c, D4) entry whose
// origin is this node. On the leader it is
// built here; on a member it is passed to the leader with the peer
// operation ha-write, and the leader takes the origin from the calling key.
func (s *Service) HAWrite(ctx context.Context, req haapi.WriteRequest) (haapi.WriteResult, error) {
	if s.isRemoved() {
		return haapi.WriteResult{}, s.removedError()
	}
	if s.joinState() != nil {
		return haapi.WriteResult{}, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: "no_leader",
			Message: "this node is joining a cluster; nothing was written"}
	}
	if err := checkHAWrite(req); err != nil {
		return haapi.WriteResult{}, err
	}
	if err := s.mayWriteHA(req.Type); err != nil {
		return haapi.WriteResult{}, err
	}
	if s.getStore().IsLeader() {
		if hint, ok := s.notLeader(); ok {
			return haapi.WriteResult{}, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: hint.Code, Message: hint.Message}
		}
		return s.haWriteAsLeader(req, s.cfg.NodeID)
	}
	var res haapi.WriteResult
	err := s.toLeader(ctx, raftnet.OpHAWrite, req, &res)
	return res, err
}

// checkHAWrite is D2's and D3's form: one of the three types, an
// operation ID, the actor its type allows, data.
func checkHAWrite(req haapi.WriteRequest) error {
	if !haapi.IsWriteType(req.Type) || !haapi.ValidOpID(req.OpID) || len(req.RequestID) > 128 || len(req.Data) == 0 ||
		!haapi.ValidMoveActor(req.Type, req.Actor, req.Data) {
		return &localapi.OpError{HTTPStatus: http.StatusBadRequest, Code: raftnet.CodeInvalidRequest,
			Message: "ha-write needs guest.replication or guest.backup_job (actor user:NAME), guest.replica_ready (actor skep:replication), " +
				"or a move's guest.moving (started by user:NAME, aborted by user:NAME or skep:move, completed by skep:move), " +
				"guest.owner or guest.activated (skep:move), or guest.ha (user:NAME; skep:ha turns it off only), an operation ID and data; nothing was written"}
	}
	return nil
}

// mayWriteHA is the level check before anything is built: below level 2
// the refusal is 409 with code level and B7.1's text.
func (s *Service) mayWriteHA(typ string) error {
	if s.machine.WriteRefusal(typ, 1) != nil {
		return &localapi.OpError{HTTPStatus: http.StatusConflict, Code: haapi.CodeLevel, Message: haapi.LevelText + "; nothing was written"}
	}
	return nil
}

// handleHAWrite is the leader's side of a passed ha-write: decode strictly,
// check the term's barrier before anything is computed, and take the
// origin from the calling key.
func (s *Service) handleHAWrite(from raftnet.Peer, body json.RawMessage) (any, error) {
	var req haapi.WriteRequest
	if err := strictJSON(body, &req); err != nil {
		return nil, &raftnet.PeerError{Code: raftnet.CodeInvalidRequest, Message: "the ha-write request is not valid"}
	}
	if hint, ok := s.notLeader(); ok {
		return nil, hint
	}
	if err := checkHAWrite(req); err != nil {
		return nil, toPeerError(err)
	}
	if err := s.mayWriteHA(req.Type); err != nil {
		return nil, toPeerError(err)
	}
	res, err := s.haWriteAsLeader(req, from.NodeID)
	return res, toPeerError(err)
}

// haWriteStatus is the HTTP status of an apply refusal.
var haWriteStatus = map[string]int{
	clusterstate.CodeNotOwner: http.StatusConflict,
	clusterstate.CodeInvalid:  http.StatusConflict,
}

// haVoters is how many voters HA needs: with fewer, the loss of one node
// leaves no majority to decide anything (ADR 0014 A8).
const haVoters = 3

// enoughVoters refuses guest.ha on while the leader's latest configuration
// has fewer than three voters. A guest whose HA is on in the leader's state
// is not counted for: the entry changes nothing.
func (s *Service) enoughVoters(data any) error {
	d, ok := data.(clusterstate.GuestHA)
	if !ok || !d.On {
		return nil
	}
	if g, _ := s.machine.GuestSettings(d.GuestID); g.HighlyAvailable() {
		return nil
	}
	if n := len(leaseRaft{s}.Voters()); n < haVoters {
		return &localapi.OpError{HTTPStatus: http.StatusConflict, Code: haapi.CodeVoters,
			Message: fmt.Sprintf("HA needs a cluster of at least %d voters; this one has %d. Nothing was written", haVoters, n)}
	}
	return nil
}

// haWriteAsLeader builds and commits the entry with origin node. Its
// operation ID is ha:<node>:<op_id> (D3), so that no node's write can be
// another's duplicate.
func (s *Service) haWriteAsLeader(req haapi.WriteRequest, node string) (haapi.WriteResult, error) {
	data, err := haapi.Entry(req.Type, req.Data, node)
	if err != nil {
		return haapi.WriteResult{}, &localapi.OpError{HTTPStatus: http.StatusBadRequest, Code: raftnet.CodeInvalidRequest,
			Message: "the data is not a " + req.Type + " entry's (no origin and no time may be given); nothing was written"}
	}
	e, err := clusterstate.NewEntry(req.Type, "ha:"+node+":"+req.OpID, req.Actor, node, data)
	if err != nil {
		return haapi.WriteResult{}, &localapi.OpError{HTTPStatus: http.StatusBadRequest, Code: raftnet.CodeInvalidRequest, Message: err.Error()}
	}
	e.RequestID = req.RequestID
	if err := s.enoughVoters(data); err != nil {
		return haapi.WriteResult{}, err
	}
	res, err := s.getStore().Apply(e)
	if err != nil {
		if code := clusterstate.RefusalCode(err); code != "" && errors.Is(err, clusterstate.ErrRefused) {
			status, ok := haWriteStatus[code]
			if !ok {
				status = http.StatusConflict
			}
			return haapi.WriteResult{}, &localapi.OpError{HTTPStatus: status, Code: code, Message: err.Error()}
		}
		if errors.Is(err, store.ErrOutcomeUnknown) {
			return haapi.WriteResult{}, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: "outcome_unknown",
				Message: "the entry may or may not have been committed; repeat it with the same operation ID: " + err.Error()}
		}
		return haapi.WriteResult{}, applyError(err)
	}
	out := haapi.WriteResult{Index: res.Index, ClusterID: s.machine.View().ClusterID, Outcome: haapi.WriteApplied}
	switch {
	case res.Duplicate:
		out.Index, out.Outcome = res.OpIndex, haapi.WriteDuplicate
	case res.Unchanged:
		out.Outcome = haapi.WriteUnchanged
	}
	return out, nil
}
