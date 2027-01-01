package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

func imagePath(name string) string { return "/images/" + url.PathEscape(name) }

// Image is one of the tenant's own images by its name; the site's are not found.
func (c *Client) Image(ctx context.Context, name string) (*Image, error) {
	var i Image
	_, err := c.do(ctx, http.MethodGet, imagePath(name), "", nil, only(http.StatusOK, &i))
	if err == nil && i.Name != name {
		return nil, fmt.Errorf("the API answered the image %q when asked for %q", i.Name, name)
	}
	return &i, err
}

// CreateImage saves a VM as an image: the VM is shut down and started again, so a second change is never asked for to
// mend a first.
func (c *Client) CreateImage(ctx context.Context, name, vm, idempotencyKey string) (*Change, error) {
	ch, err := c.change(ctx, http.MethodPost, "/images", idempotencyKey, map[string]string{"name": name, "vm": vm})
	return ch, known(err, "this RWS keeps no images of its tenants' VMs yet")
}

// DeleteImage removes an image; the VMs made from it stay.
func (c *Client) DeleteImage(ctx context.Context, name string) (*Change, error) {
	return c.change(ctx, http.MethodDelete, imagePath(name), "", nil)
}

// known is for what there is at every API that knows it: not found, the API is an older one.
func known(err error, message string) error {
	if HasCode(err, CodeNotFound) {
		return &Error{Status: http.StatusNotFound, Code: CodeUnsupported, Message: message}
	}
	return err
}
