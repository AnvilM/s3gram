// Package tgpool is the client of the tgpool service: put a file, read a byte
// range of it, delete it.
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

	"project/blobstore/internal/platform/httpx"
)

const (
	// retries is the number of extra attempts of an idempotent call.
	retries      = 2
	retryBackoff = 200 * time.Millisecond
	// maxJSONBody bounds the JSON answers of tgpool.
	maxJSONBody = 64 << 10
)

var (
	// ErrNotFound reports that tgpool has no such file.
	ErrNotFound = errors.New("tgpool: file not found")
	// ErrLength reports a read answer whose length differs from the requested one.
	ErrLength = errors.New("tgpool: unexpected read length")
)

// Location identifies one stored file; tgpool gives it out and expects it back.
type Location struct {
	BotID        int64  `json:"bot_id"`
	ChatID       int64  `json:"chat_id"`
	MessageID    int64  `json:"message_id"`
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
}

// Pair is a (bot, chat) combination that a file can be sent through.
type Pair struct {
	BotID  int64
	ChatID int64
}

// Stored is the answer of Put.
type Stored struct {
	Location Location `json:"location"`
	Size     int64    `json:"size"`
}

type readRequest struct {
	Location Location `json:"location"`
	Offset   int64    `json:"offset"`
	Length   int64    `json:"length"`
}

type locationRequest struct {
	Location Location `json:"location"`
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
	t.MaxIdleConnsPerHost = 16
	return &Client{
		base:     strings.TrimRight(baseURL, "/"),
		http:     &http.Client{Transport: t},
		timeout:  timeout,
		transfer: transfer,
	}
}

// Put uploads one stored file. It is not retried. exclude lists (bot, chat)
// pairs that tgpool should avoid.
func (c *Client) Put(ctx context.Context, body io.Reader, exclude []Pair) (Stored, error) {
	ctx, cancel := context.WithTimeout(ctx, c.transfer)
	defer cancel()

	target := c.base + "/internal/v1/files"
	if len(exclude) > 0 {
		q := url.Values{}
		for _, p := range exclude {
			q.Add("exclude", fmt.Sprintf("%d:%d", p.BotID, p.ChatID))
		}
		target += "?" + q.Encode()
	}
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

// ReadRange returns length bytes of the file starting at offset. The caller must
// close the body. A read is retried before its first byte.
func (c *Client) ReadRange(ctx context.Context, loc Location, offset, length int64) (io.ReadCloser, error) {
	payload, err := json.Marshal(readRequest{Location: loc, Offset: offset, Length: length})
	if err != nil {
		return nil, fmt.Errorf("encode read request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.transfer)
	resp, err := c.post(ctx, "read", "/internal/v1/files/read", payload)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		err := statusError(ctx, "read", resp)
		resp.Body.Close()
		cancel()
		return nil, err
	}
	if resp.ContentLength != length {
		resp.Body.Close()
		cancel()
		return nil, ErrLength
	}
	return &cancelBody{ReadCloser: resp.Body, cancel: cancel}, nil
}

// Delete removes a stored file. It is idempotent and retried.
func (c *Client) Delete(ctx context.Context, loc Location) error {
	payload, err := json.Marshal(locationRequest{Location: loc})
	if err != nil {
		return fmt.Errorf("encode delete request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.post(ctx, "delete", "/internal/v1/files/delete", payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return statusError(ctx, "delete", resp)
	}
	return nil
}

// post sends a JSON request and retries connection errors and 502/503/504
// answers. It returns the first other answer.
func (c *Client) post(ctx context.Context, op, path string, payload []byte) (*http.Response, error) {
	var last error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, retryBackoff); err != nil {
				break
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("build %s request: %w", op, err)
		}
		req.Header.Set("Content-Type", "application/json")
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

// cancelBody releases the context of a read when its body is closed.
type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}
