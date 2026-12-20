package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// WriteJSON serialises v and writes it with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		slog.Error("encode response", "err", err)
		status = http.StatusInternalServerError
		body = []byte(`{"error":{"code":"internal","message":"internal error","details":{}}}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// WriteNoContent writes 204 without a body.
func WriteNoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}

// DecodeJSON decodes a single JSON value from the request body into dst.
// Unknown fields are rejected (422), the body size is limited by maxBytes (413),
// malformed JSON is 400.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return decodeError(err)
	}
	if _, err := dec.Token(); err != io.EOF {
		if err != nil {
			return decodeError(err)
		}
		return BadRequest("request body must contain a single JSON value")
	}
	return nil
}

func decodeError(err error) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return PayloadTooLarge("request body too large")
	}
	if errors.Is(err, io.EOF) {
		return BadRequest("empty request body")
	}
	var syn *json.SyntaxError
	if errors.As(err, &syn) || errors.Is(err, io.ErrUnexpectedEOF) {
		return BadRequest("malformed JSON")
	}
	var ute *json.UnmarshalTypeError
	if errors.As(err, &ute) {
		return ValidationFailed(Problem{
			Field:   ute.Field,
			Problem: fmt.Sprintf("expected %s, got %s", ute.Type, ute.Value),
		})
	}
	const unknownPrefix = "json: unknown field "
	if msg := err.Error(); strings.HasPrefix(msg, unknownPrefix) {
		name := strings.Trim(strings.TrimPrefix(msg, unknownPrefix), `"`)
		return ValidationFailed(Problem{Field: name, Problem: "unknown field"})
	}
	return BadRequest("invalid JSON")
}

// PathUUID reads a path parameter that must be a canonical UUID.
// A malformed value yields 404 not_found.
func PathUUID(r *http.Request, name string) (uuid.UUID, error) {
	s := r.PathValue(name)
	if len(s) != 36 {
		return uuid.Nil, NotFound("not found")
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, NotFound("not found")
	}
	return id, nil
}
