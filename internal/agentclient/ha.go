package agentclient

import (
	"context"
	"net/http"

	"github.com/greenbeanorg/skep/pkg/models"
)

// HAGuests reads the agent's HA flags and findings (ADR 0014 amendment 13).
func (c *Client) HAGuests(ctx context.Context) (models.AgentHA, error) {
	var a models.AgentHA
	err := c.do(ctx, http.MethodGet, "/ha/guests", nil, nil, &a)
	return a, err
}

// SetHA submits guest.ha.set. There is no call for guest.ha.clear: only
// root on the host may use it.
func (c *Client) SetHA(ctx context.Context, req models.HATask) (models.Task, error) {
	var t models.Task
	err := c.do(ctx, http.MethodPost, "/ha/guests", nil, req, &t)
	return t, err
}
