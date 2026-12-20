package service

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"project/tgpool/internal/registry"
	"project/tgpool/internal/repo"
)

// Health records the health of bots, links and chats. The driver calls it for
// what live traffic proves and the prober for what a probe proves. It changes
// health only: the administrative state of an entity is never touched.
type Health struct {
	*Writer
	log *slog.Logger
}

// NewHealth creates a Health on the writer of the registry.
func NewHealth(w *Writer, log *slog.Logger) *Health {
	return &Health{Writer: w, log: log}
}

// validHealth reports whether health and reason can be stored: a reason belongs to dead only.
func validHealth(health, reason string) bool {
	switch health {
	case registry.HealthOK, registry.HealthPending:
		return reason == ""
	case registry.HealthDead:
		return reason != ""
	}
	return false
}

// MarkBot sets the health of a bot. A bot that is missing or deleted is left alone.
func (h *Health) MarkBot(ctx context.Context, botID int64, health, reason string) error {
	if !validHealth(health, reason) {
		return fmt.Errorf("mark bot %d: invalid health %q with reason %q", botID, health, reason)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	changed, err := h.repo.SetBotHealth(ctx, botID, health, reason)
	if err != nil || !changed {
		return err
	}
	if err := h.reload(ctx); err != nil {
		return err
	}
	h.log.Warn("bot health changed", "bot_id", botID, "health", health, "reason", reason)
	return nil
}

// MarkLink sets the health of a link and derives the health of its chat. A link that is missing is left alone.
func (h *Health) MarkLink(ctx context.Context, botID, chatID int64, health, reason string) error {
	if !validHealth(health, reason) {
		return fmt.Errorf("mark link %d:%d: invalid health %q with reason %q", botID, chatID, health, reason)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	changed, err := h.repo.SetLinkHealth(ctx, botID, chatID, health, reason)
	if err != nil || !changed {
		return err
	}
	if err := h.deriveChat(ctx, chatID); err != nil {
		return err
	}
	if err := h.reload(ctx); err != nil {
		return err
	}
	h.log.Warn("link health changed", "bot_id", botID, "chat_id", chatID, "health", health, "reason", reason)
	return nil
}

// RecomputeChatHealth derives the health of a chat from its links and writes it.
func (h *Health) RecomputeChatHealth(ctx context.Context, chatID int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.deriveChat(ctx, chatID); err != nil {
		return err
	}
	return h.reload(ctx)
}

// Apply writes the outcome of a probe round in one transaction, derives the health of the chats whose links
// were observed and rebuilds the snapshot once. An observation of a bot or link that is gone is ignored.
func (h *Health) Apply(ctx context.Context, o registry.Observation) error {
	if len(o.Bots) == 0 && len(o.Links) == 0 {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.repo.WithTx(ctx, func(q *repo.Queries) error {
		for _, b := range o.Bots {
			if err := q.ObserveBot(ctx, b); err != nil {
				return err
			}
		}
		for _, l := range o.Links {
			if err := q.ObserveLink(ctx, l); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var chatIDs []int64
	for _, l := range o.Links {
		if !slices.Contains(chatIDs, l.ChatID) {
			chatIDs = append(chatIDs, l.ChatID)
		}
	}
	for _, chatID := range chatIDs {
		if err := h.deriveChat(ctx, chatID); err != nil {
			return err
		}
	}
	return h.reload(ctx)
}
