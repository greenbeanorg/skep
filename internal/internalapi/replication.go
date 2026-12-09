package internalapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// ReplicationBackend is replication's agent half (*replication.Service).
type ReplicationBackend interface {
	Replicate(ctx context.Context, who replication.Caller, req models.ReplicateRequest) (tasks.Task, error)
	Discard(ctx context.Context, who replication.Caller, guestID string) (tasks.Task, error)
	Replicas(ctx context.Context) (models.ReplicaList, error)
	Replica(ctx context.Context, guestID string) (models.Replica, error)
	AttachSend(taskID string) (func(replication.Conn), error)
	Check(ctx context.Context, req models.ReplicationGuest) (models.ReplicationCheck, error)
	Status(ctx context.Context, req models.ReplicateRequest) (models.ReplicationStatus, error)
	Clear(ctx context.Context, who replication.Caller, req models.ReplicationGuest) (tasks.Task, error)
	Receive(ctx context.Context, conn replication.Conn, who replication.Caller, guestID string)
}

func isReplicationStream(r *http.Request) bool {
	p := r.URL.Path
	return (strings.HasPrefix(p, agentproto.Prefix+"/replications/") && strings.HasSuffix(p, "/send")) ||
		(strings.HasPrefix(p, agentproto.Prefix+"/replicas/") && strings.HasSuffix(p, "/receive"))
}

func (h *handler) registerReplication(add func(string, http.HandlerFunc)) {
	add("/replications", h.replicationCreate)
	add("/replications/check", h.replicationCheck)
	add("/replications/clear", h.replicationClear)
	add("/replications/status", h.replicationStatus)
	add("/replications/{task_id}/send", h.replicationSend)
	add("/replicas", h.replicasList)
	add("/replicas/{id}", h.replica)
	add("/replicas/{id}/receive", h.replicaReceive)
}

func replicationCaller(r *http.Request) replication.Caller {
	sub := submission(r)
	return replication.Caller{Actor: sub.Actor, PeerUID: sub.PeerUID, RequestID: sub.RequestID, OriginNode: sub.OriginNode, Envelope: sub.Envelope}
}

func (h *handler) replicationCreate(w http.ResponseWriter, r *http.Request) {
	var req models.ReplicateRequest
	if !decode(w, r, &req) {
		return
	}
	t, err := h.repl.Replicate(r.Context(), replicationCaller(r), req)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusAccepted, t.Public())
}

// replicationCheck answers whether a guest can be replicated (step 9a-2b,
// D16), changing nothing.
func (h *handler) replicationCheck(w http.ResponseWriter, r *http.Request) {
	var req models.ReplicationGuest
	if !decode(w, r, &req) {
		return
	}
	res, err := h.repl.Check(r.Context(), req)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, res)
}

// replicationStatus is the status read of a guest (step 9a-2c, D1),
// changing nothing.
func (h *handler) replicationStatus(w http.ResponseWriter, r *http.Request) {
	var req models.ReplicateRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := h.repl.Status(r.Context(), req)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, res)
}

// replicationClear submits guest.replication.clear (step 9a-2b, D15).
func (h *handler) replicationClear(w http.ResponseWriter, r *http.Request) {
	var req models.ReplicationGuest
	if !decode(w, r, &req) {
		return
	}
	t, err := h.repl.Clear(r.Context(), replicationCaller(r), req)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusAccepted, t.Public())
}

func (h *handler) replicasList(w http.ResponseWriter, r *http.Request) {
	list, err := h.repl.Replicas(r.Context())
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, list)
}

func (h *handler) replica(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if r.Method == http.MethodDelete {
		t, err := h.repl.Discard(r.Context(), replicationCaller(r), id)
		if err != nil {
			httpkit.Fail(h.log, w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusAccepted, t.Public())
		return
	}
	rep, err := h.repl.Replica(r.Context(), id)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, rep)
}

func (h *handler) replicationSend(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("task_id")
	if !idRE.MatchString(id) {
		httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "invalid task ID")
		return
	}
	attach, err := h.repl.AttachSend(id)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	conn, ok := acceptStream(w, r, h)
	if !ok {
		attach(nil)
		return
	}
	attach(conn)
}

func (h *handler) replicaReceive(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRE.MatchString(id) {
		httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "invalid guest ID")
		return
	}
	conn, ok := acceptStream(w, r, h)
	if !ok {
		return
	}
	h.repl.Receive(r.Context(), conn, replicationCaller(r), id)
}

// acceptStream takes the WebSocket of a stream route; the server's
// per-request deadlines do not apply to it.
func acceptStream(w http.ResponseWriter, r *http.Request, h *handler) (replication.Conn, bool) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		h.log.Warn("replication: the WebSocket handshake failed", "path", r.URL.Path, "error", err)
		return nil, false
	}
	return NewStreamConn(c), true
}

// StreamConn is a replication.Conn over a WebSocket.
type StreamConn struct{ c *websocket.Conn }

// NewStreamConn wraps a WebSocket for a replication stream; its read
// limit is the larger of the two message kinds.
func NewStreamConn(c *websocket.Conn) *StreamConn {
	c.SetReadLimit(replication.MaxTextMessage)
	return &StreamConn{c: c}
}

// Read implements replication.Conn.
func (s *StreamConn) Read(ctx context.Context) (bool, []byte, error) {
	typ, data, err := s.c.Read(ctx)
	if err != nil {
		return false, nil, err
	}
	if typ == websocket.MessageBinary && len(data) > replication.ChunkSize {
		return false, nil, errors.New("replication: a binary message larger than a chunk")
	}
	return typ == websocket.MessageBinary, data, nil
}

// Write implements replication.Conn.
func (s *StreamConn) Write(ctx context.Context, binary bool, data []byte) error {
	typ := websocket.MessageText
	if binary {
		typ = websocket.MessageBinary
	}
	return s.c.Write(ctx, typ, data)
}

// Close implements replication.Conn.
func (s *StreamConn) Close(ok bool) {
	if ok {
		_ = s.c.Close(websocket.StatusNormalClosure, "")
		return
	}
	_ = s.c.CloseNow()
}
