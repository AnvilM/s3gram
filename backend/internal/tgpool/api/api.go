// Package api exposes the management routes of tgpool.
package api

import (
	"s3gram/internal/tgpool/cache"
	"s3gram/internal/tgpool/service"
)

// maxJSONBody bounds the JSON bodies of the API.
const maxJSONBody = 16 << 10

// CacheReader reads the use of the download cache.
type CacheReader interface {
	CacheUsage() (cache.Usage, error)
}

// Handler serves the management routes of the pool registry.
type Handler struct {
	ctl   *service.Control
	cache CacheReader
}

// New creates a Handler.
func New(ctl *service.Control, cache CacheReader) *Handler {
	return &Handler{ctl: ctl, cache: cache}
}
