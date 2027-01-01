package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

func bucketPath(name string) string { return "/buckets/" + url.PathEscape(name) }

func keyPath(bucket, name string) string {
	return bucketPath(bucket) + "/keys/" + url.PathEscape(name)
}

// Bucket is one bucket by its name.
func (c *Client) Bucket(ctx context.Context, name string) (*Bucket, error) {
	var b Bucket
	_, err := c.do(ctx, http.MethodGet, bucketPath(name), "", nil, only(http.StatusOK, &b))
	if err == nil && b.Name != name {
		return nil, fmt.Errorf("the API answered the bucket %q when asked for %q", b.Name, name)
	}
	return &b, err
}

// CreateBucket makes a bucket.
func (c *Client) CreateBucket(ctx context.Context, name string, s BucketSettings, idempotencyKey string) (*Change, error) {
	return c.change(ctx, http.MethodPost, "/buckets", idempotencyKey, struct {
		Name string `json:"name"`
		BucketSettings
	}{name, s})
}

// UpdateBucket gives a bucket these settings; no change is answered when it has them already.
func (c *Client) UpdateBucket(ctx context.Context, name string, s BucketSettings) (*Change, error) {
	return c.patch(ctx, bucketPath(name), s)
}

// DeleteBucket removes a bucket and its keys; one with objects only with force, and the objects for good.
func (c *Client) DeleteBucket(ctx context.Context, name string, force bool) (*Change, error) {
	path := bucketPath(name)
	if force {
		path += "?force=true"
	}
	return c.change(ctx, http.MethodDelete, path, "", nil)
}

// BucketKey is one key of a bucket by its name, without its secret.
func (c *Client) BucketKey(ctx context.Context, bucket, name string) (*BucketKey, error) {
	var k BucketKey
	_, err := c.do(ctx, http.MethodGet, keyPath(bucket, name), "", nil, only(http.StatusOK, &k))
	if err == nil && (k.Name != name || k.Bucket != bucket) {
		return nil, fmt.Errorf("the API answered the key %q of %q when asked for %q of %q", k.Name, k.Bucket, name, bucket)
	}
	return &k, err
}

// CreateBucketKey makes a key, and answers its secret. Only the one answer has it, so a create that got no answer may
// have left a key that nobody can use: it is removed, and another made.
func (c *Client) CreateBucketKey(ctx context.Context, bucket, name, access string) (*BucketKey, error) {
	// One there already is another's, and never removed
	switch _, err := c.BucketKey(ctx, bucket, name); {
	case err == nil:
		return nil, &Error{Status: http.StatusConflict, Code: CodeTaken, Field: "name", Message: "the bucket " + bucket + " has a key " + name + " already"}
	case !HasCode(err, CodeNotFound):
		return nil, err
	}
	sent, err := json.Marshal(map[string]string{"name": name, "access": access})
	if err != nil {
		return nil, err
	}
	wait := c.first
	for try := 1; ; try++ {
		var k BucketKey
		_, after, err := c.once(ctx, http.MethodPost, bucketPath(bucket)+"/keys", "", sent, only(http.StatusCreated, &k))
		if err == nil && k.SecretAccessKey == "" {
			return nil, errors.New("the API answered a key without its secret")
		}
		if err == nil {
			return &k, nil
		}
		// a proxy's refusal, which has no code, does not say either what came of it
		var api *Error
		proxied := errors.As(err, &api) && api.Code == ""
		if MaybeDone(err) || HasCode(err, CodeUnconfirmed) || proxied {
			// also when the apply was interrupted
			clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			gone := c.DeleteBucketKey(clean, bucket, name)
			cancel()
			if gone != nil && !HasCode(gone, CodeNotFound) {
				return nil, fmt.Errorf("%w; it may be there without its secret, and could not be removed: %w", err, gone)
			}
		}
		if !passing(err) && !HasCode(err, CodeUnconfirmed) {
			return nil, err
		}
		if !HasCode(err, CodeBusy) && try >= c.tries {
			return nil, err
		}
		if !sleep(ctx, max(wait, after)) {
			return nil, stopped(ctx, err)
		}
		wait = min(wait*2, c.most)
	}
}

// DeleteBucketKey removes a key: it opens nothing from then on.
func (c *Client) DeleteBucketKey(ctx context.Context, bucket, name string) error {
	_, err := c.do(ctx, http.MethodDelete, keyPath(bucket, name), "", nil, only(http.StatusNoContent, nil))
	return err
}
