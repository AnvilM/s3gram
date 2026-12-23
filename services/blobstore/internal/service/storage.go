package service

import (
	"context"

	"project/blobstore/internal/repo"
)

// BlobCount counts the blobs of one state and availability, with their plaintext bytes.
type BlobCount struct {
	State        string `json:"state"`
	Availability string `json:"availability"`
	Count        int64  `json:"count"`
	Bytes        int64  `json:"bytes"`
}

// FileCount counts the stored files of one bot, chat and state.
type FileCount struct {
	BotID  int64  `json:"bot_id"`
	ChatID int64  `json:"chat_id"`
	State  string `json:"state"`
	Count  int64  `json:"count"`
	Bytes  int64  `json:"bytes"`
}

// PendingGroups counts the groups of the ok files of one bot and chat that miss a required copy.
type PendingGroups struct {
	BotID         int64 `json:"bot_id"`
	ChatID        int64 `json:"chat_id"`
	PendingGroups int64 `json:"pending_groups"`
}

// CopyCount counts the file groups that a live blob refers to and that a number of chats hold a usable file of.
type CopyCount struct {
	// Copies is "0", "1", "2" or "3+".
	Copies string `json:"copies"`
	Groups int64  `json:"groups"`
}

// MissingCopies counts the file groups that miss a required copy.
type MissingCopies struct {
	// GroupsMissingCopy is null before the pool health was read, when nothing is required yet.
	GroupsMissingCopy *int64 `json:"groups_missing_copy"`
}

// ChatCopies describes what one storage chat of the placement holds and misses.
type ChatCopies struct {
	ChatID int64 `json:"chat_id"`
	// Bytes is the sum of the sizes of the file groups with an ok file in the chat.
	Bytes int64 `json:"bytes"`
	// MissingGroups counts the file groups of live blobs without a usable file in the chat.
	MissingGroups int64 `json:"missing_groups"`
}

// Repair describes the repair schedule.
type Repair struct {
	DueNow    int64 `json:"due_now"`
	Scheduled int64 `json:"scheduled"`
	// Parked counts the groups that miss a copy and wait for a change of the pool; null before the pool health
	// was read.
	Parked           *int64   `json:"parked"`
	OldestDueSeconds *float64 `json:"oldest_due_age_seconds"`
}

// Purge describes the groups that wait for the purge.
type Purge struct {
	WaitingGroups int64 `json:"waiting_groups"`
	FailedGroups  int64 `json:"failed_groups"`
}

// Packing describes the live packs.
type Packing struct {
	Packs  int64 `json:"packs"`
	Chunks int64 `json:"chunks"`
	// Bytes is the sum of the sizes of the packs, LiveBytes the part that chunks of blobs not deleted take.
	Bytes     int64 `json:"bytes"`
	LiveBytes int64 `json:"live_bytes"`
}

// Bytes are the sizes of the data that is kept.
type Bytes struct {
	Plaintext          int64 `json:"plaintext"`
	Stored             int64 `json:"stored"`
	EncryptionOverhead int64 `json:"encryption_overhead"`
	Physical           int64 `json:"physical"`
}

// EventOutbox is the size of the queue of unsent events and the age of its oldest row.
type EventOutbox struct {
	Rows int64 `json:"rows"`
	// OldestAgeSeconds is null when the queue is empty.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// BlobCounts counts the blobs by state and availability.
func (s *Service) BlobCounts(ctx context.Context) ([]BlobCount, error) {
	rows, err := s.repo.BlobCounts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]BlobCount, 0, len(rows))
	for _, c := range rows {
		out = append(out, BlobCount{State: c.State, Availability: c.Availability, Count: c.Count, Bytes: c.Bytes})
	}
	return out, nil
}

// Files counts the stored files that match the filter by bot, chat and state.
func (s *Service) Files(ctx context.Context, filter repo.FileFilter) ([]FileCount, error) {
	rows, err := s.repo.FileCounts(ctx, filter)
	if err != nil {
		return nil, err
	}
	out := make([]FileCount, 0, len(rows))
	for _, c := range rows {
		out = append(out, FileCount{BotID: c.BotID, ChatID: c.ChatID, State: c.State, Count: c.Count, Bytes: c.Bytes})
	}
	return out, nil
}

// PendingGroups counts per bot and chat the groups that miss a required copy. Before the pool health was read no
// group misses one.
func (s *Service) PendingGroups(ctx context.Context) ([]PendingGroups, error) {
	need, _ := s.health.Requirements()
	rows, err := s.repo.PendingGroups(ctx, need)
	if err != nil {
		return nil, err
	}
	out := make([]PendingGroups, 0, len(rows))
	for _, p := range rows {
		out = append(out, PendingGroups{BotID: p.BotID, ChatID: p.ChatID, PendingGroups: p.PendingGroups})
	}
	return out, nil
}

// CopyCounts counts the groups by the number of chats that hold a usable file of them.
func (s *Service) CopyCounts(ctx context.Context) ([]CopyCount, error) {
	var filter *repo.Requirements
	if need, known := s.health.Requirements(); known {
		filter = &need
	}
	c, err := s.repo.CopyCounts(ctx, filter)
	if err != nil {
		return nil, err
	}
	return []CopyCount{{"0", c.Zero}, {"1", c.One}, {"2", c.Two}, {"3+", c.More}}, nil
}

// ChatCopies sums up every storage chat of the placement. It is refused before the pool health was read.
func (s *Service) ChatCopies(ctx context.Context) ([]ChatCopies, error) {
	need, known := s.health.Requirements()
	if !known {
		return nil, errPlacementUnknown()
	}
	rows, err := s.repo.ChatCopies(ctx, need)
	if err != nil {
		return nil, err
	}
	out := make([]ChatCopies, 0, len(rows))
	for _, c := range rows {
		out = append(out, ChatCopies{ChatID: c.ChatID, Bytes: c.Bytes, MissingGroups: c.MissingGroups})
	}
	return out, nil
}

// MissingCopies counts the groups that miss a required copy.
func (s *Service) MissingCopies(ctx context.Context) (MissingCopies, error) {
	need, known := s.health.Requirements()
	if !known {
		return MissingCopies{}, nil
	}
	missing, _, err := s.repo.MissingGroups(ctx, need)
	if err != nil {
		return MissingCopies{}, err
	}
	return MissingCopies{GroupsMissingCopy: &missing}, nil
}

// Repair describes the repair schedule.
func (s *Service) Repair(ctx context.Context) (Repair, error) {
	c, err := s.repo.RepairCounts(ctx)
	if err != nil {
		return Repair{}, err
	}
	out := Repair{DueNow: c.DueNow, Scheduled: c.Scheduled, OldestDueSeconds: c.OldestDueSeconds}
	if need, known := s.health.Requirements(); known {
		_, parked, err := s.repo.MissingGroups(ctx, need)
		if err != nil {
			return Repair{}, err
		}
		out.Parked = &parked
	}
	return out, nil
}

// Purge describes the groups that wait for the purge.
func (s *Service) Purge(ctx context.Context) (Purge, error) {
	c, err := s.repo.PurgeCounts(ctx)
	if err != nil {
		return Purge{}, err
	}
	return Purge{WaitingGroups: c.Waiting, FailedGroups: c.Failed}, nil
}

// Packing describes the live packs.
func (s *Service) Packing(ctx context.Context) (Packing, error) {
	c, err := s.repo.PackCounts(ctx)
	if err != nil {
		return Packing{}, err
	}
	return Packing{Packs: c.Packs, Chunks: c.Chunks, Bytes: c.Bytes, LiveBytes: c.LiveBytes}, nil
}

// Bytes sums up the sizes of the data that is kept.
func (s *Service) Bytes(ctx context.Context) (Bytes, error) {
	t, err := s.repo.ByteTotals(ctx)
	if err != nil {
		return Bytes{}, err
	}
	return Bytes{
		Plaintext:          t.Plaintext,
		Stored:             t.Stored,
		EncryptionOverhead: t.Stored - t.Plaintext,
		Physical:           t.Physical,
	}, nil
}

// EventOutbox describes the unsent events.
func (s *Service) EventOutbox(ctx context.Context) (EventOutbox, error) {
	q, err := s.repo.EventOutbox(ctx)
	if err != nil {
		return EventOutbox{}, err
	}
	return EventOutbox{Rows: q.Rows, OldestAgeSeconds: q.OldestSeconds}, nil
}
