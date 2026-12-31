package service

import (
	"context"
	"io"
	"time"

	"s3gram/internal/tgpool/driver"
	"s3gram/internal/tgpool/registry"
	tgservice "s3gram/internal/tgpool/service"
)

// Pool is what blobstore needs of tgpool: stored files and the registry with its health. Its errors are those of
// tgpool/service.
type Pool interface {
	Put(ctx context.Context, body io.Reader, size int64, to driver.Lists) (tgservice.Stored, error)
	Copy(ctx context.Context, req tgservice.CopyRequest) (tgservice.Stored, error)
	ReadRange(ctx context.Context, loc driver.Location, offset, length int64) (io.ReadCloser, error)
	Delete(ctx context.Context, loc driver.Location) error
	Capacity(to driver.Lists) (time.Duration, error)
	PoolHealth() registry.PoolHealth
}
