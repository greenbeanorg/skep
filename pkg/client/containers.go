package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/greenbeanorg/skep/pkg/models"
)

// Containers returns one page of jails, ordered by name.
func (c *Client) Containers(ctx context.Context, opts models.ContainerListOptions) (models.ContainerList, error) {
	return c.Node("").Containers(ctx, opts)
}

// Containers returns one page of the node's jails, ordered by name.
func (n Node) Containers(ctx context.Context, opts models.ContainerListOptions) (models.ContainerList, error) {
	q := url.Values{}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	var out models.ContainerList
	return out, n.c.do(ctx, http.MethodGet, "/containers", n.query(q), nil, &out)
}

// CreateContainer creates a jail. The jail exists, not yet provisioned,
// when this returns; the task provisions it.
func (c *Client) CreateContainer(ctx context.Context, req models.ContainerCreate) (models.ContainerCreated, error) {
	return c.Node("").CreateContainer(ctx, req)
}

// CreateContainer creates a jail on the node. The jail exists, not yet
// provisioned, when this returns; the task, on that node, provisions it.
func (n Node) CreateContainer(ctx context.Context, req models.ContainerCreate) (models.ContainerCreated, error) {
	var out models.ContainerCreated
	return out, n.c.do(ctx, http.MethodPost, "/containers", n.query(nil), req, &out)
}

func containerPath(id string) string { return "/containers/" + url.PathEscape(id) }

// Container returns one jail.
func (c *Client) Container(ctx context.Context, id string) (models.Container, error) {
	var out models.Container
	return out, c.do(ctx, http.MethodGet, containerPath(id), nil, nil, &out)
}

// DeleteContainer deletes a stopped jail and its root dataset, and returns
// the task.
func (c *Client) DeleteContainer(ctx context.Context, id string) (models.Task, error) {
	var out models.Task
	return out, c.do(ctx, http.MethodDelete, containerPath(id), nil, nil, &out)
}

// ContainerAction starts, stops, or restarts a jail, and returns the task.
func (c *Client) ContainerAction(ctx context.Context, id string, act models.ContainerAction) (models.Task, error) {
	var out models.Task
	return out, c.do(ctx, http.MethodPost, containerPath(id)+"/actions", nil, act, &out)
}

// ContainerConsoleLog returns the end of a jail's console.log.
func (c *Client) ContainerConsoleLog(ctx context.Context, id string) (models.ContainerConsoleLog, error) {
	var out models.ContainerConsoleLog
	return out, c.do(ctx, http.MethodGet, containerPath(id)+"/console-log", nil, nil, &out)
}

func containerSnapshotsPath(id string) string { return containerPath(id) + "/snapshots" }

// ContainerSnapshots returns a jail's snapshots, oldest first.
func (c *Client) ContainerSnapshots(ctx context.Context, id string) (models.SnapshotList, error) {
	var out models.SnapshotList
	return out, c.do(ctx, http.MethodGet, containerSnapshotsPath(id), nil, nil, &out)
}

// CreateContainerSnapshot takes a snapshot of a jail. The snapshot exists,
// not yet provisioned, when this returns; the task takes it.
func (c *Client) CreateContainerSnapshot(ctx context.Context, id string, req models.SnapshotCreate) (models.SnapshotCreated, error) {
	var out models.SnapshotCreated
	return out, c.do(ctx, http.MethodPost, containerSnapshotsPath(id), nil, req, &out)
}

// RollbackContainerSnapshot rolls a stopped jail back to a snapshot and
// returns the task.
func (c *Client) RollbackContainerSnapshot(ctx context.Context, id, snapID string, req models.SnapshotRollback) (models.Task, error) {
	var out models.Task
	return out, c.do(ctx, http.MethodPost, containerSnapshotsPath(id)+"/"+url.PathEscape(snapID)+"/rollback", nil, req, &out)
}

// DeleteContainerSnapshot deletes a jail's snapshot and returns the task.
func (c *Client) DeleteContainerSnapshot(ctx context.Context, id, snapID string) (models.Task, error) {
	var out models.Task
	return out, c.do(ctx, http.MethodDelete, containerSnapshotsPath(id)+"/"+url.PathEscape(snapID), nil, nil, &out)
}

// CloneContainer makes a linked clone of a jail (ADR 0010 decision 3).
func (c *Client) CloneContainer(ctx context.Context, id string, req models.ContainerClone) (models.ContainerCreated, error) {
	var out models.ContainerCreated
	return out, c.do(ctx, http.MethodPost, containerPath(id)+"/clone", nil, req, &out)
}
