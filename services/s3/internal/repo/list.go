package repo

import (
	"context"
	"fmt"
	"time"
)

// KeyRow is one object of a listing.
type KeyRow struct {
	Key          []byte
	Size         int64
	ETag         string
	LastModified time.Time
}

// KeyRange selects keys of one bucket in byte order.
type KeyRange struct {
	BucketID int64
	// Lower is the lower bound; it is included when LowerInclusive is set. An empty Lower with LowerInclusive selects from the first key.
	Lower          []byte
	LowerInclusive bool
	// Upper is the exclusive upper bound; nil means no upper bound.
	Upper []byte
	Limit int
}

// ListKeys returns up to Limit objects of the range in key order. Hidden objects are left out.
func (r *Repo) ListKeys(ctx context.Context, q KeyRange) ([]KeyRow, error) {
	lower := q.Lower
	if lower == nil {
		lower = []byte{}
	}
	rows, err := r.pool.Query(ctx,
		`SELECT key, size, etag, last_modified FROM objects
		 WHERE bucket_id = $1 AND key >= $2 AND ($3 OR key <> $2) AND ($4::bytea IS NULL OR key < $4)
		   AND NOT `+hiddenObject+`
		 ORDER BY key LIMIT $5`,
		q.BucketID, lower, q.LowerInclusive, q.Upper, q.Limit)
	if err != nil {
		return nil, fmt.Errorf("select keys: %w", err)
	}
	defer rows.Close()
	var out []KeyRow
	for rows.Next() {
		var k KeyRow
		if err := rows.Scan(&k.Key, &k.Size, &k.ETag, &k.LastModified); err != nil {
			return nil, fmt.Errorf("scan key: %w", err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read keys: %w", err)
	}
	return out, nil
}
