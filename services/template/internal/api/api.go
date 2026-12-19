// Package api exposes the HTTP API of the template service.
package api

import (
	"context"
	"net/http"
	"time"

	"project/template/internal/platform/httpx"
	"project/template/internal/service"
)

type handler struct {
	svc      *service.Service
	pingWait time.Duration
}

// New builds the template HTTP handler.
func New(svc *service.Service) http.Handler {
	a := &handler{svc: svc, pingWait: 3 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Handle(a.healthz))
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
