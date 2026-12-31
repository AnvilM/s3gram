package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"s3gram/internal/platform/wake"
	"s3gram/internal/tgpool/keys"
	"s3gram/internal/tgpool/registry"
	"s3gram/internal/tgpool/repo"
)

// Writer is the one place that changes the rows of the registry and rebuilds
// the view after a change. Every writer of the registry shares one Writer,
// so that two changes never interleave with the rebuilds that follow them.
type Writer struct {
	repo   *repo.Repo
	reg    *registry.Registry
	sealer *keys.Sealer

	// mu serializes every registry write with the view rebuild that follows it.
	mu sync.Mutex
	// onRebuild runs after every successful rebuild, with mu held.
	onRebuild func(ctx context.Context, view *registry.View)
	// notify runs after every rebuild, successful or not, with mu held; it must not block.
	notify func()
	// stale is set while the last rebuild failed, so the view does not yet contain what the database holds.
	stale bool
	// retry wakes the worker that rebuilds a stale view.
	retry *wake.Signal
}

// NewWriter creates a Writer.
func NewWriter(r *repo.Repo, reg *registry.Registry, sealer *keys.Sealer, retry *wake.Signal) *Writer {
	return &Writer{repo: r, reg: reg, sealer: sealer, retry: retry}
}

// OnRebuild sets the function that runs after every successful rebuild of the view, with the new view. It is
// set before the first rebuild.
func (w *Writer) OnRebuild(fn func(ctx context.Context, view *registry.View)) {
	w.onRebuild = fn
}

// OnWrite sets the function that runs after every registry write and its rebuild of the view, whether the rebuild
// succeeded or not. It is set while the writer has one user only and must not block.
func (w *Writer) OnWrite(fn func()) { w.notify = fn }

// RunRetry rebuilds a stale view until ctx ends, with a backoff between failed attempts.
func (w *Writer) RunRetry(ctx context.Context) { w.retry.Run(ctx, w.retryRound) }

// retryRound rebuilds the view when the last rebuild failed.
func (w *Writer) retryRound(ctx context.Context) (time.Duration, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stale {
		if err := w.reload(ctx); err != nil {
			return 0, err
		}
	}
	return wake.Idle, nil
}

// Reload rebuilds the registry view from the database. It is the first
// step after startup and after every change made outside Control and Health.
func (w *Writer) Reload(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.reload(ctx)
}

// reload rebuilds the view; the caller holds mu.
func (w *Writer) reload(ctx context.Context) (err error) {
	defer func() {
		w.stale = err != nil
		if w.stale {
			w.retry.Notify()
		}
		if w.notify != nil {
			w.notify()
		}
	}()
	bots, err := w.repo.ListBots(ctx)
	if err != nil {
		return err
	}
	chats, err := w.repo.ListChats(ctx)
	if err != nil {
		return err
	}
	links, err := w.repo.ListLinks(ctx)
	if err != nil {
		return err
	}
	view, err := registry.Build(bots, chats, links, w.sealer)
	if err != nil {
		return fmt.Errorf("build registry view: %w", err)
	}
	w.reg.Replace(view)
	if w.onRebuild != nil {
		w.onRebuild(ctx, w.reg.Load())
	}
	return nil
}

// settle rebuilds the view after a committed write. err is the failure of a step that followed the write, if any:
// the rebuild is made all the same, so that every committed change reaches the view and the function of OnWrite.
func (w *Writer) settle(ctx context.Context, err error) error {
	return errors.Join(err, w.reload(ctx))
}

// deriveChat writes the health that the links of a chat give it; the caller
// holds mu and rebuilds the view afterwards.
func (w *Writer) deriveChat(ctx context.Context, chatID int64) error {
	links, err := w.repo.ListChatLinks(ctx, chatID)
	if err != nil {
		return err
	}
	health, reason := registry.DeriveChatHealth(links)
	_, err = w.repo.SetChatHealth(ctx, chatID, health, reason)
	return err
}
