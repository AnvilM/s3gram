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

// CopyCount counts the file groups that a chunk refers to and that have a number of ok files.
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

// NamespaceReplication counts the file groups of live blobs that one namespace applies to.
type NamespaceReplication struct {
	// Bucket is null for the default namespace.
	Bucket            *string `json:"bucket"`
	Groups            int64   `json:"groups"`
	GroupsMissingCopy int64   `json:"groups_missing_copy"`
	HiddenGroups      int64   `json:"hidden_groups"`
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
	Packs         int64   `json:"packs"`
	ChunksPerPack float64 `json:"chunks_per_pack"`
	// Fill is the mean size of a pack relative to the largest one allowed.
	Fill      float64 `json:"fill"`
	DeadBytes int64   `json:"dead_bytes"`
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

// CopyCounts counts the groups by their number of ok files.
func (s *Service) CopyCounts(ctx context.Context) ([]CopyCount, error) {
	c, err := s.repo.CopyCounts(ctx)
	if err != nil {
		return nil, err
	}
	return []CopyCount{{"0", c.Zero}, {"1", c.One}, {"2", c.Two}, {"3+", c.More}}, nil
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

// NamespaceReplication counts the groups of every namespace, the default one first. Before the pool health was
// read no group misses a copy.
func (s *Service) NamespaceReplication(ctx context.Context) ([]NamespaceReplication, error) {
	need, _ := s.health.Requirements()
	rows, err := s.repo.NamespaceReplication(ctx, need)
	if err != nil {
		return nil, err
	}
	out := make([]NamespaceReplication, 0, len(rows))
	for _, n := range rows {
		item := NamespaceReplication{Groups: n.Groups, GroupsMissingCopy: n.MissingCopy, HiddenGroups: n.Hidden}
		if n.Bucket != "" {
			item.Bucket = &n.Bucket
		}
		out = append(out, item)
	}
	return out, nil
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
	out := Packing{Packs: c.Packs, DeadBytes: c.Bytes - c.LiveBytes}
	if c.Packs > 0 {
		out.ChunksPerPack = float64(c.Chunks) / float64(c.Packs)
		out.Fill = float64(c.Bytes) / (float64(c.Packs) * float64(s.packer.maxBytes))
	}
	return out, nil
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
