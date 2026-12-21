package service

import (
	"errors"
	"fmt"
)

// Reason says why a caller was refused; empty for a caller that was allowed.
type Reason string

// The reasons of a refusal.
const (
	ReasonNone         Reason = ""
	ReasonUnknownKey   Reason = "unknown_key"
	ReasonDisabledKey  Reason = "disabled_key"
	ReasonBadSignature Reason = "bad_signature"
	ReasonClockSkew    Reason = "clock_skew"
	ReasonExpired      Reason = "expired"
	ReasonRegion       Reason = "region"
	ReasonPermission   Reason = "permission"
	ReasonMalformed    Reason = "malformed"
	ReasonInternal     Reason = "internal"
)

// Refusal is the error of a caller that was not let through.
type Refusal struct {
	Reason Reason
	// KeyID is the id of the access key of the caller; empty unless that key exists.
	KeyID string
	// kind is ErrUnauthenticated or ErrForbidden.
	kind  error
	cause error
}

func (r *Refusal) Error() string { return fmt.Sprintf("%v: %v", r.kind, r.cause) }

// Unwrap lets errors.Is find the kind and the cause of the refusal.
func (r *Refusal) Unwrap() []error { return []error{r.kind, r.cause} }

func unauthenticated(reason Reason, keyID string, cause error) error {
	return &Refusal{Reason: reason, KeyID: keyID, kind: ErrUnauthenticated, cause: cause}
}

func forbidden(keyID string, cause error) error {
	return &Refusal{Reason: ReasonPermission, KeyID: keyID, kind: ErrForbidden, cause: cause}
}

// RefusalOf returns the reason and the key id of the error of a refused caller. An error that is no Refusal is an
// internal failure.
func RefusalOf(err error) (Reason, string) {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Reason, r.KeyID
	}
	return ReasonInternal, ""
}
