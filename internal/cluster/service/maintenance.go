package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/memberapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
	"github.com/greenbeanorg/skep/internal/cluster/store"
	"github.com/greenbeanorg/skep/internal/ids"
)

// forwardMaintenance is the body of a passed maintenance request (step
// 8f-2, D8). The node it names is the body's by design: it is an
// administrator's request, not the calling node's own.
type forwardMaintenance struct {
	Name      string `json:"name"`
	On        *bool  `json:"on"`
	Actor     string `json:"actor"`
	RequestID string `json:"request_id"`
	OpID      string `json:"op_id"`
}

// checkMaintenance checks a maintenance request: every field is required.
func checkMaintenance(r forwardMaintenance) error {
	if r.On == nil || !clusterstate.ValidName(r.Name) || !memberapi.ValidUserActor(r.Actor) ||
		!memberapi.ValidRequestID(r.RequestID) || !clusterstate.ValidNodeID(r.OpID) {
		return &localapi.OpError{HTTPStatus: http.StatusBadRequest, Code: raftnet.CodeInvalidRequest,
			Message: "maintenance needs a node name, on (true or false), the user (actor \"user:NAME\") and a request ID; nothing was written"}
	}
	return nil
}

// Maintenance implements localapi.Backend (step 8f-2, D7): a member's
// maintenance set or cleared. The leader handles it itself; a member
// passes it on. Each call makes its own operation ID.
func (s *Service) Maintenance(ctx context.Context, in memberapi.MaintenanceRequest) (memberapi.MaintenanceResult, error) {
	var none memberapi.MaintenanceResult
	if s.isRemoved() {
		e := *s.removedError()
		e.HTTPStatus = http.StatusServiceUnavailable
		return none, &e
	}
	if s.joinState() != nil {
		return none, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: "joining",
			Message: "this node is joining a cluster; it changes nothing in the cluster until it is a member; nothing was written"}
	}
	op, err := ids.NewUUID()
	if err != nil {
		return none, err
	}
	req := forwardMaintenance{Name: in.Name, On: in.On, Actor: in.Actor, RequestID: in.RequestID, OpID: op}
	if err := checkMaintenance(req); err != nil {
		return none, err
	}
	if s.getStore().IsLeader() {
		if hint, ok := s.notLeader(); ok {
			return none, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: hint.Code, Message: hint.Message}
		}
		return s.maintenanceAsLeader(ctx, req, s.cfg.NodeID)
	}
	var res memberapi.MaintenanceResult
	err = s.toLeader(ctx, raftnet.OpMaintenance, req, &res)
	var oe *localapi.OpError
	if errors.As(err, &oe) {
		if st, ok := maintenanceStatus[oe.Code]; ok {
			oe.HTTPStatus = st
		}
	}
	return res, err
}

// handleMaintenance is the leader's side of a passed request (D8): decode
// strictly, then the term's barrier before anything is computed.
func (s *Service) handleMaintenance(ctx context.Context, from raftnet.Peer, body json.RawMessage) (any, error) {
	var req forwardMaintenance
	if err := strictJSON(body, &req); err != nil {
		return nil, &raftnet.PeerError{Code: raftnet.CodeInvalidRequest, Message: "the maintenance request is not valid"}
	}
	if hint, ok := s.notLeader(); ok {
		return nil, hint
	}
	if err := checkMaintenance(req); err != nil {
		return nil, toPeerError(err)
	}
	res, err := s.maintenanceAsLeader(ctx, req, from.NodeID)
	return res, toPeerError(err)
}

// maintenanceStatus is the HTTP status of a member.maintenance refusal
// code.
var maintenanceStatus = map[string]int{
	clusterstate.CodeNotFound: http.StatusNotFound,
	clusterstate.CodeInvalid:  http.StatusConflict,
}

// maintenanceAsLeader finds the member, asks every other member whether
// its build applies the entry (the guard), and writes it.
func (s *Service) maintenanceAsLeader(ctx context.Context, req forwardMaintenance, origin string) (memberapi.MaintenanceResult, error) {
	var none memberapi.MaintenanceResult
	var mem clusterstate.Member
	for _, m := range s.machine.View().Members {
		if m.Name == req.Name {
			mem = m
		}
	}
	if mem.ID == "" {
		return none, &localapi.OpError{HTTPStatus: http.StatusNotFound, Code: clusterstate.CodeNotFound, Message: "no member named " + req.Name}
	}
	if who := s.supportsGuard(ctx, clusterstate.TypeMemberMaintenance, 1); who != "" {
		return none, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: raftnet.CodeUnavailable,
			Message: "not every member can apply member.maintenance: " + who + "; nothing was written"}
	}
	opID := "maintenance:" + mem.ID + ":" + req.OpID
	e, err := clusterstate.NewEntry(clusterstate.TypeMemberMaintenance, opID, req.Actor, origin,
		clusterstate.MemberMaintenance{NodeID: mem.ID, On: *req.On, At: s.now().Unix()})
	if err != nil {
		return none, &localapi.OpError{HTTPStatus: http.StatusBadRequest, Code: raftnet.CodeInvalidRequest, Message: err.Error()}
	}
	e.RequestID = req.RequestID
	res, err := s.getStore().Apply(e)
	if err != nil {
		if code := clusterstate.RefusalCode(err); code != "" && errors.Is(err, clusterstate.ErrRefused) {
			return none, &localapi.OpError{HTTPStatus: maintenanceStatus[code], Code: code, Message: err.Error()}
		}
		if errors.Is(err, store.ErrOutcomeUnknown) {
			return none, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: "outcome_unknown",
				Message: "the entry may or may not have been committed; see the cluster's members: " + err.Error()}
		}
		return none, applyError(err)
	}
	out := memberapi.MaintenanceResult{NodeID: mem.ID, Name: mem.Name, On: *req.On, Index: res.Index,
		ClusterID: s.machine.View().ClusterID, OpID: opID, Outcome: memberapi.MaintenanceApplied}
	switch {
	case res.Duplicate:
		out.Index, out.Outcome = res.OpIndex, memberapi.MaintenanceDuplicate
	case res.Unchanged:
		out.Outcome = memberapi.MaintenanceUnchanged
	}
	return out, nil
}
