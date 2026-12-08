package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/greenbeanorg/skep/pkg/models"
)

// guestReplicationPath is a guest's replication route; kind is "vm" or
// "container".
func guestReplicationPath(kind, id string) string {
	if kind == "vm" {
		return "/vms/" + url.PathEscape(id) + "/replication"
	}
	return containerPath(id) + "/replication"
}

// Replication returns a guest's replication to another node: the setting,
// the target's replica and a copy in progress.
func (c *Client) Replication(ctx context.Context, kind, id string) (models.ReplicationView, error) {
	var out models.ReplicationView
	return out, c.do(ctx, http.MethodGet, guestReplicationPath(kind, id), nil, nil, &out)
}

// SetReplication sets a guest's replication target and interval, or turns
// replication off with a nil target.
func (c *Client) SetReplication(ctx context.Context, kind, id string, req models.ReplicationSetRequest) (models.ReplicationSetResult, error) {
	var out models.ReplicationSetResult
	return out, c.do(ctx, http.MethodPut, guestReplicationPath(kind, id), nil, req, &out)
}

// RunReplication copies a guest to its replication target now and returns
// the task.
func (c *Client) RunReplication(ctx context.Context, kind, id string) (models.Task, error) {
	var out models.Task
	return out, c.do(ctx, http.MethodPost, guestReplicationPath(kind, id)+"/run", nil, nil, &out)
}
