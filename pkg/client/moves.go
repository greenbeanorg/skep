package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/greenbeanorg/skep/pkg/models"
)

// guestMovePath is a guest's move resource: kind is "vm" or "container".
func guestMovePath(kind, id string) string {
	if kind == "vm" {
		return "/vms/" + url.PathEscape(id) + "/move"
	}
	return containerPath(id) + "/move"
}

// Move starts a planned move of a guest to its replication target. The
// answer comes once the cluster state shows the guest moving; the move
// goes on after it.
func (c *Client) Move(ctx context.Context, kind, id string, req models.MoveRequest) (models.MoveStarted, error) {
	var out models.MoveStarted
	return out, c.do(ctx, http.MethodPost, guestMovePath(kind, id), nil, req, &out)
}

// MoveView returns a guest's move under way, its step, and its last move.
func (c *Client) MoveView(ctx context.Context, kind, id string) (models.MoveView, error) {
	var out models.MoveView
	return out, c.do(ctx, http.MethodGet, guestMovePath(kind, id), nil, nil, &out)
}

// AbortMove asks the guest's move moveID to abort.
func (c *Client) AbortMove(ctx context.Context, kind, id, moveID string) (models.MoveAbortStarted, error) {
	var out models.MoveAbortStarted
	return out, c.do(ctx, http.MethodPost, guestMovePath(kind, id)+"/abort", nil, models.MoveAbortRequest{MoveID: moveID}, &out)
}
