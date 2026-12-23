package service

import (
	"context"
	"time"

	"project/tgpool/internal/repo"
)

// DeleteItem is one row of the deletion queue.
type DeleteItem struct {
	ID            int64     `json:"id"`
	BotID         int64     `json:"bot_id"`
	ChatID        int64     `json:"chat_id"`
	MessageID     int64     `json:"message_id"`
	State         string    `json:"state"`
	Attempts      int       `json:"attempts"`
	NextAttemptAt time.Time `json:"next_attempt_at"`
	LastError     string    `json:"last_error"`
	CreatedAt     time.Time `json:"created_at"`
}

// DeleteCount is the number of rows of the deletion queue in one state.
type DeleteCount struct {
	State string `json:"state"`
	Count int64  `json:"count"`
}

// DeleteError is how many failed rows of the deletion queue carry one last error.
type DeleteError struct {
	Error string `json:"error"`
	Count int64  `json:"count"`
}

// DeleteQueueStats describes the deletion queue as a whole.
type DeleteQueueStats struct {
	// OldestAgeSeconds is the age of the oldest row that is still waiting, that is not failed; null when no row is
	// waiting.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
	Attempts         int64    `json:"attempts"`
}

// Deletes returns up to limit rows of the deletion queue in one state whose id is above after. next is the value
// of after for the next page; 0 on the last page.
func (ctl *Control) Deletes(ctx context.Context, state string, after int64, limit int) (items []DeleteItem, next int64, err error) {
	rows, err := ctl.repo.ListDeletes(ctx, state, after, limit+1)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next = rows[limit-1].ID
	}
	items = make([]DeleteItem, 0, len(rows))
	for _, d := range rows {
		items = append(items, DeleteItem(d))
	}
	return items, next, nil
}

// DeleteCounts returns the number of rows of every state; a state without rows counts 0.
func (ctl *Control) DeleteCounts(ctx context.Context) ([]DeleteCount, error) {
	counts, err := ctl.repo.CountDeletes(ctx)
	if err != nil {
		return nil, err
	}
	states := []string{repo.DeletePending, repo.DeleteParked, repo.DeleteFailed}
	out := make([]DeleteCount, 0, len(states))
	for _, state := range states {
		out = append(out, DeleteCount{State: state, Count: counts[state]})
	}
	return out, nil
}

// DeleteErrors returns the most frequent last errors of failed deletions.
func (ctl *Control) DeleteErrors(ctx context.Context) ([]DeleteError, error) {
	rows, err := ctl.repo.TopDeleteErrors(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DeleteError, 0, len(rows))
	for _, e := range rows {
		out = append(out, DeleteError(e))
	}
	return out, nil
}

// DeleteQueue returns the age of the oldest row that is still waiting, that is not failed, and the attempts of
// all rows of the deletion queue.
func (ctl *Control) DeleteQueue(ctx context.Context) (DeleteQueueStats, error) {
	oldest, attempts, err := ctl.repo.DeleteQueue(ctx)
	if err != nil {
		return DeleteQueueStats{}, err
	}
	return DeleteQueueStats{OldestAgeSeconds: oldest, Attempts: attempts}, nil
}
