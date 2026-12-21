// Package tgpool is the client of the tgpool service: put a file, copy it by
// forwarding, read a byte range of it, delete it, ask for the registry and
// its health, and ask when an upload can be sent.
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
	"strconv"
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
	// maxPoolHealthBody bounds the pool health, whose links grow with the number of bots times chats.
	maxPoolHealthBody = 4 << 20
	// codeNoTarget is the error code of an upload that nothing can take.
	codeNoTarget = "no_target"
	// minLimitWait is the wait of a limit answer that names none, so that no caller spins.
	minLimitWait = time.Second
)

var (
	// ErrNotFound reports that tgpool has no such file, or that the source message of a copy is gone.
	ErrNotFound = errors.New("tgpool: file not found")
	// ErrCannotForward reports that no bot can forward the message from its source chat.
	ErrCannotForward = errors.New("tgpool: forwarding is impossible")
	// ErrLength reports a read answer whose length differs from the requested one.
	ErrLength = errors.New("tgpool: unexpected read length")
	// ErrNoTarget reports that no bot and chat can take the upload; the error that carries the wait is a NoTargetError.
	ErrNoTarget = errors.New("tgpool: no target")
)

// LimitError reports that a send limit stands in the way for RetryAfter; nothing was stored.
type LimitError struct{ RetryAfter time.Duration }

func (e *LimitError) Error() string { return "tgpool: send limit, retry after " + e.RetryAfter.String() }

// NoTargetError is ErrNoTarget with the wait that tgpool asks for.
type NoTargetError struct{ RetryAfter time.Duration }

func (e *NoTargetError) Error() string { return ErrNoTarget.Error() }

// Is makes errors.Is(err, ErrNoTarget) true.
func (e *NoTargetError) Is(target error) bool { return target == ErrNoTarget }

// Location identifies one stored file; tgpool gives it out and expects it back.
type Location struct {
	BotID        int64  `json:"bot_id"`
	ChatID       int64  `json:"chat_id"`
	MessageID    int64  `json:"message_id"`
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
}

// Lists name the bots and chats that a send may go through.
type Lists struct {
	BotIDs  []int64
	ChatIDs []int64
}

// query encodes the lists as the query of a route.
func (l Lists) query() string {
	join := func(ids []int64) string {
		parts := make([]string, len(ids))
		for i, id := range ids {
			parts[i] = strconv.FormatInt(id, 10)
		}
		return strings.Join(parts, ",")
	}
	return url.Values{"bot_ids": {join(l.BotIDs)}, "chat_ids": {join(l.ChatIDs)}}.Encode()
}

// CopyRequest asks tgpool to copy a stored file by forwarding it into one of the target chats.
type CopyRequest struct {
	// Source is the file to copy; its bot need not be registered, its chat must be and must not be dead.
	Source Location `json:"source"`
	// Size is the stored size of the source, which the copy must have too.
	Size int64 `json:"size"`
	// BotIDs are the bots that may forward; never empty.
	BotIDs []int64 `json:"bot_ids"`
	// TargetChatIDs are the chats that may receive the copy; never empty.
	TargetChatIDs []int64 `json:"target_chat_ids"`
}

// Types of a chat.
const (
	// ChatInbox is a chat that receives uploads.
	ChatInbox = "inbox"
	// ChatStorage is a chat that receives forwarded copies.
	ChatStorage = "storage"
)

// Health values of a bot or chat.
const (
	HealthOK   = "ok"
	HealthDead = "dead"
)

// Bot is a registered bot.
type Bot struct {
	ID int64 `json:"id"`
	// Registration differs for every registration of the same id.
	Registration int64 `json:"registration"`
	// Health is pending, ok or dead.
	Health string `json:"health"`
}

// Chat is a registered chat.
type Chat struct {
	ID int64 `json:"id"`
	// Registration differs for every registration of the same id.
	Registration int64 `json:"registration"`
	// Type is inbox or storage.
	Type string `json:"type"`
	// Health is pending, ok or dead.
	Health string `json:"health"`
}

// Link is the state of one (bot, chat) pair.
type Link struct {
	BotID  int64 `json:"bot_id"`
	ChatID int64 `json:"chat_id"`
	// Healthy reports whether the bot may post in the chat.
	Healthy bool `json:"healthy"`
}

// PoolHealth is the registry of tgpool with its health.
type PoolHealth struct {
	// Revision is the last pool event that the lists contain.
	Revision int64  `json:"revision"`
	Bots     []Bot  `json:"bots"`
	Chats    []Chat `json:"chats"`
	Links    []Link `json:"links"`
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
	base    string
	http    *http.Client
	timeout time.Duration
	idle    time.Duration
}

// New creates a Client. timeout bounds calls without large bodies, idle bounds
// the time in which an upload or a read makes no progress.
func New(baseURL string, timeout, idle time.Duration) *Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 16
	return &Client{
		base:    strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Transport: t},
		timeout: timeout,
		idle:    idle,
	}
}

// Put uploads one stored file into one of the chats of to, by one of its bots. It is not retried. A send limit is a LimitError and the lack
// of a usable target is ErrNoTarget.
func (c *Client) Put(ctx context.Context, to Lists, body io.Reader) (Stored, error) {
	ctx, idle := withIdle(ctx, c.idle)
	defer idle.stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/internal/v1/files?"+to.query(), body)
	if err != nil {
		return Stored{}, fmt.Errorf("build put request: %w", err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	// tgpool refuses a limited upload before it reads the body, so the body waits for its go-ahead.
	req.Header.Set("Expect", "100-continue")
	setRequestID(ctx, req)
	idle.watch(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return Stored{}, unavailable(ctx, "put", cleanErr(err))
	}
	defer resp.Body.Close()
	idle.reset()
	if resp.StatusCode != http.StatusCreated {
		return Stored{}, statusError(ctx, "put", resp)
	}
	var out Stored
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return Stored{}, fmt.Errorf("decode put answer: %w", err)
	}
	return out, nil
}

// Copy forwards a stored file into one of the target chats. It is not retried: a failed forward may have left a
// message. A source that cannot be forwarded from is ErrCannotForward, a source message that is gone is
// ErrNotFound, a send limit is a LimitError and the lack of a usable target is ErrNoTarget.
func (c *Client) Copy(ctx context.Context, r CopyRequest) (Stored, error) {
	payload, err := json.Marshal(r)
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
		return Stored{}, ErrCannotForward
	default:
		return Stored{}, statusError(ctx, "copy", resp)
	}
	var out Stored
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return Stored{}, fmt.Errorf("decode copy answer: %w", err)
	}
	return out, nil
}

// PoolHealth fetches the registered bots, chats and links with their health. It is idempotent and retried.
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
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxPoolHealthBody)).Decode(&out); err != nil {
		return PoolHealth{}, fmt.Errorf("decode pool health: %w", err)
	}
	return out, nil
}

// Capacity returns the wait until an upload through to can be sent, 0 when one can be sent now. It reserves nothing. It is
// idempotent and retried. The lack of a usable target is ErrNoTarget.
func (c *Client) Capacity(ctx context.Context, to Lists) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.request(ctx, http.MethodGet, "capacity", "/internal/v1/capacity?"+to.query(), nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, statusError(ctx, "capacity", resp)
	}
	var out struct {
		RetryAfterMS int64 `json:"retry_after_ms"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&out); err != nil {
		return 0, fmt.Errorf("decode capacity: %w", err)
	}
	return time.Duration(out.RetryAfterMS) * time.Millisecond, nil
}

// ReadRange returns length bytes of the file starting at offset. The caller must
// close the body. A read is retried before its first byte. A send limit is a LimitError.
func (c *Client) ReadRange(ctx context.Context, loc Location, offset, length int64) (io.ReadCloser, error) {
	payload, err := json.Marshal(readRequest{Location: loc, Offset: offset, Length: length})
	if err != nil {
		return nil, fmt.Errorf("encode read request: %w", err)
	}
	ctx, idle := withIdle(ctx, c.idle)
	resp, err := c.post(ctx, "read", "/internal/v1/files/read", payload)
	if err != nil {
		idle.stop()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		err := statusError(ctx, "read", resp)
		resp.Body.Close()
		idle.stop()
		return nil, err
	}
	if resp.ContentLength != length {
		resp.Body.Close()
		idle.stop()
		return nil, ErrLength
	}
	idle.reset()
	return &responseBody{ReadCloser: resp.Body, timer: idle}, nil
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
// answers. It returns the first other answer. A no_target answer is not retried.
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
			if resp.StatusCode == http.StatusServiceUnavailable && errorCode(resp.Body) == codeNoTarget {
				resp.Body.Close()
				return nil, &NoTargetError{RetryAfter: retryAfter(resp)}
			}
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
	case resp.StatusCode == http.StatusTooManyRequests:
		return &LimitError{RetryAfter: max(retryAfter(resp), minLimitWait)}
	case resp.StatusCode == http.StatusServiceUnavailable && errorCode(resp.Body) == codeNoTarget:
		return &NoTargetError{RetryAfter: retryAfter(resp)}
	case resp.StatusCode >= 500:
		return unavailable(ctx, op, fmt.Errorf("status %d", resp.StatusCode))
	default:
		return fmt.Errorf("tgpool %s: unexpected status %d", op, resp.StatusCode)
	}
}

// errorCode reads the code of the error answer; it is empty when the body is not one.
func errorCode(body io.Reader) string {
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(body, maxJSONBody)).Decode(&out); err != nil {
		return ""
	}
	return out.Error.Code
}

// retryAfter reads the Retry-After header in seconds; it is 0 when there is none.
func retryAfter(resp *http.Response) time.Duration {
	seconds, err := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 64)
	if err != nil || seconds < 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

// unavailable logs the cause and returns the error that callers see.
func unavailable(ctx context.Context, op string, cause error) error {
	if errors.Is(context.Cause(ctx), errIdle) {
		cause = errIdle
	}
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
