package blobstore

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// errIdle is the cause of a call that was cancelled because its bodies stopped moving.
var errIdle = errors.New("idle timeout")

// idleTimer cancels a transfer when neither its request body nor its response body is read for the timeout.
// A transfer has no limit on its total time.
type idleTimer struct {
	timeout time.Duration
	timer   *time.Timer
	cancel  context.CancelCauseFunc
}

// withIdle returns the context of a transfer and its running timer; the caller ends both with stop.
func withIdle(ctx context.Context, timeout time.Duration) (context.Context, *idleTimer) {
	ctx, cancel := context.WithCancelCause(ctx)
	t := &idleTimer{timeout: timeout, cancel: cancel}
	t.timer = time.AfterFunc(timeout, func() { cancel(errIdle) })
	return ctx, t
}

// reset starts the timeout again; a timer that has fired or is stopped stays so.
func (t *idleTimer) reset() {
	if t.timer.Stop() {
		t.timer.Reset(t.timeout)
	}
}

func (t *idleTimer) stop() {
	t.timer.Stop()
	t.cancel(nil)
}

// watch makes every read of the request body reset the timer. It keeps the length of the request.
func (t *idleTimer) watch(req *http.Request) {
	if req.Body == nil || req.Body == http.NoBody {
		return
	}
	req.Body = &watchedBody{ReadCloser: req.Body, timer: t}
	if get := req.GetBody; get != nil {
		req.GetBody = func() (io.ReadCloser, error) {
			body, err := get()
			if err != nil {
				return nil, err
			}
			return &watchedBody{ReadCloser: body, timer: t}, nil
		}
	}
}

// watchedBody resets the timer on every read.
type watchedBody struct {
	io.ReadCloser
	timer *idleTimer
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.timer.reset()
	return n, err
}

// responseBody is the body of an answer: its reads reset the timer and closing it ends the transfer.
type responseBody struct {
	io.ReadCloser
	timer *idleTimer
}

func (b *responseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.timer.reset()
	return n, err
}

func (b *responseBody) Close() error {
	err := b.ReadCloser.Close()
	b.timer.stop()
	return err
}
