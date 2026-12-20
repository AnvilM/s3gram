// Package unseal opens whole chunk files held in memory: the parts of a snapshot and its manifest.
package unseal

import (
	"bytes"
	"fmt"
	"io"

	"github.com/google/uuid"

	"project/recovery/internal/sealed"
)

// streamIDOffset is the position of the stream id inside the 33-byte chunk file header.
const streamIDOffset = 5

// PlaintextSize returns the plaintext size of a chunk file of storedSize bytes.
func PlaintextSize(storedSize int64) (int64, error) {
	body := storedSize - sealed.HeaderSize
	if body <= sealed.TagSize {
		return 0, fmt.Errorf("%w: stored size %d is too small", sealed.ErrCorrupt, storedSize)
	}
	frames := (body + sealed.FrameSize + sealed.TagSize - 1) / (sealed.FrameSize + sealed.TagSize)
	plaintext := body - frames*sealed.TagSize
	if plaintext <= 0 || sealed.StoredSize(plaintext) != storedSize {
		return 0, fmt.Errorf("%w: stored size %d is not that of a chunk", sealed.ErrCorrupt, storedSize)
	}
	return plaintext, nil
}

// StreamID returns the stream id written in the header of a chunk file.
func StreamID(stored []byte) (uuid.UUID, error) {
	if len(stored) < sealed.HeaderSize {
		return uuid.Nil, fmt.Errorf("%w: short header", sealed.ErrCorrupt)
	}
	id, err := uuid.FromBytes(stored[streamIDOffset : streamIDOffset+16])
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: stream id", sealed.ErrCorrupt)
	}
	return id, nil
}

// Open verifies the chunk file stored, which must belong to stream and index and hold plaintextSize bytes,
// and writes its plaintext to dst frame by frame. A frame that fails verification is never written;
// on an error dst may hold the verified frames before it, and the caller discards it.
func Open(key []byte, stream uuid.UUID, index uint32, plaintextSize int64, stored []byte, dst io.Writer) error {
	if int64(len(stored)) != sealed.StoredSize(plaintextSize) {
		return fmt.Errorf("%w: stored size %d, expected %d", sealed.ErrCorrupt, len(stored), sealed.StoredSize(plaintextSize))
	}
	plan, err := sealed.PlanRange(plaintextSize, 0, plaintextSize)
	if err != nil {
		return fmt.Errorf("plan chunk: %w", err)
	}
	frames, err := sealed.NewFrameReader(key, stored[:sealed.HeaderSize], stream, index, plaintextSize, plan,
		bytes.NewReader(stored[sealed.HeaderSize:]))
	if err != nil {
		return err
	}
	n, err := io.Copy(dst, frames)
	if err != nil {
		return err
	}
	if n != plaintextSize {
		return fmt.Errorf("%w: plaintext size %d, expected %d", sealed.ErrCorrupt, n, plaintextSize)
	}
	return nil
}
