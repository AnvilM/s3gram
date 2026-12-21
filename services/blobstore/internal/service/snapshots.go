package service

import (
	"context"
	"strconv"

	"project/blobstore/internal/platform/snapshot"
	"project/blobstore/internal/repo"
)

// The gauges that are sampled every hour.
const (
	snapshotPlaintextBytes = "plaintext_bytes"
	snapshotPhysicalBytes  = "physical_bytes"
	// snapshotChatFiles and snapshotChatBytes count the ok stored files of every chat.
	snapshotChatFiles         = "chat_files"
	snapshotChatBytes         = "chat_bytes"
	snapshotGroupsMissingCopy = "groups_missing_copy"
	// snapshotRepairQueue counts the groups that are due for repair or scheduled for it.
	snapshotRepairQueue = "repair_queue"
	// snapshotBlobsNotOK counts the stored blobs by their availability other than ok.
	snapshotBlobsNotOK = "blobs_not_ok"
)

// SnapshotMetrics are the metrics that Sample measures.
var SnapshotMetrics = []string{
	snapshotPlaintextBytes, snapshotPhysicalBytes, snapshotChatFiles, snapshotChatBytes,
	snapshotGroupsMissingCopy, snapshotRepairQueue, snapshotBlobsNotOK,
}

// Sample measures the gauges of the storage. The groups that miss a copy are left out before the pool health
// was read.
func (s *Stats) Sample(ctx context.Context) (snapshot.Sample, error) {
	totals, err := s.repo.ByteTotals(ctx)
	if err != nil {
		return nil, err
	}
	files, err := s.repo.FileCounts(ctx)
	if err != nil {
		return nil, err
	}
	repair, err := s.repo.RepairCounts(ctx)
	if err != nil {
		return nil, err
	}
	blobs, err := s.repo.BlobCounts(ctx)
	if err != nil {
		return nil, err
	}
	chatFiles, chatBytes := map[string]int64{}, map[string]int64{}
	for _, c := range files {
		if c.State != repo.FileOK {
			continue
		}
		chat := strconv.FormatInt(c.ChatID, 10)
		chatFiles[chat] += c.Count
		chatBytes[chat] += c.Bytes
	}
	notOK := map[string]int64{"unavailable": 0, "hidden": 0}
	for _, c := range blobs {
		if c.State == repo.StateStored && c.Availability != "ok" {
			notOK[c.Availability] += c.Count
		}
	}
	out := snapshot.Sample{
		snapshotPlaintextBytes: {"": totals.Plaintext},
		snapshotPhysicalBytes:  {"": totals.Physical},
		snapshotChatFiles:      chatFiles,
		snapshotChatBytes:      chatBytes,
		snapshotRepairQueue:    {"": repair.DueNow + repair.Scheduled},
		snapshotBlobsNotOK:     notOK,
	}
	if need, known := s.health.Requirements(); known {
		missing, _, err := s.repo.MissingGroups(ctx, need)
		if err != nil {
			return nil, err
		}
		out[snapshotGroupsMissingCopy] = map[string]int64{"": missing}
	}
	return out, nil
}
