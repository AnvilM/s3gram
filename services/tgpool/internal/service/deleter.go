package service

import (
	"context"
	"log/slog"
	"time"

	"project/tgpool/internal/driver"
	"project/tgpool/internal/platform/wake"
	"project/tgpool/internal/registry"
	"project/tgpool/internal/repo"
)

const (
	// deleteLease is how long a claimed row stays away from other claims; an attempt that dies within it is made
	// again after it.
	deleteLease = 10 * time.Minute
	// minDeleteBackoff and maxDeleteBackoff bound the backoff of a failing deletion.
	minDeleteBackoff = 5 * time.Second
	maxDeleteBackoff = time.Hour
	// deleteBookkeepingTimeout bounds the database write that ends an attempt.
	deleteBookkeepingTimeout = 30 * time.Second
)

// MessageDeleter makes one attempt to delete a stored message.
type MessageDeleter interface {
	Delete(ctx context.Context, loc driver.Location) driver.DeleteResult
}

// Deleter keeps the queue of accepted deletions and carries them out, one at a time.
type Deleter struct {
	repo *repo.Repo
	drv  MessageDeleter
	log  *slog.Logger
	wake *wake.Signal
}

// NewDeleter creates a Deleter.
func NewDeleter(r *repo.Repo, drv MessageDeleter, signal *wake.Signal, log *slog.Logger) *Deleter {
	return &Deleter{repo: r, drv: drv, log: log, wake: signal}
}

// Enqueue records the deletion of the message at loc and signals the worker.
func (d *Deleter) Enqueue(ctx context.Context, loc driver.Location) error {
	// INV TGP-16: a delete answers 204 only after its row is committed.
	if err := d.repo.InsertPendingDelete(ctx, loc.BotID, loc.ChatID, loc.MessageID); err != nil {
		return err
	}
	d.wake.Notify()
	return nil
}

// Unpark makes the parked rows whose chat has an actor in view pending and due now, and signals the worker.
// A failure is logged: the next rebuild of the view tries again.
func (d *Deleter) Unpark(ctx context.Context, view *registry.View) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deleteBookkeepingTimeout)
	defer cancel()
	pairs, err := d.repo.ParkedPairs(ctx)
	if err != nil {
		d.log.ErrorContext(ctx, "list parked deletes failed", "err", err)
		return
	}
	released := false
	for _, p := range pairs {
		if _, ok := view.Actor(p.BotID, p.ChatID); !ok {
			continue
		}
		if err := d.repo.UnparkDeletes(ctx, p); err != nil {
			d.log.ErrorContext(ctx, "unpark deletes failed", "bot_id", p.BotID, "chat_id", p.ChatID, "err", err)
			continue
		}
		released = true
	}
	if released {
		d.wake.Notify()
	}
}

// Run carries out due deletions until ctx ends. With nothing due it sleeps until a signal or the earliest due
// time; with no pending row it waits for a signal only.
func (d *Deleter) Run(ctx context.Context) { d.wake.Run(ctx, d.round) }

// round makes the attempt of one due row.
func (d *Deleter) round(ctx context.Context) (time.Duration, error) {
	row, ok, err := d.repo.ClaimDelete(ctx, deleteLease)
	if err != nil {
		return 0, err
	}
	if ok {
		return 0, d.attempt(ctx, row)
	}
	wait, timed, err := d.repo.NextDelete(ctx)
	switch {
	case err != nil:
		return 0, err
	case !timed:
		return wake.Idle, nil
	}
	// Nothing was claimed, so a row that is due by now is not run for at once.
	return max(wait, time.Second), nil
}

// attempt calls Telegram once for a claimed row and records what came of it. No transaction is open meanwhile.
func (d *Deleter) attempt(ctx context.Context, row repo.PendingDelete) error {
	res := d.drv.Delete(ctx, driver.Location{BotID: row.BotID, ChatID: row.ChatID, MessageID: row.MessageID})
	// A call that the end of the process cut short proves nothing; the lease makes the row due again.
	if res.Outcome != driver.DeleteDone && ctx.Err() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deleteBookkeepingTimeout)
	defer cancel()
	var cause string
	if res.Err != nil {
		cause = res.Err.Error()
	}
	// INV TGP-4: the row is removed only when Telegram confirmed the deletion; a refusal for good keeps it as failed.
	switch res.Outcome {
	case driver.DeleteDone:
		return d.repo.RemoveDelete(ctx, row.ID)
	case driver.DeleteLimited:
		return d.repo.PostponeDelete(ctx, row.ID, res.RetryAfter, row.Attempts, cause)
	case driver.DeleteUnreachable:
		d.log.WarnContext(ctx, "delete parked", "chat_id", row.ChatID, "message_id", row.MessageID, "err", cause)
		return d.repo.StopDelete(ctx, row.ID, repo.DeleteParked, cause)
	case driver.DeleteRefused:
		d.log.ErrorContext(ctx, "delete refused", "chat_id", row.ChatID, "message_id", row.MessageID, "err", cause)
		return d.repo.StopDelete(ctx, row.ID, repo.DeleteFailed, cause)
	}
	d.log.WarnContext(ctx, "delete failed, will retry", "chat_id", row.ChatID, "message_id", row.MessageID, "err", cause)
	return d.repo.PostponeDelete(ctx, row.ID, deleteBackoff(row.Attempts), row.Attempts+1, cause)
}

// deleteBackoff is the wait after the given number of earlier failures: 5s, doubling up to 1h.
func deleteBackoff(failures int) time.Duration {
	wait := minDeleteBackoff
	for i := 0; i < failures && wait < maxDeleteBackoff; i++ {
		wait *= 2
	}
	return min(wait, maxDeleteBackoff)
}
