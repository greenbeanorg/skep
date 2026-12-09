package api

import (
	"encoding/json"
	"net/http"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// replicaRoutes are the replicas a node holds (step 9a-2c, D15, D16):
// node scope, forwardable, so they take the node parameter.
func (h *handler) replicaRoutes() []route {
	return []route{
		{http.MethodGet, "/replicas", auth.PermSystemRead, nil, h.listReplicas, servedWithoutQuorum, scopeNode, true},
		{http.MethodDelete, "/replicas/{guest_id}", auth.PermHAManage, nil, h.discardReplica, needsQuorum, scopeNode, true},
	}
}

// listReplicas is GET /replicas.
func (h *handler) listReplicas(w http.ResponseWriter, r *http.Request) {
	if h.repl == nil {
		h.fail(w, r, models.ErrNotFound)
		return
	}
	names := map[string]string{}
	if h.guests != nil {
		if ans, err := h.guests.List(r.Context()); err == nil {
			for _, g := range ans.Guests {
				names[g.ID] = g.Name
			}
		}
	}
	list, err := h.repl.NodeReplicas(r.Context(), names)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, list)
}

// discardReplica is DELETE /replicas/{guest_id}: a left-over replica
// discarded on an administrator's explicit request (D16). The access
// audit names the replica as it was.
func (h *handler) discardReplica(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("guest_id")
	if !nodeIDRE.MatchString(id) {
		httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "invalid guest ID")
		return
	}
	if h.repl == nil {
		h.fail(w, r, models.ErrNotFound)
		return
	}
	t, rep, err := h.repl.DiscardLeftOver(r.Context(), id)
	who, _ := identityFrom(r.Context())
	d := map[string]any{"guest_id": id}
	if rep.GuestID != "" {
		d["name"], d["kind"], d["origin"], d["bytes"] = h.replicaName(r, rep), rep.Kind, rep.OriginNode, rep.Bytes
		if rep.Base != nil {
			d["base"] = rep.Base.Snapshot
		}
	}
	e := audit.AccessEntry{ActorID: who.User.ID, ActorName: who.User.Username, Action: ActionReplicaDiscard, ResourceType: "replica",
		ResourceID: id, Outcome: audit.Success, Details: d}
	if err != nil {
		e.Outcome, d["error"] = audit.Failure, err.Error()
	} else {
		d["task_id"] = t.ID
	}
	h.writeAudit(r, e)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusAccepted, t)
}

// replicaName is the guest's name: the inventory's, or the one in the
// replica's stored definition.
func (h *handler) replicaName(r *http.Request, rep models.Replica) string {
	if h.guests != nil {
		if ans, err := h.guests.List(r.Context()); err == nil {
			for _, g := range ans.Guests {
				if g.ID == rep.GuestID {
					return g.Name
				}
			}
		}
	}
	var d struct {
		VM        *struct{ Name string } `json:"vm"`
		Container *struct{ Name string } `json:"container"`
	}
	switch {
	case json.Unmarshal(rep.Definition, &d) != nil:
	case d.VM != nil:
		return d.VM.Name
	case d.Container != nil:
		return d.Container.Name
	}
	return ""
}
