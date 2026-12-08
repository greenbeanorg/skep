package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Replication is replication between nodes (ADR 0014 amendment 3):
// replrelay.Service. Nil answers every replication route 404 and serves
// no node route.
type Replication interface {
	Get(ctx context.Context, kind, guestID string) (models.ReplicationView, error)
	Set(ctx context.Context, kind, guestID string, req models.ReplicationSetRequest) (models.ReplicationSetResult, error)
	Run(ctx context.Context, kind, guestID string) (models.Task, error)
	// The node routes' side (D6, D7, D9).
	Authorize(ctx context.Context, origin, guestID string) (reason, text string)
	Replica(ctx context.Context, origin, envelope, guestID string) (models.TargetReplica, error)
	ServeReceive(w http.ResponseWriter, r *http.Request, origin, pin, envelope, guestID string)
}

// Access-audit actions of the replication routes.
const (
	actionReplicationSet = "replication.set"
	actionReplicationRun = "replication.run"
)

// auditGuest audits a write to a guest of either kind.
func (h *handler) auditGuest(r *http.Request, kind, action, id string, task *models.Task, err error) {
	if err != nil || (task != nil && task.ID == "") {
		task = nil
	}
	if kind == "vm" {
		h.auditVM(r, action, id, task, err)
		return
	}
	h.auditContainer(r, action, id, task, err)
}

// replicationRoutes are D17's routes: guest scope, forwarded to the
// owner, none takes the node parameter.
func (h *handler) replicationRoutes() []route {
	return []route{
		{http.MethodGet, "/vms/{id}/replication", auth.PermVMRead, nil, h.getReplication("vm"), servedWithoutQuorum, scopeGuest, true},
		{http.MethodPut, "/vms/{id}/replication", auth.PermHAManage, nil, h.putReplication("vm"), needsQuorum, scopeGuest, true},
		{http.MethodPost, "/vms/{id}/replication/run", auth.PermHAManage, nil, h.runReplication("vm"), needsQuorum, scopeGuest, true},
		{http.MethodGet, "/containers/{id}/replication", auth.PermContainerRead, nil, h.getReplication("container"), servedWithoutQuorum, scopeGuest, true},
		{http.MethodPut, "/containers/{id}/replication", auth.PermHAManage, nil, h.putReplication("container"), needsQuorum, scopeGuest, true},
		{http.MethodPost, "/containers/{id}/replication/run", auth.PermHAManage, nil, h.runReplication("container"), needsQuorum, scopeGuest, true},
	}
}

// replicatedGuest checks the path's guest on this node: a valid ID, held
// by this node's agent, and a replication service.
func (h *handler) replicatedGuest(kind string, w http.ResponseWriter, r *http.Request) (string, bool) {
	var id string
	var ok bool
	var err error
	if kind == "vm" {
		if id, ok = vmID(w, r); ok {
			_, err = h.vms.VM(r.Context(), id)
		}
	} else {
		if id, ok = containerID(w, r); ok {
			_, err = h.containers.Container(r.Context(), id)
		}
	}
	if !ok {
		return "", false
	}
	if err == nil && h.repl == nil {
		err = models.ErrNotFound
	}
	if err != nil {
		h.fail(w, r, err)
		return "", false
	}
	return id, true
}

func (h *handler) getReplication(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.replicatedGuest(kind, w, r)
		if !ok {
			return
		}
		v, err := h.repl.Get(r.Context(), kind, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusOK, v)
	}
}

// parseReplicationSet reads PUT's body strictly: {"target": "<id or
// name>", "interval_s": N} with N from 60, or {"target": null} alone.
func parseReplicationSet(raw []byte) (models.ReplicationSetRequest, string) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return models.ReplicationSetRequest{}, "the body must be a JSON object"
	}
	t, ok := fields["target"]
	if !ok {
		return models.ReplicationSetRequest{}, "the body must name a target, or null to turn replication off"
	}
	for k := range fields {
		if k != "target" && k != "interval_s" {
			return models.ReplicationSetRequest{}, "unknown field " + k
		}
	}
	var req models.ReplicationSetRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, "target must be a string or null and interval_s a whole number"
	}
	switch {
	case bytes.Equal(bytes.TrimSpace(t), []byte("null")) && req.IntervalS != nil:
		return req, "turning replication off takes no interval"
	case req.Target != nil && *req.Target == "":
		return req, "the target must name a node"
	case req.IntervalS != nil && (*req.IntervalS < models.MinReplicationInterval || *req.IntervalS > models.MaxReplicationInterval):
		return req, "interval_s must be from 60 to 604800"
	}
	return req, ""
}

func (h *handler) putReplication(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.replicatedGuest(kind, w, r)
		if !ok {
			return
		}
		var raw json.RawMessage
		if !decodeBody(w, r, &raw) {
			return
		}
		req, problem := parseReplicationSet(raw)
		if problem != "" {
			httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, problem)
			return
		}
		res, err := h.repl.Set(r.Context(), kind, id, req)
		var task *models.Task
		if res.TaskID != "" {
			task = &models.Task{ID: res.TaskID}
		}
		h.auditGuest(r, kind, actionReplicationSet, id, task, err)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusOK, res)
	}
}

func (h *handler) runReplication(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.replicatedGuest(kind, w, r)
		if !ok {
			return
		}
		t, err := h.repl.Run(r.Context(), kind, id)
		h.auditGuest(r, kind, actionReplicationRun, id, &t, err)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusAccepted, t)
	}
}
