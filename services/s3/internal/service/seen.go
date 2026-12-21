package service

import "context"

type bucketSeenKey struct{}

// WithBucketSeen returns a context in which seen is set once an operation has found its bucket.
func WithBucketSeen(ctx context.Context, seen *bool) context.Context {
	return context.WithValue(ctx, bucketSeenKey{}, seen)
}

// sawBucket records that the bucket of the operation of ctx exists.
func sawBucket(ctx context.Context) {
	if seen, ok := ctx.Value(bucketSeenKey{}).(*bool); ok {
		*seen = true
	}
}
