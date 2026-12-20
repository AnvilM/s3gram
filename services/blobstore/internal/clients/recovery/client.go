// Package recovery is the client of the recovery service: it asks when the
// last successful snapshot started.
package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"project/blobstore/internal/platform/httpx"
)

const (
	// retries is the number of extra attempts of an idempotent call.
	retries      = 2
	retryBackoff = 200 * time.Millisecond
	// maxJSONBody bounds the JSON answers of recovery.
	maxJSONBody = 64 << 10
)

// ErrNoSnapshot reports that no snapshot has succeeded yet.
var ErrNoSnapshot = errors.New("recovery: no successful snapshot")

type lastSuccessAnswer struct {
	StartedAt string `json:"started_at"`
}

// Client calls recovery.
type Client struct {
	base    string
	http    *http.Client
	timeout time.Duration
}

// New creates a Client. timeout bounds every call.
func New(baseURL string, timeout time.Duration) *Client {
	return &Client{
		base:    strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()},
		timeout: timeout,
	}
}

// LastSuccessStart returns the start time of the newest successful snapshot, or
// ErrNoSnapshot. The call is idempotent and retried.
func (c *Client) LastSuccessStart(ctx context.Context) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.get(ctx, "last-success", "/internal/v1/snapshots/last-success")
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return time.Time{}, ErrNoSnapshot
	case resp.StatusCode != http.StatusOK:
		return time.Time{}, statusError(ctx, "last-success", resp)
	}
	var out lastSuccessAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return time.Time{}, fmt.Errorf("decode last-success answer: %w", err)
	}
	started, err := time.Parse(time.RFC3339Nano, out.StartedAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse last-success time: %w", err)
	}
	return started, nil
}

// get sends a GET and retries connection errors and 502/503/504 answers. It
// returns the first other answer.
func (c *Client) get(ctx context.Context, op, path string) (*http.Response, error) {
	var last error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, retryBackoff); err != nil {
				break
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
		if err != nil {
			return nil, fmt.Errorf("build %s request: %w", op, err)
		}
		if id := httpx.RequestIDFromContext(ctx); id != "" {
			req.Header.Set("X-Request-Id", id)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			last = cleanErr(err)
			continue
		}
		if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout {
			last = fmt.Errorf("status %d", resp.StatusCode)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxJSONBody))
			resp.Body.Close()
			continue
		}
		return resp, nil
	}
	return nil, unavailable(ctx, op, last)
}

// statusError turns an unexpected answer into an error.
func statusError(ctx context.Context, op string, resp *http.Response) error {
	if resp.StatusCode >= 500 {
		return unavailable(ctx, op, fmt.Errorf("status %d", resp.StatusCode))
	}
	return fmt.Errorf("recovery %s: unexpected status %d", op, resp.StatusCode)
}

// unavailable logs the cause and returns the error that callers see.
func unavailable(ctx context.Context, op string, cause error) error {
	slog.WarnContext(ctx, "recovery call failed", "op", op, "err", cause)
	return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "recovery unavailable")
}

// cleanErr drops the URL of a Go *url.Error.
func cleanErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
