package api

import (
	"context"
	"net/http"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Receiver is the node listener's checks of a forwarded request (D24–D26):
// forward.Receiver.
type Receiver interface {
	Check(r *http.Request) (*forward.Accepted, *forward.Refusal)
	// CheckNode is the node envelope's checks (step 9a-2b, D5).
	CheckNode(r *http.Request) (*forward.NodeAccepted, *forward.Refusal)
}

// ActionForwardRefused is the receiver's access audit action of a refusal
// made after the envelope's signature verified (D28).
const ActionForwardRefused = "forward.refused"

// originKey carries the origin node of a forwarded request in its context.
type originKey struct{}

// originFrom returns the origin node of a forwarded request, or "".
func originFrom(ctx context.Context) string {
	o, _ := ctx.Value(originKey{}).(string)
	return o
}

// NewNodeHandler returns the node listener's handler (D19): its own mux,
// with only the routes this build forwards, each behind the receiver's
// checks; every other path is refused with no_route. It serves no login,
// no session, no user, cluster or audit route and no web interface, reads
// no cookie and no bearer token, and never forwards.
func NewNodeHandler(opts Options, recv Receiver) http.Handler {
	h := newHandler(opts) // h.fwd stays nil: a forwarded request is served here or refused
	byPath := map[string][]route{}
	var paths []string
	for _, rt := range h.routes() {
		if !rt.fwd {
			continue
		}
		if _, seen := byPath[rt.path]; !seen {
			paths = append(paths, rt.path)
		}
		byPath[rt.path] = append(byPath[rt.path], rt)
	}
	mux := http.NewServeMux()
	for _, path := range paths {
		mux.Handle(Prefix+path, h.dispatchForwarded(byPath[path], recv))
	}
	if h.repl != nil {
		for _, nr := range h.nodeRoutes() {
			mux.Handle(nr.path, h.serveNode(nr, recv))
		}
	}
	mux.HandleFunc("/", noRoute)
	var root http.Handler = mux
	root = httpkit.WithRecovery(h.log, root)
	root = httpkit.WithAccessLog(h.log, root)
	root = httpkit.WithSecurityHeaders(root)
	root = httpkit.WithRequestID(root)
	return root
}

func noRoute(w http.ResponseWriter, r *http.Request) {
	forward.WriteRefusal(w, r, forward.CodeNoRoute, "this node does not serve "+r.Method+" "+r.URL.Path+" for another node")
}

// dispatchForwarded picks the route by method; a method this build does
// not forward on the path is no_route too.
func (h *handler) dispatchForwarded(routes []route, recv Receiver) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.Method
		if method == http.MethodHead {
			method = http.MethodGet
		}
		for _, rt := range routes {
			if rt.method == method {
				h.serveForwarded(rt, recv, w, r)
				return
			}
		}
		noRoute(w, r)
	})
}

// serveForwarded runs the receiver's checks, then the same code path as a
// local request: the route's permissions with this node's copy of the
// user and role, the quorum gate with this node's quorum, the handler
// (D24–D28).
func (h *handler) serveForwarded(rt route, recv Receiver, w http.ResponseWriter, r *http.Request) {
	// A user route takes the user envelope only (step 9a-2b, D5).
	if r.Header.Get(forward.NodeHeader) != "" {
		h.log.InfoContext(r.Context(), "node listener: a node envelope on a user route refused", "method", r.Method,
			"route", Prefix+rt.path, "remote", r.RemoteAddr)
		forward.WriteRefusal(w, r, forward.CodeBadEnvelope, "a user route takes the user envelope only, never a node envelope")
		return
	}
	acc, ref := recv.Check(r)
	if ref != nil {
		if ref.Verified {
			r = r.WithContext(context.WithValue(r.Context(), originKey{}, ref.Origin))
			d := map[string]any{"code": ref.Code, "method": rt.method, "route": Prefix + rt.path}
			if ref.UserID != "" {
				d["user_id"] = ref.UserID
			}
			h.writeAudit(r, audit.AccessEntry{ActorName: audit.System, Action: ActionForwardRefused, Outcome: audit.Denied, Details: d})
		} else {
			h.log.InfoContext(r.Context(), "node listener: forwarded request refused", "code", ref.Code,
				"method", r.Method, "route", Prefix+rt.path, "remote", r.RemoteAddr)
		}
		forward.WriteRefusal(w, r, ref.Code, ref.Message)
		return
	}
	p := acc.Envelope.Payload
	id := auth.Identity{User: acc.User, Session: auth.Session{UserID: acc.User.ID, Kind: auth.ForwardedSession, CredentialEpoch: acc.User.CredentialEpoch}}
	ctx := httpkit.WithRequestIDValue(r.Context(), p.RequestID)
	ctx = context.WithValue(ctx, sourceIPKey{}, p.SourceIP)
	ctx = context.WithValue(ctx, originKey{}, p.Origin)
	ctx = context.WithValue(ctx, identityKey{}, id)
	ctx = agentproto.WithCaller(ctx, agentproto.Caller{
		ActorID: id.User.ID, ActorName: id.User.Username, RequestID: p.RequestID, SourceIP: p.SourceIP,
		IdempotencyKey: p.IdempotencyKey, OriginNode: p.Origin, Envelope: acc.Envelope.Raw,
	})
	r = r.WithContext(ctx)
	if h.quorum != nil && !h.quorum() {
		w.Header().Set(QuorumHeader, "none")
	}
	for _, perm := range rt.permissions() {
		if !id.User.Role.Allows(perm) {
			h.deny(w, r, id, rt, perm)
			return
		}
	}
	if !h.quorumGate(w, r, rt) {
		return
	}
	rt.handler(w, r)
}

// ActionNodeRefused is the access-audit action of a node route's refusal
// by D7, and of a node envelope refused after its signature verified.
const ActionNodeRefused = "node.refused"

// nodeRoute is a node route (step 9a-2b, D6): a node asking on its own
// behalf, with the node envelope, on the node listener only.
type nodeRoute struct {
	method, path string
	handler      func(w http.ResponseWriter, r *http.Request, acc *forward.NodeAccepted, guestID string)
}

// nodeRoutes is the node routes' own table: only these three.
func (h *handler) nodeRoutes() []nodeRoute {
	return []nodeRoute{
		{http.MethodGet, forward.NodePrefix + "replicas/{guest_id}", h.nodeReplica},
		{http.MethodGet, forward.NodePrefix + "replicas/{guest_id}/receive", h.nodeReceive},
		{http.MethodPost, forward.NodePrefix + "replicas/{guest_id}/discard", h.nodeDiscard},
		{http.MethodPost, forward.NodePrefix + "replicas/{guest_id}/activation-check", h.nodeActivationCheck},
	}
}

// serveNode runs, in order: the node receiver's checks (D5), D7's
// permission from one fresh ha-read, this node's quorum gate, then the
// handler. A refusal changes nothing.
func (h *handler) serveNode(nr nodeRoute, recv Receiver) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != nr.method {
			noRoute(w, r)
			return
		}
		acc, ref := recv.CheckNode(r)
		if ref != nil {
			if ref.Verified {
				r = r.WithContext(context.WithValue(r.Context(), originKey{}, ref.Origin))
				h.writeAudit(r, audit.AccessEntry{ActorName: audit.System, Action: ActionNodeRefused, Outcome: audit.Denied,
					Details: map[string]any{"code": ref.Code, "method": nr.method, "route": nr.path, "origin": ref.Origin}})
			} else {
				h.log.InfoContext(r.Context(), "node listener: node request refused", "code", ref.Code,
					"method", r.Method, "route", nr.path, "remote", r.RemoteAddr)
			}
			forward.WriteRefusal(w, r, ref.Code, ref.Message)
			return
		}
		p := acc.Envelope.Payload
		ctx := httpkit.WithRequestIDValue(r.Context(), p.RequestID)
		ctx = context.WithValue(ctx, originKey{}, p.Origin)
		r = r.WithContext(ctx)
		guestID := r.PathValue("guest_id")
		if !nodeIDRE.MatchString(guestID) {
			httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "invalid guest ID")
			return
		}
		if reason, text := h.repl.Authorize(ctx, p.Origin, guestID); reason != "" {
			h.writeAudit(r, audit.AccessEntry{ActorName: audit.System, Action: ActionNodeRefused, Outcome: audit.Denied,
				ResourceType: "guest", ResourceID: guestID,
				Details: map[string]any{"reason": reason, "method": nr.method, "route": nr.path, "origin": p.Origin}})
			httpkit.WriteErrorDetails(w, r, http.StatusForbidden, auth.CodeForbidden, text, map[string]any{"reason": reason})
			return
		}
		if h.quorum != nil && !h.quorum() {
			e := auth.NoQuorum(auth.OutcomeNotWritten, "this node has no quorum; nothing was done")
			httpkit.WriteErrorDetails(w, r, http.StatusServiceUnavailable, e.Code, e.Message, e.Details)
			return
		}
		nr.handler(w, r, acc, guestID)
	})
}

// nodeReplica is GET /node/v1/replicas/{guest_id} (D6).
func (h *handler) nodeReplica(w http.ResponseWriter, r *http.Request, acc *forward.NodeAccepted, guestID string) {
	rep, err := h.repl.Replica(r.Context(), acc.Origin, acc.Envelope.Raw, guestID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, rep)
}

// nodeReceive is GET /node/v1/replicas/{guest_id}/receive (D6, D9).
func (h *handler) nodeReceive(w http.ResponseWriter, r *http.Request, acc *forward.NodeAccepted, guestID string) {
	h.repl.ServeReceive(w, r, acc.Origin, acc.Pin, acc.Envelope.Raw, guestID)
}

// ActionReplicaDiscard is the access-audit action of a discard asked by
// the guest's owner on POST /node/v1/replicas/{guest_id}/discard (review
// fix G1).
const ActionReplicaDiscard = "replication.replica_discard"

// actorReplication is Skep's own replication actor (haapi.ActorReplication).
const actorReplication = "skep:replication"

// nodeDiscard is POST /node/v1/replicas/{guest_id}/discard (review fix
// G1): the owner of the guest asks this node, its target, to discard its
// replica. 202 with the discard task, or 200 with state none when the
// agent holds no replica. The access audit names the origin and the guest.
func (h *handler) nodeDiscard(w http.ResponseWriter, r *http.Request, acc *forward.NodeAccepted, guestID string) {
	t, none, err := h.repl.Discard(r.Context(), acc.Origin, acc.Envelope.Raw, guestID)
	e := audit.AccessEntry{ActorName: actorReplication, Action: ActionReplicaDiscard, ResourceType: "replica", ResourceID: guestID,
		Outcome: audit.Success, Details: map[string]any{"origin": acc.Origin}}
	switch {
	case err != nil:
		e.Outcome, e.Details["error"] = audit.Failure, err.Error()
	case none:
		e.Details["state"] = "none"
	default:
		e.Details["task_id"] = t.ID
	}
	h.writeAudit(r, e)
	switch {
	case err != nil:
		h.fail(w, r, err)
	case none:
		httpkit.WriteJSON(w, r, http.StatusOK, models.ReplicaDiscard{GuestID: guestID, State: "none"})
	default:
		httpkit.WriteJSON(w, r, http.StatusAccepted, t)
	}
}
