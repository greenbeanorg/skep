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
