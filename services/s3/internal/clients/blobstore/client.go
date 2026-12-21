// Package blobstore is the client of the blobstore service: write a blob, read
// a byte range of it, delete it, and ask when a write can be sent.
package blobstore

import (
	"context"
	"encoding/hex"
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

	"github.com/google/uuid"

	"project/s3/internal/platform/httpx"
)

const (
	// retries is the number of extra attempts of an idempotent call.
	retries      = 2
	retryBackoff = 200 * time.Millisecond
	// maxJSONBody bounds the JSON answers of blobstore.
	maxJSONBody = 64 << 10
	// corruptedCode is the error code of a blob whose stored bytes fail verification.
	corruptedCode = "data_corrupted"
	// rateLimitedCode is the error code of a call that a send limit stands in the way of.
	rateLimitedCode = "rate_limited"
	// noTargetCode is the error code of a write that nothing can take.
	noTargetCode = "no_target"
	// minLimitWait is the wait of a limit answer that names none, so that no caller spins.
	minLimitWait = time.Second

	md5Size    = 16
	sha256Size = 32
)

var (
	// ErrNotFound reports that blobstore has no such blob.
	ErrNotFound = errors.New("blobstore: blob not found")
	// ErrEmpty reports that a write carried no bytes; the blob id is spent.
	ErrEmpty = errors.New("blobstore: empty stream")
	// ErrConflict reports that a blob with the id already exists.
	ErrConflict = errors.New("blobstore: blob already exists")
	// ErrCorrupted reports that the stored bytes of a blob are missing or fail verification.
	ErrCorrupted = errors.New("blobstore: stored data is corrupted")
	// ErrRange reports a read whose offset is at or after the end of the blob.
	ErrRange = errors.New("blobstore: range is outside the blob")
	// ErrLength reports a read answer whose length differs from the requested one.
	ErrLength = errors.New("blobstore: unexpected read length")
)

// LimitError reports that a send limit stands in the way for RetryAfter.
type LimitError struct{ RetryAfter time.Duration }

func (e *LimitError) Error() string {
	return "blobstore: send limit, retry after " + e.RetryAfter.String()
}

// NoTargetError reports that no bot and chat can take a write.
type NoTargetError struct{ RetryAfter time.Duration }

func (e *NoTargetError) Error() string { return "blobstore: no target" }

// Stored is the answer of Put: the size and the hashes of the plaintext that was written.
type Stored struct {
	Size   int64
	MD5    []byte
	SHA256 []byte
}

type putAnswer struct {
	ID     string `json:"id"`
	Size   int64  `json:"size"`
	MD5    string `json:"md5"`
	SHA256 string `json:"sha256"`
}

// Client calls blobstore.
type Client struct {
	base    string
	http    *http.Client
	timeout time.Duration
	idle    time.Duration
}

// New creates a Client. timeout bounds calls without large bodies, idle bounds
// the time in which a write or a read makes no progress.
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

// bucketQuery is the query that names the bucket of a write.
func bucketQuery(bucket string) string {
	return url.Values{"bucket": {bucket}}.Encode()
}

func (c *Client) blobURL(id uuid.UUID) string {
	return c.base + "/internal/v1/blobs/" + id.String()
}

// Put streams body to blobstore as the blob id of a bucket. The length may be unknown. It
// is not retried: the body cannot be replayed.
func (c *Client) Put(ctx context.Context, bucket string, id uuid.UUID, body io.Reader) (Stored, error) {
	ctx, idle := withIdle(ctx, c.idle)
	defer idle.stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.blobURL(id)+"?"+bucketQuery(bucket), body)
	if err != nil {
		return Stored{}, fmt.Errorf("build put request: %w", err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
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
	var ans putAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&ans); err != nil {
		return Stored{}, fmt.Errorf("decode put answer: %w", err)
	}
	md5sum, err := hex.DecodeString(ans.MD5)
	if err != nil || len(md5sum) != md5Size {
		return Stored{}, errors.New("blobstore put: malformed MD5 in the answer")
	}
	sha, err := hex.DecodeString(ans.SHA256)
	if err != nil || len(sha) != sha256Size {
		return Stored{}, errors.New("blobstore put: malformed SHA-256 in the answer")
	}
	return Stored{Size: ans.Size, MD5: md5sum, SHA256: sha}, nil
}

// Capacity returns the wait until a new write into a bucket can be sent, 0 when it can be sent now. It reserves
// nothing. It is idempotent and retried. When nothing can take a write the error is a NoTargetError.
func (c *Client) Capacity(ctx context.Context, bucket string) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.do(ctx, "capacity", http.MethodGet, c.base+"/internal/v1/capacity?"+bucketQuery(bucket))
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

// Read returns length bytes of the blob starting at offset. The caller must
// close the body. A read is retried before its first byte. A send limit is a
// LimitError and is not retried.
func (c *Client) Read(ctx context.Context, id uuid.UUID, offset, length int64) (io.ReadCloser, error) {
	q := url.Values{}
	q.Set("offset", strconv.FormatInt(offset, 10))
	q.Set("length", strconv.FormatInt(length, 10))

	ctx, idle := withIdle(ctx, c.idle)
	resp, err := c.do(ctx, "read", http.MethodGet, c.blobURL(id)+"?"+q.Encode())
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

// Delete removes a blob. It is idempotent and retried.
func (c *Client) Delete(ctx context.Context, id uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, err := c.do(ctx, "delete", http.MethodDelete, c.blobURL(id))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return statusError(ctx, "delete", resp)
	}
	return nil
}

// do sends a request without a body and retries connection errors and
// 502/503/504 answers. It returns the first other answer; the caller closes its
// body. A corrupted blob, a send limit and a missing target are reported at
// once, they are not retried.
func (c *Client) do(ctx context.Context, op, method, target string) (*http.Response, error) {
	var last error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, retryBackoff); err != nil {
				break
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, target, nil)
		if err != nil {
			return nil, fmt.Errorf("build %s request: %w", op, err)
		}
		setRequestID(ctx, req)
		resp, err := c.http.Do(req)
		if err != nil {
			last = cleanErr(err)
			continue
		}
		switch resp.StatusCode {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			code := errorCode(resp)
			if resp.StatusCode == http.StatusBadGateway && code == corruptedCode {
				return nil, ErrCorrupted
			}
			if err := limitError(resp, code); err != nil {
				return nil, err
			}
			last = fmt.Errorf("status %d", resp.StatusCode)
			continue
		}
		return resp, nil
	}
	return nil, unavailable(ctx, op, last)
}

// errorCode reads the error code of a JSON error answer and closes the body.
func errorCode(resp *http.Response) string {
	defer resp.Body.Close()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody)).Decode(&body); err != nil {
		return ""
	}
	return body.Error.Code
}

// limitError returns the error of a 503 answer that names a send limit or a missing target, and nil for any other.
func limitError(resp *http.Response, code string) error {
	if resp.StatusCode != http.StatusServiceUnavailable {
		return nil
	}
	var wait time.Duration
	if seconds, err := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 64); err == nil && seconds > 0 {
		wait = time.Duration(seconds) * time.Second
	}
	switch code {
	case rateLimitedCode:
		return &LimitError{RetryAfter: max(wait, minLimitWait)}
	case noTargetCode:
		return &NoTargetError{RetryAfter: wait}
	}
	return nil
}

// statusError turns an unexpected answer into an error.
func statusError(ctx context.Context, op string, resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusConflict:
		return ErrConflict
	case resp.StatusCode == http.StatusUnprocessableEntity && op == "put":
		return ErrEmpty
	case resp.StatusCode == http.StatusUnprocessableEntity:
		return ErrRange
	case resp.StatusCode == http.StatusBadGateway && errorCode(resp) == corruptedCode:
		return ErrCorrupted
	case resp.StatusCode == http.StatusServiceUnavailable:
		if err := limitError(resp, errorCode(resp)); err != nil {
			return err
		}
		return unavailable(ctx, op, fmt.Errorf("status %d", resp.StatusCode))
	case resp.StatusCode >= 500:
		return unavailable(ctx, op, fmt.Errorf("status %d", resp.StatusCode))
	default:
		return fmt.Errorf("blobstore %s: unexpected status %d", op, resp.StatusCode)
	}
}

// unavailable logs the cause and returns the error that callers see.
func unavailable(ctx context.Context, op string, cause error) error {
	if errors.Is(context.Cause(ctx), errIdle) {
		cause = errIdle
	}
	slog.WarnContext(ctx, "blobstore call failed", "op", op, "err", cause)
	return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "blob storage unavailable")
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
