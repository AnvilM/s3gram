// Package api exposes the HTTP API of the recovery service.
package api

import (
	"context"
	"net/http"
	"time"

	"project/recovery/internal/platform/httpx"
	"project/recovery/internal/service"
)

type handler struct {
	svc      *service.Service
	pingWait time.Duration
}

// New builds the recovery HTTP handler.
func New(svc *service.Service) http.Handler {
	a := &handler{svc: svc, pingWait: 3 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Handle(a.healthz))
	mux.HandleFunc("GET /internal/v1/snapshots/last-success", httpx.Handle(a.lastSuccess))
	mux.HandleFunc("POST /admin/v1/recovery/snapshots", httpx.Handle(a.startSnapshot))
	mux.HandleFunc("GET /admin/v1/recovery/snapshots", httpx.Handle(a.listSnapshots))
	mux.HandleFunc("GET /admin/v1/recovery/status", httpx.Handle(a.status))
	mux.Handle("/", httpx.NotFoundHandler())
	return mux
}

func (a *handler) healthz(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), a.pingWait)
	defer cancel()
	if err := a.svc.Health(ctx); err != nil {
		return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "database unavailable")
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}
