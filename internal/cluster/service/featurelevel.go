package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/memberapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
	"github.com/greenbeanorg/skep/internal/cluster/store"
	"github.com/greenbeanorg/skep/internal/ids"
)

// featuresTimeout bounds each features call (step 8g-1, D8).
const featuresTimeout = 5 * time.Second

// FeaturesAnswer is the answer of the features peer operation (step 8g-1,
// D7): this build's highest feature level. The request has no body.
type FeaturesAnswer struct {
	MaxFeatureLevel int `json:"max_feature_level"`
}

// handleFeatures answers this build's highest feature level.
func (s *Service) handleFeatures(body json.RawMessage) (any, error) {
	var req struct{}
	if err := strictJSON(body, &req); err != nil {
		return nil, &raftnet.PeerError{Code: raftnet.CodeInvalidRequest, Message: "the features request has no body"}
	}
	s.mu.Lock()
	hook := s.featuresAnswer
	s.mu.Unlock()
	if hook != nil {
		max, forbidden := hook()
		if forbidden {
			return nil, &raftnet.PeerError{Code: raftnet.CodeForbidden, Message: `the operation "features" is not open to a member key`}
		}
		return FeaturesAnswer{MaxFeatureLevel: max}, nil
	}
	return FeaturesAnswer{MaxFeatureLevel: s.machine.MaxFeatureLevel()}, nil
}

// mayWrite is D4's check on a leader path before it builds its entry: nil
// when the cluster's feature level allows the type and version (MayWrite),
// otherwise the refusal (409, code invalid), nothing written.
func (s *Service) mayWrite(typ string, version int) error {
	if err := s.machine.WriteRefusal(typ, version); err != nil {
		return &localapi.OpError{HTTPStatus: http.StatusConflict, Code: clusterstate.CodeInvalid, Message: err.Error() + "; nothing was written"}
	}
	return nil
}

// memberFeatures asks every member entry, whatever its state, the features
// operation, in parallel, featuresTimeout each; this node answers without
// a call. The members are in ID order; a build before step 8g-1 answers
// forbidden, which reads "does not know feature levels".
func (s *Service) memberFeatures(ctx context.Context) []memberapi.MemberFeatures {
	members := s.machine.View().Members
	out := make([]memberapi.MemberFeatures, len(members))
	var wg sync.WaitGroup
	for i, m := range members {
		out[i] = memberapi.MemberFeatures{NodeID: m.ID, Name: m.Name}
		if m.ID == s.cfg.NodeID {
			out[i].MaxFeatureLevel = s.machine.MaxFeatureLevel()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, featuresTimeout)
			defer cancel()
			var a FeaturesAnswer
			err := s.callMember(cctx, m, raftnet.OpFeatures, struct{}{}, &a)
			var pe *raftnet.PeerError
			switch {
			case err == nil:
				out[i].MaxFeatureLevel = a.MaxFeatureLevel
			case errors.As(err, &pe) && pe.Code == raftnet.CodeForbidden:
				out[i].Note = "does not know feature levels: upgrade it"
			default:
				out[i].Note = "did not answer: " + err.Error()
			}
		}()
	}
	wg.Wait()
	return out
}

// lacking returns "" when every member's build supports level n, or the
// first member (by ID) that does not, with why (D8).
func lacking(members []memberapi.MemberFeatures, n int) string {
	for _, m := range members {
		if m.MaxFeatureLevel >= n {
			continue
		}
		why := m.Note
		if why == "" {
			why = fmt.Sprintf("its build supports up to %d", m.MaxFeatureLevel)
		}
		return m.Name + " (" + m.NodeID + "): " + why
	}
	return ""
}

// Features implements localapi.Backend (step 8g-1, D10, D15): the cluster's
// level, this build's highest, every member's asked live, and what a raise
// to this build's highest level would answer now.
func (s *Service) Features(ctx context.Context) (memberapi.FeaturesAnswer, error) {
	level, max := s.machine.View().FeatureLevel, s.machine.MaxFeatureLevel()
	members := s.memberFeatures(ctx)
	a := memberapi.FeaturesAnswer{FeatureLevel: level, MaxFeatureLevel: max, Members: members}
	switch who := lacking(members, max); {
	case max <= level:
		a.RaiseToMax = fmt.Sprintf("unchanged: the cluster is at level %d already", level)
	case who != "":
		a.RaiseToMax = "refused: " + who
	default:
		a.RaiseToMax = fmt.Sprintf("accepted: every member supports level %d", max)
	}
	return a, nil
}

// forwardFeatureLevel is the body of a passed raise (D9). The actor and the
// request ID are the body's; the origin is the calling key's node.
type forwardFeatureLevel struct {
	Level     int    `json:"level"`
	Actor     string `json:"actor"`
	RequestID string `json:"request_id"`
	OpID      string `json:"op_id"`
}

// featureLevelOpRE is a raise's operation ID: featurelevel:<N>:<uuid>.
var featureLevelOpRE = regexp.MustCompile(`^featurelevel:([1-9][0-9]{0,8}):([0-9a-f-]{36})$`)

// checkFeatureLevel checks a raise: a level of at least 1, root without a
// request ID or a user with one, and an operation ID for that level.
func checkFeatureLevel(r forwardFeatureLevel) error {
	actorOK := (r.Actor == "root" && r.RequestID == "") || (memberapi.ValidUserActor(r.Actor) && memberapi.ValidRequestID(r.RequestID))
	m := featureLevelOpRE.FindStringSubmatch(r.OpID)
	if r.Level < 1 || !actorOK || m == nil || m[1] != strconv.Itoa(r.Level) || !clusterstate.ValidNodeID(m[2]) {
		return &localapi.OpError{HTTPStatus: http.StatusBadRequest, Code: raftnet.CodeInvalidRequest,
			Message: "a feature level raise needs a level of at least 1 and its caller (root, or the user and a request ID); nothing was written"}
	}
	return nil
}

// RaiseFeatureLevel implements localapi.Backend (step 8g-1, D8, D9): the
// leader handles it itself; a member passes it on. Each call makes its own
// operation ID.
func (s *Service) RaiseFeatureLevel(ctx context.Context, level int, actor, requestID string) (memberapi.FeatureLevelResult, error) {
	var none memberapi.FeatureLevelResult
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
	req := forwardFeatureLevel{Level: level, Actor: actor, RequestID: requestID, OpID: "featurelevel:" + strconv.Itoa(level) + ":" + op}
	if err := checkFeatureLevel(req); err != nil {
		return none, err
	}
	if s.getStore().IsLeader() {
		if hint, ok := s.notLeader(); ok {
			return none, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: hint.Code, Message: hint.Message}
		}
		return s.raiseAsLeader(ctx, req, s.cfg.NodeID)
	}
	var res memberapi.FeatureLevelResult
	err = s.toLeader(ctx, raftnet.OpFeatureLevel, req, &res)
	// A refusal is 409 on the leader and through a follower alike
	// (toLeader reads code invalid as a user write's 400).
	var oe *localapi.OpError
	if errors.As(err, &oe) && oe.Code == clusterstate.CodeInvalid {
		oe.HTTPStatus = http.StatusConflict
	}
	return res, err
}

// handleFeatureLevel is the leader's side of a passed raise: decode
// strictly, then the term's barrier before anything is computed.
func (s *Service) handleFeatureLevel(ctx context.Context, from raftnet.Peer, body json.RawMessage) (any, error) {
	var req forwardFeatureLevel
	if err := strictJSON(body, &req); err != nil {
		return nil, &raftnet.PeerError{Code: raftnet.CodeInvalidRequest, Message: "the feature-level request is not valid"}
	}
	if hint, ok := s.notLeader(); ok {
		return nil, hint
	}
	if err := checkFeatureLevel(req); err != nil {
		return nil, toPeerError(err)
	}
	res, err := s.raiseAsLeader(ctx, req, from.NodeID)
	return res, toPeerError(err)
}

// raiseAsLeader is D8: nothing is written for the current or a lower
// level, or one above this build's highest, or while a member's build does
// not support it (asked now); otherwise the entry is written.
func (s *Service) raiseAsLeader(ctx context.Context, req forwardFeatureLevel, origin string) (memberapi.FeatureLevelResult, error) {
	var none memberapi.FeatureLevelResult
	view := s.machine.View()
	cur, max, n := view.FeatureLevel, s.machine.MaxFeatureLevel(), req.Level
	refused := func(msg string) error {
		return &localapi.OpError{HTTPStatus: http.StatusConflict, Code: clusterstate.CodeInvalid, Message: msg + "; nothing was written"}
	}
	switch {
	case n == cur:
		return memberapi.FeatureLevelResult{Before: cur, After: cur, ClusterID: view.ClusterID, Outcome: memberapi.FeatureLevelUnchanged}, nil
	case n < cur:
		return none, refused(fmt.Sprintf("feature levels only go up: this cluster is at level %d, not lowered to %d", cur, n))
	case n > max:
		return none, refused(fmt.Sprintf("the leader's build supports feature levels up to %d; the cluster cannot be raised to %d by it", max, n))
	}
	members := s.memberFeatures(ctx)
	if who := lacking(members, n); who != "" {
		return none, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: raftnet.CodeUnavailable,
			Message: fmt.Sprintf("not every member supports feature level %d: %s; nothing was written", n, who)}
	}
	e, err := clusterstate.NewEntry(clusterstate.TypeClusterFeatureLevel, req.OpID, req.Actor, origin,
		clusterstate.ClusterFeatureLevel{Level: n, At: s.now().Unix()})
	if err != nil {
		return none, &localapi.OpError{HTTPStatus: http.StatusBadRequest, Code: raftnet.CodeInvalidRequest, Message: err.Error()}
	}
	e.RequestID = req.RequestID
	res, err := s.getStore().Apply(e)
	if err != nil {
		if code := clusterstate.RefusalCode(err); code != "" && errors.Is(err, clusterstate.ErrRefused) {
			return none, &localapi.OpError{HTTPStatus: http.StatusConflict, Code: code, Message: err.Error()}
		}
		if errors.Is(err, store.ErrOutcomeUnknown) {
			return none, &localapi.OpError{HTTPStatus: http.StatusServiceUnavailable, Code: "outcome_unknown",
				Message: "the entry may or may not have been committed; see \"skep-cluster feature-level show\": " + err.Error()}
		}
		return none, applyError(err)
	}
	out := memberapi.FeatureLevelResult{Before: cur, After: s.machine.View().FeatureLevel, Index: res.Index, ClusterID: view.ClusterID,
		OpID: req.OpID, Outcome: memberapi.FeatureLevelApplied}
	switch {
	case res.Duplicate:
		out.Index, out.Outcome = res.OpIndex, memberapi.FeatureLevelDuplicate
	case res.Unchanged:
		out.Outcome = memberapi.FeatureLevelUnchanged
	}
	return out, nil
}
