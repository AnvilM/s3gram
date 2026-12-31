// Package s3err defines the failures that the S3 endpoint reports: an S3 error
// code, a message and the HTTP status that belongs to the code. The service layer
// returns them and the api layer renders them in one place.
package s3err

import (
	"fmt"
	"net/http"
	"time"
)

// S3 error codes used by the endpoint.
const (
	NoSuchBucket              = "NoSuchBucket"
	NoSuchKey                 = "NoSuchKey"
	BucketAlreadyOwnedByYou   = "BucketAlreadyOwnedByYou"
	BucketNotEmpty            = "BucketNotEmpty"
	InvalidBucketName         = "InvalidBucketName"
	KeyTooLongError           = "KeyTooLongError"
	InvalidArgument           = "InvalidArgument"
	InvalidRange              = "InvalidRange"
	PreconditionFailed        = "PreconditionFailed"
	NotModified               = "NotModified"
	BadDigest                 = "BadDigest"
	InvalidDigest             = "InvalidDigest"
	XAmzContentSHA256Mismatch = "XAmzContentSHA256Mismatch"
	EntityTooLarge            = "EntityTooLarge"
	IncompleteBody            = "IncompleteBody"
	MethodNotAllowed          = "MethodNotAllowed"
	NotImplemented            = "NotImplemented"
	ServiceUnavailable        = "ServiceUnavailable"
	SlowDown                  = "SlowDown"
	InternalError             = "InternalError"
	AccessDenied              = "AccessDenied"
	NoSuchUpload              = "NoSuchUpload"
	InvalidPart               = "InvalidPart"
	InvalidPartOrder          = "InvalidPartOrder"
	InvalidRequest            = "InvalidRequest"
	MalformedXML              = "MalformedXML"
)

var statuses = map[string]int{
	NoSuchBucket:              http.StatusNotFound,
	NoSuchKey:                 http.StatusNotFound,
	BucketAlreadyOwnedByYou:   http.StatusConflict,
	BucketNotEmpty:            http.StatusConflict,
	InvalidBucketName:         http.StatusBadRequest,
	KeyTooLongError:           http.StatusBadRequest,
	InvalidArgument:           http.StatusBadRequest,
	InvalidRange:              http.StatusRequestedRangeNotSatisfiable,
	PreconditionFailed:        http.StatusPreconditionFailed,
	NotModified:               http.StatusNotModified,
	BadDigest:                 http.StatusBadRequest,
	InvalidDigest:             http.StatusBadRequest,
	XAmzContentSHA256Mismatch: http.StatusBadRequest,
	EntityTooLarge:            http.StatusBadRequest,
	IncompleteBody:            http.StatusBadRequest,
	MethodNotAllowed:          http.StatusMethodNotAllowed,
	NotImplemented:            http.StatusNotImplemented,
	ServiceUnavailable:        http.StatusServiceUnavailable,
	SlowDown:                  http.StatusServiceUnavailable,
	InternalError:             http.StatusInternalServerError,
	AccessDenied:              http.StatusForbidden,
	NoSuchUpload:              http.StatusNotFound,
	InvalidPart:               http.StatusBadRequest,
	InvalidPartOrder:          http.StatusBadRequest,
	InvalidRequest:            http.StatusBadRequest,
	MalformedXML:              http.StatusBadRequest,
}

// Error is a failure reported under an S3 error code.
type Error struct {
	Code    string
	Message string
	// RetryAfter, when above zero, is sent as the Retry-After header.
	RetryAfter time.Duration
}

// New returns an Error with the code and message.
func New(code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// Newf returns an Error with a formatted message.
func Newf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Status is the HTTP status of the error's code; an unknown code is 500.
func (e *Error) Status() int {
	if s, ok := statuses[e.Code]; ok {
		return s
	}
	return http.StatusInternalServerError
}

// Unavailable is ServiceUnavailable: the storage behind the catalog cannot be reached.
func Unavailable() *Error {
	return New(ServiceUnavailable, "Reduce your request rate or try again later.")
}

// UnavailableAfter is Unavailable with the wait after which a retry can succeed.
func UnavailableAfter(retryAfter time.Duration) *Error {
	e := Unavailable()
	e.RetryAfter = retryAfter
	return e
}

// SlowDownAfter is SlowDown: the send limits of the storage do not let the request run before retryAfter.
func SlowDownAfter(retryAfter time.Duration) *Error {
	return &Error{Code: SlowDown, Message: "Please reduce your request rate.", RetryAfter: retryAfter}
}

// Denied is AccessDenied: the request carries no caller identity.
func Denied() *Error {
	return New(AccessDenied, "Access Denied")
}

// Internal is InternalError.
func Internal() *Error {
	return New(InternalError, "We encountered an internal error. Please try again.")
}

// Incomplete is IncompleteBody: the body ended before the declared number of bytes.
func Incomplete() *Error {
	return New(IncompleteBody, "You did not provide the number of bytes specified by the Content-Length HTTP header.")
}

// TooLarge is EntityTooLarge: the object is larger than the configured maximum.
func TooLarge() *Error {
	return New(EntityTooLarge, "Your proposed upload exceeds the maximum allowed object size.")
}
