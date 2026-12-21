package api

import (
	"encoding/xml"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"project/s3/internal/platform/httpx"
	"project/s3/internal/s3err"
)

// upstreamUnavailable is the code of the shared error envelope that a client of
// another service returns when that service cannot be reached.
const upstreamUnavailable = "upstream_unavailable"

// errorDocument is the S3 XML error body.
type errorDocument struct {
	XMLName   xml.Name `xml:"Error"`
	Code      string   `xml:"Code"`
	Message   string   `xml:"Message"`
	Resource  string   `xml:"Resource"`
	RequestID string   `xml:"RequestId"`
}

// writeError renders err as an S3 error answer. It is the only place that
// writes an error document. An unreachable blobstore is ServiceUnavailable; any
// other error that is not an s3err.Error is logged and answered as
// InternalError. NotModified and answers to HEAD have no body.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var se *s3err.Error
	var upstream *httpx.APIError
	switch {
	case errors.As(err, &se):
		if se.Status() >= http.StatusInternalServerError {
			slog.WarnContext(r.Context(), "request failed",
				"method", r.Method, "path", r.URL.Path, "code", se.Code, "message", se.Message)
		}
	case errors.As(err, &upstream) && upstream.Code == upstreamUnavailable:
		slog.WarnContext(r.Context(), "request failed",
			"method", r.Method, "path", r.URL.Path, "code", upstream.Code, "message", upstream.Message)
		se = s3err.Unavailable()
	default:
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		se = s3err.Internal()
	}

	recordOf(r).code = se.Code
	status := se.Status()
	if se.RetryAfter > 0 {
		// Retry-After is in whole seconds, rounded up.
		w.Header().Set("Retry-After", strconv.FormatInt(int64((se.RetryAfter+time.Second-1)/time.Second), 10))
	}
	if status == http.StatusNotModified || r.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	body, mErr := xml.Marshal(errorDocument{
		Code:      se.Code,
		Message:   se.Message,
		Resource:  r.URL.Path,
		RequestID: w.Header().Get("x-amz-request-id"),
	})
	if mErr != nil {
		slog.ErrorContext(r.Context(), "encode error document", "err", mErr)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(body)
}

// writeXML renders v as an XML answer with the status.
func writeXML(w http.ResponseWriter, status int, v any) error {
	body, err := xml.Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(body)
	return nil
}
