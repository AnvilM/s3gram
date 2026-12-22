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
	// kind is ErrUnauthenticated or ErrForbidden.
	kind  error
	cause error
}

func (r *Refusal) Error() string { return fmt.Sprintf("%v: %v", r.kind, r.cause) }

// Unwrap lets errors.Is find the kind and the cause of the refusal.
func (r *Refusal) Unwrap() []error { return []error{r.kind, r.cause} }

func unauthenticated(reason Reason, cause error) error {
	return &Refusal{Reason: reason, kind: ErrUnauthenticated, cause: cause}
}

func forbidden(cause error) error {
	return &Refusal{Reason: ReasonPermission, kind: ErrForbidden, cause: cause}
}
