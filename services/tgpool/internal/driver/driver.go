// Package driver defines the storage interface served by tgpool and the types
// shared by the code that implements and uses it.
package driver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

// Location identifies one stored file. Callers keep it and hand it back to read
// or delete the file.
type Location struct {
	BotID        int64  `json:"bot_id"`
	ChatID       int64  `json:"chat_id"`
	MessageID    int64  `json:"message_id"`
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
}

// Pair is a (bot, chat) combination a file is sent through.
type Pair struct {
	BotID  int64
	ChatID int64
}

var (
	// ErrNotFound reports that the file does not exist.
	ErrNotFound = errors.New("file not found")
	// ErrOutOfRange reports an offset at or after the end of the file.
	ErrOutOfRange = errors.New("offset is at or after the end of the file")
	// ErrUnavailable reports that the storage failed after all retries.
	ErrUnavailable = errors.New("storage unavailable")
)

// Stream is the answer of Read: Length bytes that follow from Body.
type Stream struct {
	Body   io.ReadCloser
	Length int64
}

// Driver stores and serves stored files. Files are given as paths of local
// spool files so that every attempt of an upload can reopen its source.
type Driver interface {
	// Put stores the file at path. exclude lists pairs to avoid when another pair exists.
	Put(ctx context.Context, path string, size int64, exclude []Pair) (Location, error)
	// PutControl stores the file in the control chat without pinning it.
	PutControl(ctx context.Context, path string, size int64) (Location, error)
	// Read returns Length bytes of the file starting at offset. A negative length
	// means up to the end; a length beyond the end is clamped.
	Read(ctx context.Context, loc Location, offset, length int64) (Stream, error)
	// Delete removes the file.
	Delete(ctx context.Context, loc Location) error
	// Pin marks a control file as the pinned one.
	Pin(ctx context.Context, loc Location) error
	// Unpin clears the pin when it names loc.
	Unpin(ctx context.Context, loc Location) error
	// Pinned returns the most recently pinned control file and its size.
	Pinned(ctx context.Context) (Location, int64, error)
	// Health checks what the driver needs to work.
	Health(ctx context.Context) error
}

// RandomName returns 32 random lower-case hex characters.
func RandomName() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random name: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
