package service

import (
	"errors"
	"time"
)

// minLimitWait is the wait of a LimitError whose limit names none, so that no caller spins.
const minLimitWait = time.Second

var (
	// ErrNotFound reports that there is no such file, or that the source message of a copy is gone.
	ErrNotFound = errors.New("tgpool: file not found")
	// ErrCannotForward reports that no bot can forward the message from its source chat.
	ErrCannotForward = errors.New("tgpool: forwarding is impossible")
	// ErrNoTarget reports that no bot and chat can take the send; the error that carries the wait is a NoTargetError.
	ErrNoTarget = errors.New("tgpool: no target")
	// ErrLength reports a read whose length differs from the requested one.
	ErrLength = errors.New("tgpool: unexpected read length")
)

// LimitError reports that a send limit stands in the way for RetryAfter; nothing was stored.
type LimitError struct{ RetryAfter time.Duration }

func (e *LimitError) Error() string {
	return "tgpool: send limit, retry after " + e.RetryAfter.String()
}

// NoTargetError is ErrNoTarget with the wait after which a send may be tried again.
type NoTargetError struct{ RetryAfter time.Duration }

func (e *NoTargetError) Error() string { return ErrNoTarget.Error() }

// Is makes errors.Is(err, ErrNoTarget) true.
func (e *NoTargetError) Is(target error) bool { return target == ErrNoTarget }
