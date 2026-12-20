// Package tgpool is the client of the tgpool service: list the control targets, put a control file into one,
// pin and unpin it, find the pinned files, read and delete a file, export and import the registry document.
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

// ErrInvalid reports that tgpool refused a request as invalid, for example a registry document it cannot import.
var ErrInvalid = errors.New("tgpool: request refused as invalid")

// Location identifies one stored file; tgpool gives it out and expects it back.
type Location struct {
	BotID        int64  `json:"bot_id"`
	ChatID       int64  `json:"chat_id"`
	MessageID    int64  `json:"message_id"`
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
}

// Target is a control target: a control chat and the bot that acts in it.
type Target struct {
	ChatID int64 `json:"chat_id"`
	BotID  int64 `json:"bot_id"`
}

// Pinned is the document pinned in one control target.
type Pinned struct {
	ChatID   int64    `json:"chat_id"`
	BotID    int64    `json:"bot_id"`
	Location Location `json:"location"`
	Size     int64    `json:"size"`
}

// PinnedFailure is a control target whose pinned document tgpool could not look up.
type PinnedFailure struct {
	ChatID int64  `json:"chat_id"`
	BotID  int64  `json:"bot_id"`
	Reason string `json:"reason"`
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

// ControlTargets lists the control targets that can take a document now. It is idempotent and retried.
func (c *Client) ControlTargets(ctx context.Context) ([]Target, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.call(ctx, "targets", http.MethodGet, "/internal/v1/control/targets", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(ctx, "targets", resp)
	}
	var out struct {
		Items []Target `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode targets answer: %w", err)
	}
	return out.Items, nil
}

// PutControl uploads one stored file to the control chat chatID. It is not retried and does not pin the file.
func (c *Client) PutControl(ctx context.Context, chatID int64, body io.Reader) (Stored, error) {
	ctx, cancel := context.WithTimeout(ctx, c.transfer)
	defer cancel()

	target := fmt.Sprintf("%s/internal/v1/control/files?chat_id=%d", c.base, chatID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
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

// Pinned returns the document pinned in every control target and the targets that could not be looked up.
// A target with nothing pinned is in neither list. It is idempotent and retried.
func (c *Client) Pinned(ctx context.Context) ([]Pinned, []PinnedFailure, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.call(ctx, "pinned", http.MethodGet, "/internal/v1/control/pinned", nil)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, statusError(ctx, "pinned", resp)
	}
	var out struct {
		Items    []Pinned        `json:"items"`
		Failures []PinnedFailure `json:"failures"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return nil, nil, fmt.Errorf("decode pinned answer: %w", err)
	}
	return out.Items, out.Failures, nil
}

// ExportRegistry opens the registry document of tgpool. Opening is retried; a failure while the body is read is
// not. The caller closes the body, which also ends the transfer timeout.
func (c *Client) ExportRegistry(ctx context.Context) (io.ReadCloser, error) {
	ctx, cancel := context.WithTimeout(ctx, c.transfer)
	resp, err := c.call(ctx, "export registry", http.MethodGet, "/internal/v1/registry", nil)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer cancel()
		defer resp.Body.Close()
		return nil, statusError(ctx, "export registry", resp)
	}
	return &readBody{ReadCloser: resp.Body, cancel: cancel}, nil
}

// ImportRegistry hands a registry document to tgpool, which applies it as an upsert and probes its entities.
// It is not retried. A document that tgpool refuses is ErrInvalid.
func (c *Client) ImportRegistry(ctx context.Context, body io.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, c.transfer)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.base+"/internal/v1/registry", body)
	if err != nil {
		return fmt.Errorf("build import request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	setRequestID(ctx, req)

	resp, err := c.http.Do(req)
	if err != nil {
		return unavailable(ctx, "import registry", cleanErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return statusError(ctx, "import registry", resp)
	}
	return nil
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
	case resp.StatusCode == http.StatusUnprocessableEntity || resp.StatusCode == http.StatusRequestEntityTooLarge:
		return ErrInvalid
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
