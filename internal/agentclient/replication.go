package agentclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Replicate submits guest.replicate on the guest's owner (ADR 0014
// amendment 2).
func (c *Client) Replicate(ctx context.Context, req models.ReplicateRequest) (models.Task, error) {
	var t models.Task
	err := c.do(ctx, http.MethodPost, "/replications", nil, req, &t)
	return t, err
}

// CheckReplication asks whether the agent would replicate a guest (step
// 9a-2b, D16).
func (c *Client) CheckReplication(ctx context.Context, req models.ReplicationGuest) (models.ReplicationCheck, error) {
	var r models.ReplicationCheck
	err := c.do(ctx, http.MethodPost, "/replications/check", nil, req, &r)
	return r, err
}

// ReplicationStatus is the agent's status read of a guest (step 9a-2c,
// D1); req.Base is the target's base, or nil.
func (c *Client) ReplicationStatus(ctx context.Context, req models.ReplicateRequest) (models.ReplicationStatus, error) {
	var r models.ReplicationStatus
	err := c.do(ctx, http.MethodPost, "/replications/status", nil, req, &r)
	return r, err
}

// ClearReplication submits guest.replication.clear (step 9a-2b, D15).
func (c *Client) ClearReplication(ctx context.Context, req models.ReplicationGuest) (models.Task, error) {
	var t models.Task
	err := c.do(ctx, http.MethodPost, "/replications/clear", nil, req, &t)
	return t, err
}

// Replicas lists the replicas the agent holds.
func (c *Client) Replicas(ctx context.Context) (models.ReplicaList, error) {
	var l models.ReplicaList
	err := c.do(ctx, http.MethodGet, "/replicas", nil, nil, &l)
	return l, err
}

// Replica returns one replica record.
func (c *Client) Replica(ctx context.Context, guestID string) (models.Replica, error) {
	var r models.Replica
	err := c.do(ctx, http.MethodGet, "/replicas/"+url.PathEscape(guestID), nil, nil, &r)
	return r, err
}

// DiscardReplica submits guest.replica.discard.
func (c *Client) DiscardReplica(ctx context.Context, guestID string) (models.Task, error) {
	var t models.Task
	err := c.do(ctx, http.MethodDelete, "/replicas/"+url.PathEscape(guestID), nil, nil, &t)
	return t, err
}

// DialSend attaches to a guest.replicate task's stream.
func (c *Client) DialSend(ctx context.Context, taskID string) (*websocket.Conn, error) {
	return c.dialStream(ctx, "/replications/"+url.PathEscape(taskID)+"/send")
}

// DialReceive opens a receive of a guest's replica.
func (c *Client) DialReceive(ctx context.Context, guestID string) (*websocket.Conn, error) {
	return c.dialStream(ctx, "/replicas/"+url.PathEscape(guestID)+"/receive")
}

func (c *Client) dialStream(ctx context.Context, path string) (*websocket.Conn, error) {
	caller, ok := agentproto.CallerFrom(ctx)
	if !ok {
		return nil, errors.New("agentclient: the request context carries no caller")
	}
	if err := caller.Validate(); err != nil {
		return nil, fmt.Errorf("agentclient: %w", err)
	}
	hdr := http.Header{}
	caller.SetHeaders(hdr)
	conn, resp, err := websocket.Dial(ctx, "ws://agent"+agentproto.Prefix+path, &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: hdr})
	if err == nil {
		return conn, nil
	}
	var vm *VersionMismatchError
	if errors.As(err, &vm) {
		return nil, vm.Model()
	}
	if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
		var body []byte
		if resp.Body != nil {
			body, _ = io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
			resp.Body.Close()
		}
		return nil, responseError(resp.StatusCode, body)
	}
	if isDialError(err) {
		return nil, fmt.Errorf("%w (%v)", ErrUnavailable, err)
	}
	return nil, fmt.Errorf("agentclient: open the stream: %w", err)
}
