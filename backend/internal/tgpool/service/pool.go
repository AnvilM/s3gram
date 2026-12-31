package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"s3gram/internal/tgpool/driver"
	"s3gram/internal/tgpool/registry"
)

// Local is the face of the package for the code of other domains: it serves stored files and describes the pool.
type Local struct {
	svc *Service
	ctl *Control
}

// NewLocal creates a Local over svc and ctl.
func NewLocal(svc *Service, ctl *Control) *Local { return &Local{svc: svc, ctl: ctl} }

// Put is Service.Put.
func (l *Local) Put(ctx context.Context, body io.Reader, size int64, to driver.Lists) (Stored, error) {
	return l.svc.Put(ctx, body, size, to)
}

// Copy is Service.Copy.
func (l *Local) Copy(ctx context.Context, req CopyRequest) (Stored, error) {
	return l.svc.Copy(ctx, req)
}

// ReadRange returns length bytes of the file starting at offset, or the rest of the file when length is -1. The
// caller closes the body. A stream that is shorter or longer than that ends in ErrLength, never in io.EOF.
func (l *Local) ReadRange(ctx context.Context, loc driver.Location, offset, length int64) (io.ReadCloser, error) {
	if offset < 0 || length == 0 || length < -1 {
		return nil, fmt.Errorf("invalid range: offset %d, length %d", offset, length)
	}
	stream, err := l.svc.Read(ctx, loc, offset, length)
	if err != nil {
		return nil, err
	}
	if length >= 0 && stream.Length != length {
		_ = stream.Body.Close()
		return nil, ErrLength
	}
	// INV TGP-9: a read yields exactly its length or an error.
	return &exactBody{body: stream.Body, left: stream.Length}, nil
}

// Delete is Service.Delete.
func (l *Local) Delete(ctx context.Context, loc driver.Location) error { return l.svc.Delete(ctx, loc) }

// Capacity is Control.Capacity.
func (l *Local) Capacity(to driver.Lists) (time.Duration, error) { return l.ctl.Capacity(to) }

// PoolHealth is Control.PoolHealth.
func (l *Local) PoolHealth() registry.PoolHealth { return l.ctl.PoolHealth() }

// exactBody is a body that owes left bytes.
type exactBody struct {
	body io.ReadCloser
	left int64
}

func (b *exactBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	b.left -= int64(n)
	switch {
	case b.left < 0:
		return 0, ErrLength
	case b.left > 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)):
		return n, ErrLength
	}
	return n, err
}

func (b *exactBody) Close() error { return b.body.Close() }
