// Package tgpool is the client of the tgpool service: put a control file, pin
// and unpin it, find the pinned file, read and delete a file.
package tgpool

import (
	"bytes"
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

	"project/recovery/internal/platform/httpx"
)

const (
	// retries is the number of extra attempts of an idempotent call.
	retries      = 2
	retryBackoff = 200 * time.Millisecond
	// maxJSONBody bounds the JSON answers of tgpool.
	maxJSONBody = 64 << 10
)

// ErrNotFound reports that tgpool has no such file.
var ErrNotFound = errors.New("tgpool: file not found")

// Location identifies one stored file; tgpool gives it out and expects it back.
type Location struct {
	BotID        int64  `json:"bot_id"`
	ChatID       int64  `json:"chat_id"`
	MessageID    int64  `json:"message_id"`
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
}

// Stored is the answer of PutControl.
type Stored struct {
	Location Location `json:"location"`
	Size     int64    `json:"size"`
}

type locationRequest struct {
	Location Location `json:"location"`
}

// readRequest asks for the whole file: offset 0 and no length.
type readRequest struct {
	Location Location `json:"location"`
	Offset   int64    `json:"offset"`
}

// Client calls tgpool.
type Client struct {
	base     string
	http     *http.Client
	timeout  time.Duration
	transfer time.Duration
}

// New creates a Client. timeout bounds calls without large bodies, transfer
// bounds uploads and reads.
func New(baseURL string, timeout, transfer time.Duration) *Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 4
	return &Client{
		base:     strings.TrimRight(baseURL, "/"),
		http:     &http.Client{Transport: t},
		timeout:  timeout,
		transfer: transfer,
	}
}

// PutControl uploads one stored file to the control chat. It is not retried and
// does not pin the file.
func (c *Client) PutControl(ctx context.Context, body io.Reader) (Stored, error) {
	ctx, cancel := context.WithTimeout(ctx, c.transfer)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/internal/v1/control/files", body)
	if err != nil {
		return Stored{}, fmt.Errorf("build put request: %w", err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	setRequestID(ctx, req)

	resp, err := c.http.Do(req)
	if err != nil {
		return Stored{}, unavailable(ctx, "put", cleanErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return Stored{}, statusError(ctx, "put", resp)
	}
	var out Stored
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return Stored{}, fmt.Errorf("decode put answer: %w", err)
	}
	return out, nil
}

// Pin pins a control message. It is idempotent and retried.
func (c *Client) Pin(ctx context.Context, loc Location) error {
	return c.locationCall(ctx, "pin", "/internal/v1/control/pin", loc)
}

// Unpin unpins a control message. It is idempotent and retried.
func (c *Client) Unpin(ctx context.Context, loc Location) error {
	return c.locationCall(ctx, "unpin", "/internal/v1/control/unpin", loc)
}

// Delete removes a stored file. It is idempotent and retried.
func (c *Client) Delete(ctx context.Context, loc Location) error {
	return c.locationCall(ctx, "delete", "/internal/v1/files/delete", loc)
}

// Pinned returns the location and size of the file pinned in the control chat. It is idempotent and retried;
// a control chat with nothing pinned is ErrNotFound.
func (c *Client) Pinned(ctx context.Context) (Stored, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.call(ctx, "pinned", http.MethodGet, "/internal/v1/control/pinned", nil)
	if err != nil {
		return Stored{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Stored{}, statusError(ctx, "pinned", resp)
	}
	var out Stored
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return Stored{}, fmt.Errorf("decode pinned answer: %w", err)
	}
	return out, nil
}

// Read opens the whole stored file at loc. Opening is retried; a failure while the body is read is not.
// The caller closes the body, which also ends the transfer timeout.
func (c *Client) Read(ctx context.Context, loc Location) (io.ReadCloser, error) {
	payload, err := json.Marshal(readRequest{Location: loc})
	if err != nil {
		return nil, fmt.Errorf("encode read request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.transfer)
	resp, err := c.call(ctx, "read", http.MethodPost, "/internal/v1/files/read", payload)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer cancel()
		defer resp.Body.Close()
		return nil, statusError(ctx, "read", resp)
	}
	return &readBody{ReadCloser: resp.Body, cancel: cancel}, nil
}

// readBody ends the transfer timeout together with the body.
type readBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *readBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// locationCall posts a location and expects 204.
func (c *Client) locationCall(ctx context.Context, op, path string, loc Location) error {
	payload, err := json.Marshal(locationRequest{Location: loc})
	if err != nil {
		return fmt.Errorf("encode %s request: %w", op, err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.call(ctx, op, http.MethodPost, path, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return statusError(ctx, op, resp)
	}
	return nil
}

// call sends a request with an optional JSON payload and retries connection errors and 502/503/504
// answers. It returns the first other answer.
func (c *Client) call(ctx context.Context, op, method, path string, payload []byte) (*http.Response, error) {
	var last error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, retryBackoff); err != nil {
				break
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("build %s request: %w", op, err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		setRequestID(ctx, req)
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
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode >= 500:
		return unavailable(ctx, op, fmt.Errorf("status %d", resp.StatusCode))
	default:
		return fmt.Errorf("tgpool %s: unexpected status %d", op, resp.StatusCode)
	}
}

// unavailable logs the cause and returns the error that callers see.
func unavailable(ctx context.Context, op string, cause error) error {
	slog.WarnContext(ctx, "tgpool call failed", "op", op, "err", cause)
	return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "storage backend unavailable")
}

// cleanErr drops the URL of a Go *url.Error.
func cleanErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func setRequestID(ctx context.Context, req *http.Request) {
	if id := httpx.RequestIDFromContext(ctx); id != "" {
		req.Header.Set("X-Request-Id", id)
	}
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
