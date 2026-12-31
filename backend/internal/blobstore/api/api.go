// Package api exposes the management routes of blobstore.
package api

import (
	"net/http"

	"s3gram/internal/blobstore/service"
	"s3gram/internal/platform/httpx"
)

// Handler serves the management routes of the storage.
type Handler struct {
	svc       *service.Service
	placement *service.PoolHealth
}

// New creates a Handler.
func New(svc *service.Service, placement *service.PoolHealth) *Handler {
	return &Handler{svc: svc, placement: placement}
}

// Register adds the management routes under /ctl/v1/storage.
func (a *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /ctl/v1/storage/placement", httpx.Handle(a.getPlacement))
	mux.HandleFunc("PUT /ctl/v1/storage/placement", httpx.Handle(a.putPlacement))
	mux.HandleFunc("GET /ctl/v1/storage/warnings", httpx.Handle(a.listWarnings))
	a.storageRoutes(mux)
}
