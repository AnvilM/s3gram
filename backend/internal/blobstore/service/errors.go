package service

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrNotFound reports that there is no such blob.
	ErrNotFound = errors.New("blobstore: blob not found")
	// ErrEmpty reports that a write carried no bytes; the blob id is spent.
	ErrEmpty = errors.New("blobstore: empty stream")
	// ErrConflict reports that a blob with the id exists, or that the blob was deleted while it was written.
	ErrConflict = errors.New("blobstore: blob conflict")
	// ErrCorrupted reports that the stored bytes of a blob are missing or fail verification.
	ErrCorrupted = errors.New("blobstore: stored data is corrupted")
	// ErrRange reports a read whose offset is at or after the end of the blob.
	ErrRange = errors.New("blobstore: range is outside the blob")
	// ErrLength reports a read whose length differs from the requested one.
	ErrLength = errors.New("blobstore: unexpected read length")
	// ErrUnavailable reports that the storage cannot serve the call now.
	ErrUnavailable = errors.New("blobstore: storage unavailable")
)

// errBodyRead reports that the stream of a write failed.
var errBodyRead = errors.New("read blob stream")

// LimitError reports that a send limit stands in the way for RetryAfter.
type LimitError struct{ RetryAfter time.Duration }

func (e *LimitError) Error() string {
	return "blobstore: send limit, retry after " + e.RetryAfter.String()
}

// NoTargetError reports that no bot and chat can take a write.
type NoTargetError struct{ RetryAfter time.Duration }

func (e *NoTargetError) Error() string { return "blobstore: no target" }

// callError is the error that a caller of the package sees. The errors of this file and the end of the caller's
// context are kept; any other failure is logged and reported as ErrUnavailable.
func (s *Service) callError(ctx context.Context, op string, err error) error {
	var limit *LimitError
	var none *NoTargetError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &limit), errors.As(err, &none):
		return err
	}
	for _, known := range []error{ErrNotFound, ErrEmpty, ErrConflict, ErrCorrupted, ErrRange, ErrLength, ErrUnavailable, errBodyRead} {
		if errors.Is(err, known) {
			return err
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%w: %w", ctxErr, err)
	}
	s.log.ErrorContext(ctx, "blob call failed", "op", op, "err", err)
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}
