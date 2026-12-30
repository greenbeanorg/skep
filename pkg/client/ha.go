package client

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// HATimeout is the client timeout a change of HA needs: the server may take
// up to 50 s to answer it. Pass it as Options.Timeout.
const HATimeout = time.Minute

// guestHAPath is a guest's HA route.
func guestHAPath(kind, id string) string {
	if kind == "vm" {
		return "/vms/" + url.PathEscape(id) + "/ha"
	}
	return containerPath(id) + "/ha"
}

// GuestHA returns a guest's HA setting; kind is "vm" or "container".
func (c *Client) GuestHA(ctx context.Context, kind, id string) (models.HAView, error) {
	var out models.HAView
	return out, c.do(ctx, http.MethodGet, guestHAPath(kind, id), nil, nil, &out)
}

// SetGuestHA turns HA on or off for a guest. Use a client made with
// HATimeout.
func (c *Client) SetGuestHA(ctx context.Context, kind, id string, on bool) (models.HAView, error) {
	var out models.HAView
	return out, c.do(ctx, http.MethodPut, guestHAPath(kind, id), nil, models.HASetRequest{On: &on}, &out)
}
