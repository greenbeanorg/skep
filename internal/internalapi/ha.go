package internalapi

import (
	"net/http"

	"github.com/greenbeanorg/skep/internal/ha"
	"github.com/greenbeanorg/skep/internal/httpkit"
)

// HABackend is the agent's keeper of the node's lease (*ha.Keeper).
type HABackend interface {
	State() ha.State
}

func (h *handler) haState(w http.ResponseWriter, r *http.Request) {
	httpkit.WriteJSON(w, r, http.StatusOK, h.ha.State())
}
