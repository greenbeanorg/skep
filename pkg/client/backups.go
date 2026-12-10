package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/greenbeanorg/skep/pkg/models"
)

// BackupGuest backs a guest up now into its node's backup directory and
// returns the task; kind is "vm" or "container".
func (c *Client) BackupGuest(ctx context.Context, kind, id string) (models.Task, error) {
	path := containerPath(id) + "/backups"
	if kind == "vm" {
		path = "/vms/" + url.PathEscape(id) + "/backups"
	}
	var out models.Task
	return out, c.do(ctx, http.MethodPost, path, nil, struct{}{}, &out)
}

// Backups lists the backup files the node's backup directory holds.
func (n Node) Backups(ctx context.Context) (models.BackupList, error) {
	var out models.BackupList
	return out, n.c.do(ctx, http.MethodGet, "/backups", n.query(nil), nil, &out)
}

// Restore restores a backup the node's directory holds.
func (n Node) Restore(ctx context.Context, req models.RestoreRequest) (models.RestoreStarted, error) {
	var out models.RestoreStarted
	return out, n.c.do(ctx, http.MethodPost, "/backups/restore", n.query(nil), req, &out)
}

// SetAsides lists the node's set-aside copies: a guest's datasets as they
// were before a restore over the original (ADR 0014 amendment 6).
func (n Node) SetAsides(ctx context.Context) (models.SetAsideList, error) {
	var out models.SetAsideList
	return out, n.c.do(ctx, http.MethodGet, "/ha/set-aside", n.query(nil), nil, &out)
}

// DiscardSetAside destroys one set-aside copy; guestID is the copy's guest,
// typed back. It returns the discard's task.
func (n Node) DiscardSetAside(ctx context.Context, id, guestID string) (models.Task, error) {
	var out models.Task
	return out, n.c.do(ctx, http.MethodPost, "/ha/set-aside/"+url.PathEscape(id)+"/discard", n.query(nil),
		models.SetAsideDiscardRequest{GuestID: guestID}, &out)
}
