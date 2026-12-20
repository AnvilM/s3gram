// Package service holds the rules of tgpool: spooling and size limits, location
// validation, error mapping and best-effort deletion.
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
	"slices"

	"project/tgpool/internal/driver"
	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/registry"
)

// Pinger checks that the database answers.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Service stores and serves files through a driver.
type Service struct {
	drv          driver.Driver
	db           Pinger
	tmpDir       string
	maxFileBytes int64
	log          *slog.Logger
}

// New creates a Service. Uploads are spooled in tmpDir.
func New(drv driver.Driver, db Pinger, tmpDir string, maxFileBytes int64, log *slog.Logger) *Service {
	return &Service{drv: drv, db: db, tmpDir: tmpDir, maxFileBytes: maxFileBytes, log: log}
}

// Stored is a stored file: where it is and how big it is.
type Stored struct {
	Location driver.Location
	Size     int64
}

// Put stores one file in a pair chosen by opts.
func (s *Service) Put(ctx context.Context, body io.Reader, contentLength int64, opts driver.PutOptions) (Stored, error) {
	return s.put(ctx, body, contentLength, func(ctx context.Context, path string, size int64) (driver.Location, error) {
		return s.drv.Put(ctx, path, size, opts)
	})
}

// CopyRequest asks for a copy of a stored file made by forwarding.
type CopyRequest struct {
	// Source is the file to copy.
	Source driver.Location
	// Size is the size of the source file in bytes; the forwarded file must have the same.
	Size int64
	// Pool is the role of the chats that may receive the copy.
	Pool string
	// Avoid lists the pairs of the copies that exist; their chats are never used.
	Avoid []driver.Pair
}

// Copy forwards a stored file into a chat of the pool. It does not move the bytes through tgpool.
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
	registry.ValidateRole(&problems, "pool", req.Pool)
	if err := problems.Err(); err != nil {
		return Stored{}, err
	}
	loc, err := s.drv.Copy(ctx, req.Source, req.Size, req.Pool, req.Avoid)
	if err != nil {
		return Stored{}, s.mapErr("copy", err)
	}
	return Stored{Location: loc, Size: req.Size}, nil
}

// ControlTargets lists the control targets that can take a document now.
func (s *Service) ControlTargets() []driver.ControlTarget {
	return s.drv.ControlTargets()
}

// PutControl stores one file in the control chat chatID, which must be a control target, without pinning it.
func (s *Service) PutControl(ctx context.Context, chatID int64, body io.Reader, contentLength int64) (Stored, error) {
	if !slices.ContainsFunc(s.drv.ControlTargets(), func(t driver.ControlTarget) bool { return t.ChatID == chatID }) {
		return Stored{}, httpx.ValidationFailed(httpx.Problem{Field: "chat_id", Problem: "is not a control target"})
	}
	return s.put(ctx, body, contentLength, func(ctx context.Context, path string, size int64) (driver.Location, error) {
		return s.drv.PutControl(ctx, chatID, path, size)
	})
}

func (s *Service) put(ctx context.Context, body io.Reader, contentLength int64, store func(context.Context, string, int64) (driver.Location, error)) (Stored, error) {
	path, size, err := s.spool(body, contentLength)
	if err != nil {
		return Stored{}, err
	}
	defer os.Remove(path)
	loc, err := store(ctx, path, size)
	if err != nil {
		return Stored{}, s.mapErr("put", err)
	}
	return Stored{Location: loc, Size: size}, nil
}

// spool copies the body into a temp file while counting its bytes.
func (s *Service) spool(body io.Reader, contentLength int64) (string, int64, error) {
	// INV TGP-2: a file above the limit is refused before anything is sent anywhere.
	if contentLength > s.maxFileBytes {
		return "", 0, httpx.PayloadTooLarge("file is larger than the stored file limit")
	}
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
		return driver.Stream{}, s.mapErr("read", fmt.Errorf("%w: first byte: %v", driver.ErrUnavailable, err))
	}
	body := &primedBody{Reader: io.MultiReader(bytes.NewReader(first), stream.Body), closer: stream.Body}
	return driver.Stream{Body: body, Length: stream.Length}, nil
}

// Delete removes a file. A failure is logged and never returned.
func (s *Service) Delete(ctx context.Context, loc driver.Location) error {
	if err := validateLocation(loc); err != nil {
		return err
	}
	// INV TGP-4: deletion is best effort and never fails the caller because of the storage.
	if err := s.drv.Delete(ctx, loc); err != nil {
		s.log.Warn("delete failed", "err", err)
	}
	return nil
}

// Pin marks a control file as the pinned one.
func (s *Service) Pin(ctx context.Context, loc driver.Location) error {
	if err := validateLocation(loc); err != nil {
		return err
	}
	if err := s.drv.Pin(ctx, loc); err != nil {
		return s.mapErr("pin", err)
	}
	return nil
}

// Unpin clears the pin when it names loc.
func (s *Service) Unpin(ctx context.Context, loc driver.Location) error {
	if err := validateLocation(loc); err != nil {
		return err
	}
	if err := s.drv.Unpin(ctx, loc); err != nil {
		return s.mapErr("unpin", err)
	}
	return nil
}

// Pinned looks up the pinned document of every control target; see driver.Driver.
func (s *Service) Pinned(ctx context.Context) ([]driver.PinnedFile, []driver.PinnedFailure) {
	return s.drv.Pinned(ctx)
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
	switch {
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
