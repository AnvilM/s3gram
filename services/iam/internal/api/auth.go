package api

import (
	"errors"
	"log/slog"
	"net/http"

	"project/iam/internal/platform/stats"
	"project/iam/internal/service"
)

// authMaster answers the auth subrequest of the main server's management routes:
// 200 for the master token, 401 otherwise. The body is always empty.
func (a *handler) authMaster(w http.ResponseWriter, r *http.Request) {
	reason := a.svc.AuthenticateMaster(r.Header.Get("Authorization"))
	if reason == service.ReasonNone {
		a.decided(kindMaster, outcomeAllowed, reason, "")
		w.WriteHeader(http.StatusOK)
		return
	}
	a.decided(kindMaster, outcomeUnauthenticated, reason, "")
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
	kind := kindS3
	if req.Presigned() {
		kind = kindPresigned
	}
	account, err := a.svc.AuthenticateS3(r.Context(), req)
	outcome, reason, keyID := outcomeAllowed, service.ReasonNone, account
	if err != nil {
		reason, keyID = service.RefusalOf(err)
		switch {
		case errors.Is(err, service.ErrUnauthenticated):
			outcome = outcomeUnauthenticated
		case errors.Is(err, service.ErrForbidden):
			outcome = outcomeForbidden
		default:
			outcome = outcomeError
		}
	}
	a.decided(kind, outcome, reason, keyID)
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

// The caller kinds and outcomes of the counted decisions.
const (
	kindS3        = "s3"
	kindPresigned = "presigned"
	kindMaster    = "master"

	outcomeAllowed         = "allowed"
	outcomeUnauthenticated = "unauthenticated"
	outcomeForbidden       = "forbidden"
	outcomeError           = "error"
)

// decided counts one authentication decision.
func (a *handler) decided(kind, outcome string, reason service.Reason, keyID string) {
	// INV IAM-9: a record does no I/O and returns no error.
	a.recorder.Record(service.AuthDecisions, stats.Entry{
		Dimensions: []string{kind, outcome, string(reason), keyID},
		Counters:   []int64{1},
	})
}
