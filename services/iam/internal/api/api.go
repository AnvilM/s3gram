// Package api exposes the HTTP API of the iam service.
package api

import (
	"context"
	"net/http"
	"time"

	"project/iam/internal/platform/httpx"
	"project/iam/internal/platform/stats"
	"project/iam/internal/service"
)

type handler struct {
	svc      *service.Service
	recorder *stats.Recorder
	pingWait time.Duration
}

// New builds the iam HTTP handler. The /internal/v1 routes are the auth
// subrequests of the gateway and are never published; the /ctl/v1 routes are
// published by the gateway for the master caller kind.
func New(svc *service.Service, recorder *stats.Recorder) http.Handler {
	a := &handler{svc: svc, recorder: recorder, pingWait: 3 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Handle(a.healthz))
	mux.HandleFunc("GET /internal/v1/auth/master", a.authMaster)
	mux.HandleFunc("GET /internal/v1/auth/s3", a.authS3)

	mux.HandleFunc("POST /ctl/v1/access-keys", httpx.Handle(a.createKey))
	mux.HandleFunc("GET /ctl/v1/access-keys", httpx.Handle(a.listKeys))
	mux.HandleFunc("GET /ctl/v1/access-keys/{id}", httpx.Handle(a.getKey))
	mux.HandleFunc("PATCH /ctl/v1/access-keys/{id}", httpx.Handle(a.patchKey))
	mux.HandleFunc("DELETE /ctl/v1/access-keys/{id}", httpx.Handle(a.deleteKey))
	mux.HandleFunc("GET /ctl/v1/auth/stats", httpx.Handle(a.authStats))
	mux.HandleFunc("GET /ctl/v1/auth/stats/series", httpx.Handle(a.statsSeries))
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
