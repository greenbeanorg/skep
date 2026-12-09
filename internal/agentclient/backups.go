package agentclient

import (
	"context"
	"net/http"

	"github.com/greenbeanorg/skep/pkg/models"
)

// Backups lists the backup files the agent's directory holds (ADR 0014
// amendment 5).
func (c *Client) Backups(ctx context.Context) (models.BackupList, error) {
	var l models.BackupList
	err := c.do(ctx, http.MethodGet, "/backups", nil, nil, &l)
	return l, err
}

// Backup submits guest.backup on the guest's owner.
func (c *Client) Backup(ctx context.Context, req models.BackupRequest) (models.Task, error) {
	var t models.Task
	err := c.do(ctx, http.MethodPost, "/backups", nil, req, &t)
	return t, err
}

// Restore submits guest.restore as a new guest.
func (c *Client) Restore(ctx context.Context, req models.AgentRestoreRequest) (models.RestoreStarted, error) {
	var r models.RestoreStarted
	err := c.do(ctx, http.MethodPost, "/backups/restore", nil, req, &r)
	return r, err
}
