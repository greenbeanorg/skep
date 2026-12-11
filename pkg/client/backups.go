package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/greenbeanorg/skep/pkg/models"
)

// BackupGuest backs a guest up now into its node's backup directory and
// returns the task; kind is "vm" or "container".
func (c *Client) BackupGuest(ctx context.Context, kind, id string) (models.BackupStarted, error) {
	path := containerPath(id) + "/backups"
	if kind == "vm" {
		path = "/vms/" + url.PathEscape(id) + "/backups"
	}
	var out models.BackupStarted
	return out, c.do(ctx, http.MethodPost, path, nil, struct{}{}, &out)
}

// guestBackupJobPath is a guest's backup-job route.
func guestBackupJobPath(kind, id string) string {
	if kind == "vm" {
		return "/vms/" + url.PathEscape(id) + "/backup-job"
	}
	return containerPath(id) + "/backup-job"
}

// BackupJob returns a guest's daily backup job and its schedule.
func (c *Client) BackupJob(ctx context.Context, kind, id string) (models.BackupJobView, error) {
	var out models.BackupJobView
	return out, c.do(ctx, http.MethodGet, guestBackupJobPath(kind, id), nil, nil, &out)
}

// SetBackupJob sets a guest's daily backup job, or turns it off.
func (c *Client) SetBackupJob(ctx context.Context, kind, id string, req models.BackupJobSetRequest) (models.BackupJobView, error) {
	var out models.BackupJobView
	return out, c.do(ctx, http.MethodPut, guestBackupJobPath(kind, id), nil, req, &out)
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
