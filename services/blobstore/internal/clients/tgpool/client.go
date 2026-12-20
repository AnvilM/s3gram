// Package tgpool is the client of the tgpool service: put a file, copy it by
// forwarding, read a byte range of it, delete it, and ask which bots and chats
// cannot be used.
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
	// ErrNotFound reports that tgpool has no such file, or that the source message of a copy is gone.
	ErrNotFound = errors.New("tgpool: file not found")
	// ErrCopyUnsupported reports that tgpool cannot copy the file by forwarding it; the caller resends the bytes.
	ErrCopyUnsupported = errors.New("tgpool: forwarding is impossible")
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

// Purposes of an upload.
const (
	// PurposeIngest is the first copy of a new stored file.
	PurposeIngest = "ingest"
	// PurposeReplicate is a further copy of a stored file.
	PurposeReplicate = "replicate"
)

// PutOptions tell tgpool where an upload may go.
type PutOptions struct {
	// Purpose is PurposeIngest or PurposeReplicate.
	Purpose string
	// Pool is the name of the pool the copy belongs to.
	Pool string
	// Avoid lists (bot, chat) pairs that tgpool should avoid.
	Avoid []Pair
}

// CopyRequest asks tgpool to copy a stored file into a pool by forwarding it.
type CopyRequest struct {
	// Source is the file to copy; its bot may be unreadable, its chat must not be.
	Source Location
	// Size is the stored size of the source, which the copy must have too.
	Size int64
	// Pool is the name of the pool the copy belongs to.
	Pool string
	// Avoid lists (bot, chat) pairs that tgpool should avoid; a chat of the list is never used.
	Avoid []Pair
}

type copyPair struct {
	BotID  int64 `json:"bot_id"`
	ChatID int64 `json:"chat_id"`
}

type copyBody struct {
	Source Location   `json:"source"`
	Size   int64      `json:"size"`
	Pool   string     `json:"pool"`
	Avoid  []copyPair `json:"avoid"`
}

// PoolHealth is the answer of tgpool about the bots and chats that cannot be used.
// Deleted entities are in the unreadable sets.
type PoolHealth struct {
	// UnreadableBots and UnreadableChats are the ids of bots and chats that are deleted or dead.
	UnreadableBots  []int64 `json:"unreadable_bots"`
	UnreadableChats []int64 `json:"unreadable_chats"`
	// DrainingBots and DrainingChats are the ids of bots and chats that are being evacuated.
	DrainingBots  []int64 `json:"draining_bots"`
	DrainingChats []int64 `json:"draining_chats"`
	// ForwardableChats are the ids of chats in which a usable bot can forward a message.
	ForwardableChats []int64 `json:"forwardable_chats"`
}

// Stored is the answer of Put and Copy.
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

// Put uploads one stored file. It is not retried.
func (c *Client) Put(ctx context.Context, body io.Reader, opts PutOptions) (Stored, error) {
	ctx, cancel := context.WithTimeout(ctx, c.transfer)
	defer cancel()

	q := url.Values{}
	q.Set("purpose", opts.Purpose)
	q.Set("pool", opts.Pool)
	for _, p := range opts.Avoid {
		q.Add("avoid", fmt.Sprintf("%d:%d", p.BotID, p.ChatID))
	}
	target := c.base + "/internal/v1/files?" + q.Encode()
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

// Copy forwards a stored file into a chat of a pool. It is not retried: a failed forward may have left a message.
// A forward that tgpool cannot do is ErrCopyUnsupported, a source message that is gone is ErrNotFound.
func (c *Client) Copy(ctx context.Context, r CopyRequest) (Stored, error) {
	body := copyBody{Source: r.Source, Size: r.Size, Pool: r.Pool, Avoid: make([]copyPair, len(r.Avoid))}
	for i, p := range r.Avoid {
		body.Avoid[i] = copyPair{BotID: p.BotID, ChatID: p.ChatID}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return Stored{}, fmt.Errorf("encode copy request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/internal/v1/files/copy", bytes.NewReader(payload))
	if err != nil {
		return Stored{}, fmt.Errorf("build copy request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	setRequestID(ctx, req)
	resp, err := c.http.Do(req)
	if err != nil {
		return Stored{}, unavailable(ctx, "copy", cleanErr(err))
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
	case http.StatusConflict:
		return Stored{}, ErrCopyUnsupported
	default:
		return Stored{}, statusError(ctx, "copy", resp)
	}
	var out Stored
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return Stored{}, fmt.Errorf("decode copy answer: %w", err)
	}
	return out, nil
}

// PoolHealth fetches the unreadable and draining bots and chats. It is idempotent and retried.
func (c *Client) PoolHealth(ctx context.Context) (PoolHealth, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.request(ctx, http.MethodGet, "pool health", "/internal/v1/pool/health", nil)
	if err != nil {
		return PoolHealth{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return PoolHealth{}, statusError(ctx, "pool health", resp)
	}
	var out PoolHealth
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return PoolHealth{}, fmt.Errorf("decode pool health: %w", err)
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
	return c.request(ctx, http.MethodPost, op, path, payload)
}

// request is post for any method; a nil payload sends no body.
func (c *Client) request(ctx context.Context, method, op, path string, payload []byte) (*http.Response, error) {
	var last error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, retryBackoff); err != nil {
				break
			}
		}
		var body io.Reader
		if payload != nil {
			body = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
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
