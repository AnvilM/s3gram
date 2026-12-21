// Package service holds the rules of tgpool: spooling and size limits, location
// validation, error mapping and the deletion queue.
package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"project/tgpool/internal/driver"
	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/registry"
)

// noTargetRetryAfter is the Retry-After of an upload that nothing can take.
const noTargetRetryAfter = time.Minute

// Pinger checks that the database answers.
type Pinger interface {
	Ping(ctx context.Context) error
}

// DeleteQueue keeps accepted deletions until they are carried out.
type DeleteQueue interface {
	Enqueue(ctx context.Context, loc driver.Location) error
}

// Service stores and serves files through a driver.
type Service struct {
	drv          driver.Driver
	db           Pinger
	deletes      DeleteQueue
	tmpDir       string
	maxFileBytes int64
	log          *slog.Logger
}

// New creates a Service. Uploads are spooled in tmpDir.
func New(drv driver.Driver, db Pinger, deletes DeleteQueue, tmpDir string, maxFileBytes int64, log *slog.Logger) *Service {
	return &Service{drv: drv, db: db, deletes: deletes, tmpDir: tmpDir, maxFileBytes: maxFileBytes, log: log}
}

// Stored is a stored file: where it is and how big it is.
type Stored struct {
	Location driver.Location
	Size     int64
}

// Put stores one file in an inbox chat of to, through a bot of to that the registry selects.
func (s *Service) Put(ctx context.Context, body io.Reader, contentLength int64, to driver.Lists) (Stored, error) {
	if err := s.checkSize(contentLength); err != nil {
		return Stored{}, err
	}
	// The slot is taken before the body is read: a limited upload reads and stores nothing.
	pair, err := s.drv.Reserve(to)
	if err != nil {
		return Stored{}, s.mapErr("put", err)
	}
	opts := driver.PutOptions{To: to, Reserved: &pair}
	path, size, err := s.spool(body, contentLength)
	if err != nil {
		return Stored{}, err
	}
	defer os.Remove(path)
	loc, err := s.drv.Put(ctx, path, size, opts)
	if err != nil {
		return Stored{}, s.mapErr("put", err)
	}
	return Stored{Location: loc, Size: size}, nil
}

// CopyRequest asks for a copy of a stored file made by forwarding.
type CopyRequest struct {
	// Source is the file to copy.
	Source driver.Location
	// Size is the size of the source file in bytes; the forwarded file must have the same.
	Size int64
	// BotIDs are the bots that may forward; the caller names them and the list is not empty.
	BotIDs []int64
	// TargetChatIDs are the chats that may receive the copy; the caller names them and the list is not empty.
	TargetChatIDs []int64
}

// Copy forwards a stored file into one of the target chats. It does not move the bytes through tgpool.
func (s *Service) Copy(ctx context.Context, req CopyRequest) (Stored, error) {
	var problems httpx.Problems
	if req.Source.FileID == "" {
		problems.Add("source.file_id", "required")
	}
	if req.Source.ChatID == 0 {
		problems.Add("source.chat_id", "required")
	}
	if req.Source.MessageID <= 0 {
		problems.Add("source.message_id", "must be positive")
	}
	if req.Source.FileUniqueID == "" {
		problems.Add("source.file_unique_id", "required")
	}
	if req.Size <= 0 {
		problems.Add("size", "must be positive")
	}
	if len(req.BotIDs) == 0 {
		problems.Add("bot_ids", "must not be empty")
	}
	for _, id := range req.BotIDs {
		if id == 0 {
			problems.Add("bot_ids", "must not contain zero")
			break
		}
	}
	if len(req.TargetChatIDs) == 0 {
		problems.Add("target_chat_ids", "must not be empty")
	}
	for _, id := range req.TargetChatIDs {
		if id == 0 {
			problems.Add("target_chat_ids", "must not contain zero")
			break
		}
	}
	if err := problems.Err(); err != nil {
		return Stored{}, err
	}
	loc, err := s.drv.Copy(ctx, req.Source, req.Size, driver.Lists{BotIDs: req.BotIDs, ChatIDs: req.TargetChatIDs})
	if err != nil {
		return Stored{}, s.mapErr("copy", err)
	}
	return Stored{Location: loc, Size: req.Size}, nil
}

// checkSize refuses a declared length above the stored file limit.
func (s *Service) checkSize(contentLength int64) error {
	// INV TGP-2: a file above the limit is refused before anything is sent anywhere.
	if contentLength > s.maxFileBytes {
		return httpx.PayloadTooLarge("file is larger than the stored file limit")
	}
	return nil
}

// spool copies the body into a temp file while counting its bytes.
func (s *Service) spool(body io.Reader, contentLength int64) (string, int64, error) {
	f, err := os.CreateTemp(s.tmpDir, "put-*")
	if err != nil {
		return "", 0, fmt.Errorf("create spool file: %w", err)
	}
	path := f.Name()
	n, err := io.Copy(f, io.LimitReader(body, s.maxFileBytes+1))
	if cerr := f.Close(); err == nil && cerr != nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", 0, fmt.Errorf("spool body: %w", err)
	}
	if n > s.maxFileBytes {
		_ = os.Remove(path)
		return "", 0, httpx.PayloadTooLarge("file is larger than the stored file limit")
	}
	if n == 0 {
		_ = os.Remove(path)
		return "", 0, httpx.ValidationFailed(httpx.Problem{Field: "body", Problem: "body is empty"})
	}
	return path, n, nil
}

// primedBody is a body whose first byte was already read.
type primedBody struct {
	io.Reader
	closer io.Closer
}

func (p *primedBody) Close() error { return p.closer.Close() }

// Read returns length bytes of a file from offset; a negative length means up
// to the end. The first byte is read before returning, so a failure before it
// is an ordinary error and a failure after it can only abort the response.
func (s *Service) Read(ctx context.Context, loc driver.Location, offset, length int64) (driver.Stream, error) {
	if err := validateLocation(loc); err != nil {
		return driver.Stream{}, err
	}
	stream, err := s.drv.Read(ctx, loc, offset, length)
	if err != nil {
		return driver.Stream{}, s.mapErr("read", err)
	}
	first := make([]byte, 1)
	if _, err := io.ReadFull(stream.Body, first); err != nil {
		_ = stream.Body.Close()
		if ctx.Err() != nil {
			return driver.Stream{}, ctx.Err()
		}
		return driver.Stream{}, s.mapErr("read", fmt.Errorf("%w: first byte: %w", driver.ErrUnavailable, err))
	}
	body := &primedBody{Reader: io.MultiReader(bytes.NewReader(first), stream.Body), closer: stream.Body}
	return driver.Stream{Body: body, Length: stream.Length}, nil
}

// Delete accepts the deletion of a file: it is recorded and carried out later.
func (s *Service) Delete(ctx context.Context, loc driver.Location) error {
	var problems httpx.Problems
	if loc.ChatID == 0 {
		problems.Add("location.chat_id", "required")
	}
	if loc.MessageID <= 0 {
		problems.Add("location.message_id", "must be positive")
	}
	if err := problems.Err(); err != nil {
		return err
	}
	return s.deletes.Enqueue(ctx, loc)
}

// Health reports whether the database answers and the driver can work.
func (s *Service) Health(ctx context.Context) error {
	if err := s.db.Ping(ctx); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	return s.drv.Health(ctx)
}

func validateLocation(loc driver.Location) error {
	var problems httpx.Problems
	if loc.FileID == "" {
		problems.Add("location.file_id", "required")
	}
	return problems.Err()
}

// mapErr turns a driver error into an API error.
func (s *Service) mapErr(op string, err error) error {
	var le *driver.LimitError
	switch {
	case errors.As(err, &le):
		return httpx.RateLimited(http.StatusTooManyRequests, le.RetryAfter)
	case errors.Is(err, registry.ErrNoTarget):
		return httpx.NoTarget(noTargetRetryAfter)
	case errors.Is(err, driver.ErrNotFound):
		return httpx.NotFound("file not found")
	case errors.Is(err, driver.ErrCannotForward):
		return httpx.Conflict("the file cannot be copied by forwarding", nil)
	case errors.Is(err, driver.ErrOutOfRange):
		return httpx.ValidationFailed(httpx.Problem{Field: "offset", Problem: "offset is at or after the end of the file"})
	case errors.Is(err, driver.ErrUnavailable):
		// INV TGP-14: a failure caused by an unreadable entity answers 503 and is never turned into a missing file.
		s.log.Error("storage unavailable", "op", op, "err", err)
		return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "storage unavailable")
	}
	return fmt.Errorf("%s: %w", op, err)
}
