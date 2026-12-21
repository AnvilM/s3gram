package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// verifiedStream is the source of a resend: a whole stored file read through tgpool at a limited rate, whose chunk ranges are hashed
// against their recorded SHA-256 as the bytes pass. It handles ciphertext only.
type verifiedStream struct {
	r    io.Reader
	body io.ReadCloser
	v    *verifier
	// readErr is the first error of the source, other than the end of the stream.
	readErr error
}

// openVerified opens the stored file at loc, size bytes long, for streaming.
func openVerified(ctx context.Context, tg *tgpool.Client, loc repo.Location, size int64, chunks []repo.GroupChunk, bytesPerSecond int64) (*verifiedStream, error) {
	body, err := tg.ReadRange(ctx, toTG(loc), 0, size)
	if err != nil {
		return nil, err
	}
	v := newVerifier(size, chunks)
	return &verifiedStream{r: io.TeeReader(newThrottle(ctx, body, bytesPerSecond), v), body: body, v: v}, nil
}

// Read implements io.Reader.
func (s *verifiedStream) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && err != io.EOF && s.readErr == nil {
		s.readErr = err
	}
	return n, err
}

// Close releases the stream.
func (s *verifiedStream) Close() error { return s.body.Close() }

// result reports the first chunk that did not match, or a stream of the wrong length; call it after the end.
func (s *verifiedStream) result() error { return s.v.result() }

// verifier hashes the chunk ranges of a stored file as its bytes pass through
// Write, without buffering them. Bytes outside every chunk range are counted only.
type verifier struct {
	size   int64
	chunks []repo.GroupChunk
	next   int
	pos    int64
	h      hash.Hash
	fault  error
}

func newVerifier(size int64, chunks []repo.GroupChunk) *verifier {
	return &verifier{size: size, chunks: chunks, h: sha256.New()}
}

// Write implements io.Writer; it never fails.
func (v *verifier) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if v.next >= len(v.chunks) {
			v.pos += int64(len(p))
			break
		}
		c := v.chunks[v.next]
		if v.pos < c.Offset {
			skip := min(int64(len(p)), c.Offset-v.pos)
			v.pos += skip
			p = p[skip:]
			continue
		}
		take := min(int64(len(p)), c.Offset+c.Size-v.pos)
		v.h.Write(p[:take])
		v.pos += take
		p = p[take:]
		if v.pos == c.Offset+c.Size {
			if v.fault == nil && !bytes.Equal(v.h.Sum(nil), c.CiphertextSHA256) {
				v.fault = fmt.Errorf("chunk %d of blob %s does not match its hash", c.Index, c.BlobID)
			}
			v.h.Reset()
			v.next++
		}
	}
	return n, nil
}

// result reports the first chunk that did not match, or a stream of the wrong length.
func (v *verifier) result() error {
	switch {
	case v.fault != nil:
		return v.fault
	case v.pos != v.size:
		return fmt.Errorf("the file has %d bytes, expected %d", v.pos, v.size)
	case v.next < len(v.chunks):
		return fmt.Errorf("chunk %d of blob %s lies beyond the end of the file", v.chunks[v.next].Index, v.chunks[v.next].BlobID)
	}
	return nil
}

// throttle limits the rate at which a stream is read.
type throttle struct {
	ctx   context.Context
	r     io.Reader
	rate  int64
	start time.Time
	n     int64
}

func newThrottle(ctx context.Context, r io.Reader, bytesPerSecond int64) *throttle {
	return &throttle{ctx: ctx, r: r, rate: bytesPerSecond, start: time.Now()}
}

func (t *throttle) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.n += int64(n)
	if due := t.start.Add(time.Duration(t.n) * time.Second / time.Duration(t.rate)); time.Until(due) > 0 {
		timer := time.NewTimer(time.Until(due))
		select {
		case <-t.ctx.Done():
			timer.Stop()
			return n, t.ctx.Err()
		case <-timer.C:
		}
	}
	return n, err
}
