package service

import "context"

// Outbox is the size of the event outbox and the age of its oldest row.
type Outbox struct {
	Rows int64 `json:"rows"`
	// OldestAgeSeconds is null when the outbox is empty.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// Outbox returns the events that are not sent yet.
func (ctl *Control) Outbox(ctx context.Context) (Outbox, error) {
	rows, oldest, err := ctl.repo.EventOutboxSize(ctx)
	if err != nil {
		return Outbox{}, err
	}
	return Outbox{Rows: rows, OldestAgeSeconds: oldest}, nil
}
