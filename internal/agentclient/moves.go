package agentclient

import (
	"context"
	"net/http"
	"net/url"

	"github.com/greenbeanorg/skep/pkg/models"
)

// Paths of a move's four agent tasks (ADR 0014 amendment 9, D11).
var movePaths = map[string]string{
	models.TaskGuestLeave:       "/moves/leave",
	models.TaskGuestLeaveCancel: "/moves/leave-cancel",
	models.TaskGuestActivate:    "/moves/activate",
	models.TaskGuestToReplica:   "/moves/to-replica",
}

// SubmitMove submits one of a move's four tasks.
func (c *Client) SubmitMove(ctx context.Context, typ string, req models.GuestMoveRequest) (models.Task, error) {
	var t models.Task
	path, ok := movePaths[typ]
	if !ok {
		return t, models.Invalid("not a move task: " + typ)
	}
	err := c.do(ctx, http.MethodPost, path, nil, req, &t)
	return t, err
}

// CheckMove is a move's check on the old owner (D12), a read.
func (c *Client) CheckMove(ctx context.Context, req models.GuestMoveRequest) (models.MoveCheck, error) {
	var r models.MoveCheck
	err := c.do(ctx, http.MethodPost, "/moves/check", nil, req, &r)
	return r, err
}

// CheckActivation is the activation's check on the new owner (D17), a
// read; base may be empty.
func (c *Client) CheckActivation(ctx context.Context, guestID, base string) (models.MoveCheck, error) {
	var r models.MoveCheck
	body := map[string]string{}
	if base != "" {
		body["base"] = base
	}
	err := c.do(ctx, http.MethodPost, "/replicas/"+url.PathEscape(guestID)+"/activation-check", nil, body, &r)
	return r, err
}

// MoveRows lists the agent's move rows.
func (c *Client) MoveRows(ctx context.Context) ([]models.GuestMoveRow, error) {
	var r struct {
		Items []models.GuestMoveRow `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, "/moves", nil, nil, &r)
	return r.Items, err
}
