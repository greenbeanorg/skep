package agentclient

import (
	"context"
	"net/http"
	"net/url"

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

// SetAsides lists the agent's set-aside copies (ADR 0014 amendment 6).
func (c *Client) SetAsides(ctx context.Context) (models.SetAsideList, error) {
	var l models.SetAsideList
	err := c.do(ctx, http.MethodGet, "/set-aside", nil, nil, &l)
	return l, err
}

// DiscardSetAside submits guest.set_aside.discard of one copy.
func (c *Client) DiscardSetAside(ctx context.Context, id string, req models.SetAsideDiscardRequest) (models.Task, error) {
	var t models.Task
	err := c.do(ctx, http.MethodPost, "/set-aside/"+url.PathEscape(id)+"/discard", nil, req, &t)
	return t, err
}

// BackupStatus is the agent's status read of a guest (step 9a-3c, D9).
func (c *Client) BackupStatus(ctx context.Context, req models.BackupStatusRequest) (models.BackupStatus, error) {
	var st models.BackupStatus
	err := c.do(ctx, http.MethodPost, "/backups/status", nil, req, &st)
	return st, err
}
