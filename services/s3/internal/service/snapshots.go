package service

import (
	"context"

	"project/s3/internal/platform/snapshot"
)

// The gauges that are sampled every hour.
const (
	// snapshotBucketObjects and snapshotBucketBytes sum up the objects of every bucket.
	snapshotBucketObjects = "bucket_objects"
	snapshotBucketBytes   = "bucket_bytes"
	// snapshotUniqueBytes counts every referenced blob of the objects once.
	snapshotUniqueBytes      = "unique_bytes"
	snapshotMultipartUploads = "multipart_uploads"
)

// SnapshotMetrics are the metrics that Sample measures.
var SnapshotMetrics = []string{snapshotBucketObjects, snapshotBucketBytes, snapshotUniqueBytes, snapshotMultipartUploads}

// Sample measures the gauges of the catalog.
func (s *Stats) Sample(ctx context.Context) (snapshot.Sample, error) {
	buckets, err := s.repo.BucketStats(ctx)
	if err != nil {
		return nil, err
	}
	dedup, err := s.repo.DedupStats(ctx)
	if err != nil {
		return nil, err
	}
	multipart, err := s.repo.MultipartStats(ctx)
	if err != nil {
		return nil, err
	}
	objects, bytes := map[string]int64{}, map[string]int64{}
	for _, b := range buckets {
		objects[b.Name], bytes[b.Name] = b.Objects, b.Bytes
	}
	return snapshot.Sample{
		snapshotBucketObjects:    objects,
		snapshotBucketBytes:      bytes,
		snapshotUniqueBytes:      {"": dedup.UniqueBytes},
		snapshotMultipartUploads: {"": multipart.Uploads},
	}, nil
}
