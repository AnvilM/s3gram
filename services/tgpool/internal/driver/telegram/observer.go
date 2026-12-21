package telegram

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// Events that the driver reports besides Bot API attempts.
const (
	// eventLimitRefused is a request that a send limit refused without asking Telegram.
	eventLimitRefused = "limit_refused"
	// eventNoTarget is a send that no pair could take.
	eventNoTarget = "no_target"
	// eventBytesServed counts the bytes of the files that were read through the driver.
	eventBytesServed = "bytes_served"
)

// Outcomes of a Bot API attempt.
const (
	outcomeOK           = "ok"
	outcomeRateLimited  = "rate_limited"
	outcomeTransient    = "transient"
	outcomePermanent    = "permanent"
	outcomeRequestError = "request_error"
	outcomeSourceGone   = "source_gone"
	outcomeCancelled    = "cancelled"
)

// opNames are the names of the operations in the reports.
var opNames = map[string]string{
	opSend:       "send",
	opForward:    "forward",
	opGetFile:    "get_file",
	opDownload:   "download",
	opDelete:     "delete",
	opChatMember: "get_chat_member",
	opGetMe:      "get_me",
}

// Call describes one Bot API attempt. It never holds a token.
type Call struct {
	BotID int64
	// ChatID is 0 for a call that is about no chat.
	ChatID  int64
	Op      string
	Outcome string
	// Bytes is what the attempt moved.
	Bytes      int64
	RetryAfter time.Duration
	// Latency is the time until the answer, for a download until its headers.
	Latency time.Duration
}

// Observer is told what the driver does. Its methods return at once and never fail.
type Observer interface {
	// Attempt reports one Bot API attempt.
	Attempt(c Call)
	// Transferred reports the bytes read from the body of an attempt that was reported before.
	Transferred(c Call)
	// Event reports something that the driver does without asking Telegram, or the bytes it serves.
	Event(event string, bytes int64)
}

type noObserver struct{}

func (noObserver) Attempt(Call)        {}
func (noObserver) Transferred(Call)    {}
func (noObserver) Event(string, int64) {}

// notSent marks an error that happened before a Bot API request was made.
type notSent struct{ error }

func (e notSent) Unwrap() error { return e.error }

// observe reports the attempt of operation op that started at start and ended with err. bytes is what a
// successful attempt moved. An attempt that made no request is not reported.
func (d *Driver) observe(ctx context.Context, op string, botID, chatID int64, start time.Time, err error, bytes int64) {
	var unsent notSent
	if errors.As(err, &unsent) {
		return
	}
	c := Call{BotID: botID, ChatID: chatID, Op: opNames[op], Outcome: outcome(ctx, op, err), Latency: time.Since(start)}
	if err == nil {
		c.Bytes = bytes
	}
	var ae *apiError
	if c.Outcome == outcomeRateLimited && errors.As(err, &ae) {
		c.RetryAfter = time.Duration(ae.RetryAfter) * time.Second
	}
	d.obs.Attempt(c)
}

func outcome(ctx context.Context, op string, err error) string {
	switch {
	case err == nil:
		return outcomeOK
	case ctx.Err() != nil:
		return outcomeCancelled
	}
	switch class := classify(op, err); {
	case class == classTransient:
		return outcomeTransient
	case class == classRateLimited:
		return outcomeRateLimited
	case class == classSourceGone:
		return outcomeSourceGone
	case class.permanent():
		return outcomePermanent
	}
	return outcomeRequestError
}

// countedBody counts the bytes read from a body and reports them once, when it is closed.
type countedBody struct {
	io.ReadCloser
	n      int64
	once   sync.Once
	report func(n int64)
}

func (b *countedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	return n, err
}

func (b *countedBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() {
		if b.n > 0 {
			b.report(b.n)
		}
	})
	return err
}
