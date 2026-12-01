package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// StreamHost is what the receiver of a forwarded console needs (step
// 8e-2b, D9 to D11): forward.Node.
type StreamHost interface {
	// Streams counts the streams and ends them.
	Streams() *forward.Streams
	// PeerHasKey reports whether the node is a usable peer now whose API
	// pin is pin.
	PeerHasKey(nodeID, pin string) bool
	// StreamUser reads a user from this node's copy.
	StreamUser(ctx context.Context, id string) (auth.User, error)
}

// liftDeadlines: the server's per-request deadlines do not apply to a
// stream.
func liftDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
}

// forwardConsole opens the console of a VM on the peer and relays it to
// the client (step 8e-2b, D2 to D7). The peer was found usable and its
// clock near enough.
func (h *handler) forwardConsole(rt route, w http.ResponseWriter, r *http.Request, p peerapi.Peer) {
	id := r.PathValue("id")
	who, _ := identityFrom(r.Context())
	token, kind, _ := sessionToken(r)
	st := h.fwd.Streams().Open()
	defer st.Done()
	far, res := h.fwd.OpenStream(r.Context(), p, forward.Request{
		URI: r.URL.RequestURI(), RequestID: httpkit.RequestID(r.Context()),
		SourceIP: sourceIPFrom(r.Context()), UserID: who.User.ID, Epoch: who.User.CredentialEpoch,
	})
	if far == nil {
		h.finishForward(rt, w, r, p, res)
		return
	}
	defer far.CloseNow()
	liftDeadlines(w)
	w.Header().Set(models.NodeHeader, p.NodeID)
	client, err := websocket.Accept(w, r, nil)
	if err != nil {
		h.log.Warn("console: the WebSocket handshake failed", "vm_id", id, "error", err)
		_ = far.Close(websocket.StatusNormalClosure, "")
		return
	}
	defer client.CloseNow()
	target := func(d map[string]any) map[string]any {
		d["target_node"], d["target_name"] = p.NodeID, p.Name
		return d
	}
	h.auditVMDetails(r, actionConsoleAttach, id, target(map[string]any{}), nil)
	start := time.Now()
	session := h.sessionCheck(r, id, token, kind)
	end := (&consoleRelay{
		near: client, far: far, nearName: "client", farName: "node",
		touch: h.touchSession(token, kind),
		check: func(ctx context.Context) *streamEnd {
			if e := session(ctx); e != nil {
				return e
			}
			if !h.fwd.PeerHasKey(p.NodeID, p.APIPin) {
				return endConnection()
			}
			return nil
		},
		nodeConn: far, readEnd: receiverEnd, cut: st.Ended(),
	}).run(r.Context(), h.consoleCheck)
	h.auditVMDetails(r, actionConsoleDetach, id, target(detachDetails(start, end)), nil)
}

// detachDetails are the details of a stream's detach.
func detachDetails(start time.Time, end *streamEnd) map[string]any {
	return map[string]any{
		"duration_seconds": int64(time.Since(start) / time.Second),
		"ended_by":         end.why,
		"close_code":       int(end.code),
	}
}

// auditConsoleNotOpened audits a console that could not be opened on the
// peer (D7): an attach failure with its error code.
func (h *handler) auditConsoleNotOpened(r *http.Request, p peerapi.Peer, res forward.Result) {
	d := map[string]any{"target_node": p.NodeID, "target_name": p.Name}
	e := res.Err
	if e == nil {
		// The receiver's handler's answer.
		var body models.ErrorResponse
		_ = json.Unmarshal(res.Body, &body)
		d["status"] = res.Status
		e = &models.Error{Code: body.Error.Code}
	} else if o, ok := e.Details["outcome"]; ok {
		d["outcome"] = o
	}
	h.auditVMDetails(r, actionConsoleAttach, r.PathValue("id"), d, e)
}

// receiveConsole serves a console to another node (D8 to D12): the
// receiver's checks, the permission and the quorum gate ran before it. It
// reads no cookie and no token.
func (h *handler) receiveConsole(w http.ResponseWriter, r *http.Request) {
	id, ok := vmID(w, r)
	if !ok {
		return
	}
	origin := originFrom(r.Context())
	who, _ := identityFrom(r.Context())
	dialer, ok := h.vms.(ConsoleDialer)
	if !ok || h.streams == nil || r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		httpkit.WriteError(w, r, http.StatusNotFound, httpkit.CodeNotFound, "no console is available")
		return
	}
	pin := nodekey.PinOfCertificate(r.TLS.PeerCertificates[0])
	st, ok := h.streams.Streams().Accept(origin)
	if !ok {
		h.writeAudit(r, audit.AccessEntry{ActorName: audit.System, Action: ActionForwardRefused, Outcome: audit.Denied,
			Details: map[string]any{"code": forward.CodeBusy, "method": http.MethodGet, "route": consoleRoute, "user_id": who.User.ID}})
		forward.WriteRefusal(w, r, forward.CodeBusy, "this node holds the most consoles it serves to other nodes")
		return
	}
	defer st.Done()
	agentConn, err := dialer.DialConsole(r.Context(), id)
	if err != nil {
		h.auditVM(r, actionConsoleAttach, id, nil, err)
		h.fail(w, r, err)
		return
	}
	defer agentConn.CloseNow()
	liftDeadlines(w)
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		h.log.Warn("console: another node's WebSocket handshake failed", "vm_id", id, "origin", origin, "error", err)
		return
	}
	defer conn.CloseNow()
	h.auditVM(r, actionConsoleAttach, id, nil, nil)
	start := time.Now()
	end := (&consoleRelay{
		near: conn, far: agentConn, nearName: "origin", farName: "agent",
		check: func(ctx context.Context) *streamEnd {
			if !h.streams.PeerHasKey(origin, pin) {
				return endConnection()
			}
			if e := h.checkStreamUser(ctx, who); e != nil {
				return e
			}
			return h.quorumCheck(r, id, who)
		},
		nodeConn: conn, readEnd: originEnd, cut: st.Ended(),
	}).run(r.Context(), h.consoleCheck)
	h.auditVMDetails(r, actionConsoleDetach, id, detachDetails(start, end), nil)
}

// checkStreamUser is D9's checks 2 and 3: the envelope's user in this
// node's copy, with the envelope's credential epoch (Check made sure it is
// the identity's), and a role that still allows the console.
func (h *handler) checkStreamUser(ctx context.Context, who auth.Identity) *streamEnd {
	u, err := h.streams.StreamUser(ctx, who.User.ID)
	switch {
	case errors.Is(err, models.ErrNotFound):
		return endSession()
	case err != nil:
		return &streamEnd{why: "user_copy", code: statusNoQuorum, reason: "the VM's node cannot read its copy of the users: the console is closed"}
	case u.Disabled || u.CredentialEpoch != who.User.CredentialEpoch || !u.Role.Allows(auth.PermVMConsole):
		return endSession()
	}
	return nil
}
