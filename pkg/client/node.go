package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/greenbeanorg/skep/pkg/models"
)

// Node makes the calls on node routes for one node of the cluster (step
// 8e-2a, D14): every request carries the node query parameter, and the
// node the client talks to forwards it. It has no call on a guest route:
// those go by the guest's ID and take no node parameter.
type Node struct {
	c   *Client
	ref string
}

// Node returns the calls for the node ref names, by node ID or name; ""
// is the node the client talks to (no parameter is sent).
func (c *Client) Node(ref string) Node { return Node{c: c, ref: ref} }

// query adds the node parameter to q.
func (n Node) query(q url.Values) url.Values {
	if n.ref == "" {
		return q
	}
	if q == nil {
		q = url.Values{}
	}
	q.Set("node", n.ref)
	return q
}

// System returns the node's system document.
func (n Node) System(ctx context.Context) (models.System, error) {
	var out models.System
	return out, n.c.do(ctx, http.MethodGet, "/system", n.query(nil), nil, &out)
}

// Tasks returns one page of the node's tasks, newest first.
func (n Node) Tasks(ctx context.Context, opts models.TaskListOptions) (models.TaskList, error) {
	q := url.Values{}
	if opts.Status != "" {
		q.Set("status", string(opts.Status))
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	var out models.TaskList
	return out, n.c.do(ctx, http.MethodGet, "/tasks", n.query(q), nil, &out)
}

// Task returns one of the node's tasks with its events.
func (n Node) Task(ctx context.Context, id string) (models.TaskDetail, error) {
	var out models.TaskDetail
	return out, n.c.do(ctx, http.MethodGet, "/tasks/"+url.PathEscape(id), n.query(nil), nil, &out)
}

// VMs returns one page of the node's VMs, ordered by name.
func (n Node) VMs(ctx context.Context, opts models.VMListOptions) (models.VMList, error) {
	q := url.Values{}
	if opts.State != "" {
		q.Set("state", opts.State)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	var out models.VMList
	return out, n.c.do(ctx, http.MethodGet, "/vms", n.query(q), nil, &out)
}

// CreateVM creates a VM on the node. The VM exists, not yet provisioned,
// when this returns; the task, on that node, provisions it.
func (n Node) CreateVM(ctx context.Context, req models.VMCreate) (models.VMCreated, error) {
	var out models.VMCreated
	return out, n.c.do(ctx, http.MethodPost, "/vms", n.query(nil), req, &out)
}

// Replicas returns the replicas the node holds, each with its role
// (step 9a-2c).
func (n Node) Replicas(ctx context.Context) (models.NodeReplicaList, error) {
	var out models.NodeReplicaList
	return out, n.c.do(ctx, http.MethodGet, "/replicas", n.query(nil), nil, &out)
}

// DiscardReplica discards a left-over replica the node holds and returns
// the discard's task.
func (n Node) DiscardReplica(ctx context.Context, guestID string) (models.Task, error) {
	var out models.Task
	return out, n.c.do(ctx, http.MethodDelete, "/replicas/"+url.PathEscape(guestID), n.query(nil), nil, &out)
}
