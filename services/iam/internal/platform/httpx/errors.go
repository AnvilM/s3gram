package httpx

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

// errorBody is the JSON error envelope used by every service.
type errorBody struct {
	Error errorInner `json:"error"`
}

type errorInner struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details"`
}

// Problem describes one validation problem.
type Problem struct {
	Field   string `json:"field"`
	Problem string `json:"problem"`
}

// Problems accumulates validation problems.
type Problems []Problem

// Add appends a problem.
func (p *Problems) Add(field, problem string) {
	*p = append(*p, Problem{Field: field, Problem: problem})
}

// Addf appends a problem with a formatted description.
func (p *Problems) Addf(field, format string, args ...any) {
	p.Add(field, fmt.Sprintf(format, args...))
}

// Err returns nil when there are no problems, otherwise a 422 validation_failed error.
func (p Problems) Err() error {
	if len(p) == 0 {
		return nil
	}
	return ValidationFailed(p...)
}

// APIError is an error that maps directly to an HTTP response.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details any
	// RetryAfter, when above zero, is sent as the Retry-After header.
	RetryAfter time.Duration
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

// BadRequest is 400 bad_request.
func BadRequest(message string) *APIError {
	return &APIError{Status: http.StatusBadRequest, Code: "bad_request", Message: message}
}

// Unauthorized is 401 unauthorized.
func Unauthorized(message string) *APIError {
	return &APIError{Status: http.StatusUnauthorized, Code: "unauthorized", Message: message}
}

// Forbidden is 403 forbidden.
func Forbidden(message string) *APIError {
	return &APIError{Status: http.StatusForbidden, Code: "forbidden", Message: message}
}

// NotFound is 404 not_found.
func NotFound(message string) *APIError {
	return &APIError{Status: http.StatusNotFound, Code: "not_found", Message: message}
}

// Conflict is 409 conflict. details may be nil.
func Conflict(message string, details any) *APIError {
	return &APIError{Status: http.StatusConflict, Code: "conflict", Message: message, Details: details}
}

// PayloadTooLarge is 413 payload_too_large.
func PayloadTooLarge(message string) *APIError {
	return &APIError{Status: http.StatusRequestEntityTooLarge, Code: "payload_too_large", Message: message}
}

// ValidationFailed is 422 validation_failed; details is the list of problems.
func ValidationFailed(problems ...Problem) *APIError {
	list := make([]Problem, len(problems))
	copy(list, problems)
	return &APIError{
		Status:  http.StatusUnprocessableEntity,
		Code:    "validation_failed",
		Message: "validation failed",
		Details: list,
	}
}

// ValidationFailedDetails is 422 validation_failed with caller-built details
// (for example a list of {index, field, problem}).
func ValidationFailedDetails(details any) *APIError {
	return &APIError{
		Status:  http.StatusUnprocessableEntity,
		Code:    "validation_failed",
		Message: "validation failed",
		Details: details,
	}
}

// NotFoundDetails is 404 not_found with details.
func NotFoundDetails(message string, details any) *APIError {
	return &APIError{Status: http.StatusNotFound, Code: "not_found", Message: message, Details: details}
}

// Internal is 500 internal.
func Internal() *APIError {
	return &APIError{Status: http.StatusInternalServerError, Code: "internal", Message: "internal error"}
}

// UpstreamUnavailable is 502/503/504 upstream_unavailable (anything else becomes 502).
func UpstreamUnavailable(status int, message string) *APIError {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
	default:
		status = http.StatusBadGateway
	}
	return &APIError{Status: status, Code: "upstream_unavailable", Message: message}
}

// RateLimited is rate_limited: a send limit stands in the way for retryAfter.
func RateLimited(status int, retryAfter time.Duration) *APIError {
	return &APIError{Status: status, Code: "rate_limited", Message: "rate limited", RetryAfter: retryAfter}
}

// NoTarget is 503 no_target: nothing can take the upload.
func NoTarget(retryAfter time.Duration) *APIError {
	return &APIError{Status: http.StatusServiceUnavailable, Code: "no_target", Message: "no target", RetryAfter: retryAfter}
}

// WriteError writes err as a JSON error response. Errors that are not *APIError
// are logged and reported as 500 internal.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *APIError
	switch {
	case errors.As(err, &apiErr):
		if apiErr.Status >= 500 {
			slog.ErrorContext(r.Context(), "request failed",
				"method", r.Method, "path", r.URL.Path, "code", apiErr.Code, "message", apiErr.Message)
		}
	default:
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			apiErr = PayloadTooLarge("request body too large")
		} else {
			slog.ErrorContext(r.Context(), "internal error",
				"method", r.Method, "path", r.URL.Path, "err", err)
			apiErr = Internal()
		}
	}
	details := apiErr.Details
	if details == nil {
		details = map[string]any{}
	}
	if apiErr.RetryAfter > 0 {
		// Retry-After is in whole seconds, rounded up.
		seconds := int64((apiErr.RetryAfter + time.Second - 1) / time.Second)
		w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	}
	WriteJSON(w, apiErr.Status, errorBody{Error: errorInner{
		Code:    apiErr.Code,
		Message: apiErr.Message,
		Details: details,
	}})
}

// HandlerFunc is an http handler that returns an error to be rendered by WriteError.
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Handle adapts a HandlerFunc to http.HandlerFunc.
func Handle(h HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			WriteError(w, r, err)
		}
	}
}

// NotFoundHandler answers every request with 404 not_found in the standard format.
func NotFoundHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, NotFound("not found"))
	})
}
