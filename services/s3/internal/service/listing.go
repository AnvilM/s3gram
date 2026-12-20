package service

import (
	"bytes"
	"context"

	"project/s3/internal/repo"
)

// ListParams selects the keys of one listing page. Keys are compared as bytes.
type ListParams struct {
	Bucket    string
	Prefix    []byte
	Delimiter []byte
	// MaxKeys is the page size, 0 to 1000; entries are keys and common prefixes together.
	MaxKeys int
	// After is the marker: the page starts after this key, or after the common
	// prefix that this key rolls up into. Nil starts at the first key.
	After []byte
}

// ListResult is one listing page.
type ListResult struct {
	Objects        []repo.KeyRow
	CommonPrefixes [][]byte
	Truncated      bool
	// NextMarker is the last entry of the page: a key or a common prefix. It is meaningful when Truncated.
	NextMarker []byte
}

// ListObjects returns one page of the keys of a bucket in byte order. With a
// delimiter, keys that share the part of their name up to the first delimiter
// after the prefix are rolled up into one common prefix.
func (s *Service) ListObjects(ctx context.Context, p ListParams) (ListResult, error) {
	b, err := s.bucket(ctx, p.Bucket)
	if err != nil {
		return ListResult{}, err
	}
	var res ListResult
	if p.MaxKeys <= 0 {
		return res, nil
	}

	// INV OBJ-4: keys are ordered by their bytes; a prefix selects the range [prefix, successor(prefix)).
	upper := prefixSuccessor(p.Prefix)
	lower, inclusive, ok := startBound(p)
	if !ok {
		return res, nil
	}

	count := 0
	for {
		limit := p.MaxKeys - count + 1
		rows, err := s.repo.ListKeys(ctx, repo.KeyRange{
			BucketID: b.ID, Lower: lower, LowerInclusive: inclusive, Upper: upper, Limit: limit,
		})
		if err != nil {
			return ListResult{}, err
		}
		jumped := false
		for _, row := range rows {
			if cp := rolledUp(row.Key, p.Prefix, p.Delimiter); cp != nil {
				if count == p.MaxKeys {
					res.Truncated = true
					return res, nil
				}
				res.CommonPrefixes = append(res.CommonPrefixes, cp)
				res.NextMarker = cp
				count++
				// Jump past every key under the common prefix.
				next := prefixSuccessor(cp)
				if next == nil {
					return res, nil
				}
				lower, inclusive = next, true
				jumped = true
				break
			}
			if count == p.MaxKeys {
				res.Truncated = true
				return res, nil
			}
			res.Objects = append(res.Objects, row)
			res.NextMarker = row.Key
			count++
			lower, inclusive = row.Key, false
		}
		if jumped {
			continue
		}
		if len(rows) < limit {
			return res, nil
		}
	}
}

// startBound combines the prefix and the marker into the lower bound of the key range.
// ok is false when no key can follow the marker.
func startBound(p ListParams) (lower []byte, inclusive, ok bool) {
	lower, inclusive = p.Prefix, true
	if lower == nil {
		lower = []byte{}
	}
	if len(p.After) == 0 {
		return lower, inclusive, true
	}
	markLower, markInclusive := p.After, false
	// A marker that is itself a common prefix, or a key inside one, skips the whole common prefix.
	if cp := rolledUp(p.After, p.Prefix, p.Delimiter); cp != nil {
		next := prefixSuccessor(cp)
		if next == nil {
			return nil, false, false
		}
		markLower, markInclusive = next, true
	}
	switch c := bytes.Compare(markLower, lower); {
	case c > 0:
		return markLower, markInclusive, true
	case c == 0:
		return lower, inclusive && markInclusive, true
	}
	return lower, inclusive, true
}

// rolledUp returns the common prefix that key belongs to, or nil when the key
// is listed on its own: it has no delimiter after the prefix, or no delimiter is set.
func rolledUp(key, prefix, delimiter []byte) []byte {
	if len(delimiter) == 0 || !bytes.HasPrefix(key, prefix) {
		return nil
	}
	i := bytes.Index(key[len(prefix):], delimiter)
	if i < 0 {
		return nil
	}
	return key[:len(prefix)+i+len(delimiter)]
}

// prefixSuccessor returns the smallest byte string that is greater than every
// string with the prefix b: the last byte below 0xFF is incremented and what
// follows it is cut. It returns nil when no such string exists.
func prefixSuccessor(b []byte) []byte {
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] < 0xFF {
			out := make([]byte, i+1)
			copy(out, b[:i+1])
			out[i]++
			return out
		}
	}
	return nil
}
