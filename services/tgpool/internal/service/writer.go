package service

import (
	"context"
	"fmt"
	"sync"

	"project/tgpool/internal/keys"
	"project/tgpool/internal/registry"
	"project/tgpool/internal/repo"
)

// Writer is the one place that changes the rows of the registry and rebuilds
// the snapshot after a change. Every writer of the registry shares one Writer,
// so that two changes never interleave with the rebuilds that follow them.
type Writer struct {
	repo   *repo.Repo
	reg    *registry.Registry
	sealer *keys.Sealer

	// mu serializes every registry write with the snapshot rebuild that follows it.
	mu sync.Mutex
}

// NewWriter creates a Writer.
func NewWriter(r *repo.Repo, reg *registry.Registry, sealer *keys.Sealer) *Writer {
	return &Writer{repo: r, reg: reg, sealer: sealer}
}

// Reload rebuilds the registry snapshot from the database. It is the first
// step after startup and after every change made outside Admin and Health.
func (w *Writer) Reload(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.reload(ctx)
}

// reload rebuilds the snapshot; the caller holds mu.
func (w *Writer) reload(ctx context.Context) error {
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
	snap, err := registry.Build(bots, chats, links, w.sealer)
	if err != nil {
		return fmt.Errorf("build registry snapshot: %w", err)
	}
	w.reg.Replace(snap)
	return nil
}

// deriveChat writes the health that the links of a chat give it; the caller
// holds mu and rebuilds the snapshot afterwards.
func (w *Writer) deriveChat(ctx context.Context, chatID int64) error {
	links, err := w.repo.ListChatLinks(ctx, chatID)
	if err != nil {
		return err
	}
	health, reason := registry.DeriveChatHealth(links)
	_, err = w.repo.SetChatHealth(ctx, chatID, health, reason)
	return err
}
