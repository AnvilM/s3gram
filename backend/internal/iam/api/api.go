// Package api exposes the HTTP routes of iam.
package api

import (
	"net/http"

	"s3gram/internal/iam/service"
	"s3gram/internal/platform/httpx"
)

// Handler serves the routes of iam.
type Handler struct {
	svc *service.Service
}

// New creates a Handler.
func New(svc *service.Service) *Handler {
	return &Handler{svc: svc}
}

// Register adds the routes. The /internal/v1 routes are the auth subrequests of the gateway and are never
// published; the /ctl/v1 routes are published by the gateway for the master caller kind.
func (a *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /internal/v1/auth/master", a.authMaster)
	mux.HandleFunc("GET /internal/v1/auth/s3", a.authS3)

	mux.HandleFunc("POST /ctl/v1/iam/access-keys", httpx.Handle(a.createKey))
	mux.HandleFunc("GET /ctl/v1/iam/access-keys", httpx.Handle(a.listKeys))
	mux.HandleFunc("GET /ctl/v1/iam/access-keys/{id}", httpx.Handle(a.getKey))
	mux.HandleFunc("PATCH /ctl/v1/iam/access-keys/{id}", httpx.Handle(a.patchKey))
	mux.HandleFunc("DELETE /ctl/v1/iam/access-keys/{id}", httpx.Handle(a.deleteKey))
}
