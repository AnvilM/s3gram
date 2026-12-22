package api

import (
	"errors"
	"log/slog"
	"net/http"

	"project/iam/internal/service"
)

// authMaster answers the auth subrequest of the main server's management routes:
// 200 for the master token, 401 otherwise. The body is always empty.
func (a *handler) authMaster(w http.ResponseWriter, r *http.Request) {
	if a.svc.AuthenticateMaster(r.Header.Get("Authorization")) == service.ReasonNone {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusUnauthorized)
}

// authS3 answers the auth subrequest of the S3 server: 200 with X-Account-Id,
// 401 when the caller could not be authenticated, 403 when the key may not do
// the operation, 500 on any internal failure. The body is always empty.
func (a *handler) authS3(w http.ResponseWriter, r *http.Request) {
	req := service.S3Request{
		Method:        r.Header.Get("X-Original-Method"),
		URI:           r.Header.Get("X-Original-URI"),
		ContentLength: r.Header.Get("X-Original-Content-Length"),
		Host:          r.Host,
		Header:        r.Header,
	}
	account, err := a.svc.AuthenticateS3(r.Context(), req)
	switch {
	case err == nil:
		w.Header().Set("X-Account-Id", account)
		w.WriteHeader(http.StatusOK)
	case errors.Is(err, service.ErrUnauthenticated):
		w.WriteHeader(http.StatusUnauthorized)
	case errors.Is(err, service.ErrForbidden):
		w.WriteHeader(http.StatusForbidden)
	default:
		slog.ErrorContext(r.Context(), "s3 auth failed", "err", err)
		w.WriteHeader(http.StatusInternalServerError)
	}
}
