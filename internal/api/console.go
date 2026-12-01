package api

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// ConsoleDialer opens a VM's serial console on the agent, for the caller
// in ctx. The agent client implements it.
type ConsoleDialer interface {
	DialConsole(ctx context.Context, vmID string) (*websocket.Conn, error)
}

// Console timing (ADR 0009 decision 8b).
const (
	// DefaultConsoleSessionCheck is how often an open console re-checks
	// the session: a console never outlives it by more than this.
	DefaultConsoleSessionCheck = time.Minute
	// consoleActivityInterval is how often typing counts as use of the
	// session, the same throttle every request has.
	consoleActivityInterval = time.Minute
	consoleWriteTimeout     = 10 * time.Second
	maxConsoleMessage       = 64 << 10
	// statusSessionEnded is the close code a client sees when the session
	// behind its console has ended, expired, or been revoked.
	statusSessionEnded websocket.StatusCode = 4001
	// statusNoQuorum is the close code a client sees when the quorum gate
	// would now refuse to open the console: the node has no quorum, or
	// the session is degraded (F5 of the 8d-1 review).
	statusNoQuorum websocket.StatusCode = 4002
	// statusNodeConnection is the close code of a forwarded console when
	// the connection between the nodes ended (step 8e-2b, D6).
	statusNodeConnection websocket.StatusCode = 4003
	// consolePath is the console's path in the route table, consoleRoute
	// the route as the access audit names it.
	consolePath  = "/vms/{id}/console/serial"
	consoleRoute = Prefix + consolePath
)

// Audit actions of the console.
const (
	actionConsoleAttach = "vm.console.attach"
	actionConsoleDetach = "vm.console.detach"
)

// vmConsole relays a VM's serial console between the browser (or any
// WebSocket client) and the agent. The route's permission, the session,
// and the origin were checked before it runs. On the node listener it
// serves another node's console in its forwarded form.
func (h *handler) vmConsole(w http.ResponseWriter, r *http.Request) {
	if originFrom(r.Context()) != "" {
		h.receiveConsole(w, r)
		return
	}
	id, ok := vmID(w, r)
	if !ok {
		return
	}
	dialer, ok := h.vms.(ConsoleDialer)
	if !ok {
		httpkit.WriteError(w, r, http.StatusNotFound, httpkit.CodeNotFound, "no console is available")
		return
	}
	token, kind, _ := sessionToken(r)

	// The agent answers first, so a refusal (not running, busy) is an
	// ordinary error response, not a WebSocket that closes at once.
	agentConn, err := dialer.DialConsole(r.Context(), id)
	if err != nil {
		h.auditVM(r, actionConsoleAttach, id, nil, err)
		h.fail(w, r, err)
		return
	}
	defer agentConn.CloseNow()

	// The server's per-request deadlines do not apply to a stream.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	client, err := websocket.Accept(w, r, nil)
	if err != nil {
		h.log.Warn("console: the WebSocket handshake failed", "vm_id", id, "error", err)
		return
	}
	defer client.CloseNow()
	h.auditVM(r, actionConsoleAttach, id, nil, nil)
	start := time.Now()

	end := (&consoleRelay{
		near: client, far: agentConn, nearName: "client", farName: "agent",
		touch: h.touchSession(token, kind),
		check: h.sessionCheck(r, id, token, kind),
	}).run(r.Context(), h.consoleCheck)

	who, _ := identityFrom(r.Context())
	h.writeAudit(r, audit.AccessEntry{
		ActorID: who.User.ID, ActorName: who.User.Username, Action: actionConsoleDetach,
		ResourceType: models.VMResource, ResourceID: id, Outcome: audit.Success,
		Details: map[string]any{
			"duration_seconds": int64(time.Since(start) / time.Second),
			"ended_by":         end.why,
		},
	})
}

// touchSession counts typing as use of the session; false when the session
// has ended.
func (h *handler) touchSession(token string, kind auth.SessionKind) func(context.Context) bool {
	return func(ctx context.Context) bool {
		_, err := h.auth.Authenticate(ctx, token, kind)
		return err == nil
	}
}

// sessionCheck is the periodic check of a console whose client's session
// is on this node: the session, then the quorum gate's rule as if the
// console were opened now.
func (h *handler) sessionCheck(r *http.Request, id, token string, kind auth.SessionKind) func(context.Context) *streamEnd {
	return func(ctx context.Context) *streamEnd {
		// The session is checked without counting as use: an open
		// console on an unattended screen idles out like any page.
		cur, err := h.auth.AuthenticateBackground(ctx, token, kind)
		if err != nil {
			return endSession()
		}
		// The gate's own rule, as if the console were opened now: a
		// password changed elsewhere cannot reach a node cut off.
		return h.quorumCheck(r, id, cur)
	}
}

// quorumCheck ends a console the quorum gate would refuse to open now, and
// audits it as the gate does.
func (h *handler) quorumCheck(r *http.Request, id string, cur auth.Identity) *streamEnd {
	why := h.quorumRefusal(needsQuorum, cur, true)
	if why == "" {
		return nil
	}
	reason := "this node has no quorum: the console is closed"
	if why == "degraded_session" {
		reason = "this session is degraded (opened without quorum): log in again"
	}
	who, _ := identityFrom(r.Context())
	h.writeAudit(r, audit.AccessEntry{ActorID: who.User.ID, ActorName: who.User.Username, Action: ActionNoQuorum, Outcome: audit.Failure,
		ResourceType: models.VMResource, ResourceID: id,
		Details: map[string]any{"method": http.MethodGet, "route": consoleRoute, "reason": why, "outcome": auth.OutcomeNotWritten}})
	return &streamEnd{why: "no_quorum", code: statusNoQuorum, reason: reason}
}
