// Package perm classifies an S3 request and decides whether an access key may perform it.
// The decision uses only what a signature covers: method, path, host and x-amz-copy-source.
package perm

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"project/iam/internal/repo"
)

// ErrMalformed means the request names a bucket or copy source that cannot be read.
var ErrMalformed = errors.New("malformed request target")

// Operation is the part of a request that decides the permission.
type Operation struct {
	// Service is set for a request to the service root (ListBuckets).
	Service bool
	// Bucket is the bucket the request addresses, empty for the service root.
	Bucket string
	// CreateBucket is set for a PUT that addresses a bucket without a key.
	CreateBucket bool
	// Write is set for every operation that is not a GET or a HEAD.
	Write bool
	// CopySourceBucket is the bucket named by x-amz-copy-source, empty when there is no copy.
	CopySourceBucket string
}

// Classify reads the operation of a request. uri is the raw request URI,
// host the original Host header and baseDomain the virtual-host domain ("" for path-style only).
func Classify(method, uri, host, baseDomain string, header http.Header) (Operation, error) {
	rawPath, _, _ := strings.Cut(uri, "?")
	path, err := url.PathUnescape(rawPath)
	if err != nil {
		return Operation{}, ErrMalformed
	}
	op := Operation{Write: method != http.MethodGet && method != http.MethodHead}

	bucket, key := "", ""
	if vb, ok := virtualBucket(host, baseDomain); ok {
		bucket, key = vb, strings.TrimPrefix(path, "/")
	} else {
		bucket, key, _ = strings.Cut(strings.TrimPrefix(path, "/"), "/")
	}
	op.Bucket = bucket
	op.Service = bucket == ""
	op.CreateBucket = method == http.MethodPut && bucket != "" && key == ""

	if src := header.Get("X-Amz-Copy-Source"); src != "" {
		decoded, err := url.PathUnescape(strings.TrimPrefix(strings.TrimSpace(src), "/"))
		if err != nil {
			return Operation{}, ErrMalformed
		}
		srcBucket, _, _ := strings.Cut(decoded, "/")
		if srcBucket == "" {
			return Operation{}, ErrMalformed
		}
		op.CopySourceBucket = srcBucket
	}
	return op, nil
}

// virtualBucket returns the bucket of a virtual-host request: the host (port
// stripped) is "<bucket>.<baseDomain>".
func virtualBucket(host, baseDomain string) (string, bool) {
	if baseDomain == "" {
		return "", false
	}
	h := strings.ToLower(host)
	if i := strings.LastIndexByte(h, ':'); i >= 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	bucket, ok := strings.CutSuffix(h, "."+baseDomain)
	if !ok || bucket == "" {
		return "", false
	}
	return bucket, true
}

// Allowed reports whether the key may perform the operation.
func Allowed(k repo.Key, op Operation) bool {
	// INV IAM-3: the verdict derives only from the signed method, path, host and copy source.
	if op.Write && k.Mode != repo.ModeReadWrite {
		return false
	}
	if k.AllBuckets {
		return true
	}
	// A scoped key may neither list all buckets nor create one.
	if op.Service || op.CreateBucket {
		return false
	}
	if !inScope(k, op.Bucket) {
		return false
	}
	return op.CopySourceBucket == "" || inScope(k, op.CopySourceBucket)
}

func inScope(k repo.Key, bucket string) bool {
	for _, b := range k.Buckets {
		if b == bucket {
			return true
		}
	}
	return false
}
