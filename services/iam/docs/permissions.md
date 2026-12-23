---
covers: [services/iam/internal/perm/**, services/iam/internal/service/auth_s3.go]
---
# Permissions

How `iam` turns a verified request into a verdict. Invariant: IAM-3 in [../SERVICE.md](../SERVICE.md#invariants).
`s3` never checks permissions; the verdict is final when the request reaches it.

## Classification
- The bucket is the first path segment (path-style), or the label before `.IAM_BASE_DOMAIN` of the `Host` (virtual-host style, the port is ignored).
- A request with no bucket addresses the service root; for `GET` that is `ListBuckets`.
- A `PUT` that addresses a bucket without a key is `CreateBucket`.
- Read operations: `GET` and `HEAD`, which covers object reads, listings, `HEAD` bucket and `?location`.
- Write operations: every other method, including `CreateBucket`, `DeleteBucket` and `POST`.
- A copy source is read from `x-amz-copy-source`: leading `/` removed, percent-decoded, the part before the first `/` is the source bucket.

## Decision
- A `read-only` key is refused every write operation.
- A key with all buckets is allowed the rest.
- A scoped key (`all_buckets` false) may touch only the buckets in its list.
- A scoped key is refused `ListBuckets` and `CreateBucket` with `403`; they need an all-buckets key.
- A copy needs, besides the rule for the destination, read access to the source bucket; a scoped key must hold the source bucket in its scope.
- A bucket or copy source that cannot be decoded is `403`.

## Inputs
- Only the signed method, the path, the query, the host and `x-amz-copy-source` are used; headers that are not signed never change a verdict.
- A copy source that is present but not signed is refused as unauthenticated, because anyone on the path could add it to a signed request.
- The `s3` addressing mode and `IAM_BASE_DOMAIN` must agree, or the bucket is read differently by the two services.

## Keys and scope
- A key is `active` or `disabled`; a disabled key is `401` like an unknown one.
- The mode and the scope can change at any time and apply from the next request.
- The root key is created from the environment at start when its id does not exist; it is all buckets, read-write, and is never overwritten.
- Bucket names in a scope follow the bucket naming rules of `s3`; a bucket that does not exist yet can be in a scope.
