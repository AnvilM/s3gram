---
module: s3
id: OBJ
covers: [backend/internal/s3/**]
---
# s3

## Purpose
Terminates the S3 protocol and owns the catalog of buckets and objects.
An object is an ordered manifest of blobs kept in `blobstore`; `s3` is the single owner of which blobs are referenced.
Any S3 client or SDK talks to it.

## Boundaries
- Owns: buckets, objects with their headers and user metadata, manifests, blob reference counts, upload intents, multipart uploads and their parts.
- Owns the S3 wire format: addressing, XML bodies, error codes, `Range`, conditional requests, `aws-chunked` decoding, integrity checks.
- Does not evaluate permissions and does not verify signatures: the caller is already authenticated by `gateway` and `iam`.
- Does not know chunks, encryption or Telegram: bytes go to and come from `blobstore` as blobs under ids chosen here.
- Reads one column of `blobstore`, `blobs.availability`, and writes none of its tables; a blob is deleted by a call inside the catalog transaction.
- A copy and a completed multipart upload move no data: manifests reference blobs that already exist, and a blob may be referenced from several buckets.
- Operations outside the supported set answer `NotImplemented`, including `UploadPartCopy` and every sub-resource such as `?acl`, `?policy`, `?versioning` and `?tagging`.

## Interfaces
- The S3 protocol, on the S3 listener; the handler is built in `api/api.go`. `gateway` forwards every S3 request to it after `iam` allowed it.
- Management routes under `/ctl/v1/s3`, in `api/ctl.go`, on the HTTP listener, for the `master` caller kind.
- The management routes answer what is computed from the catalog, one entity or list per route ([route rules](../../../docs/shared.md#management-routes)); they only read.
- The heavy queries of the catalog are reused for 30 seconds, each on its own.
- Management routes answer the shared JSON envelope.
- Supported: create, delete, head and list buckets, bucket location, put, get, head and delete of objects, `ListObjectsV2` and `ListObjectsV1`, `CopyObject`, `DeleteObjects`, and the multipart calls (create, upload part, complete, abort, list parts, list uploads).
- The `X-Amz-*` query parameters of presigning are ignored by every operation; the signature is `iam`'s concern.
- Addressing is path-style; virtual-host style is enabled by `S3_BASE_DOMAIN`.
- Every request of the S3 listener needs a non-empty `X-Owner-Id`, set by the gateway; its value is not interpreted.
- Errors of the S3 protocol are S3 XML, rendered by one writer in `api/errors.go`; `x-amz-request-id` equals `X-Request-Id`.
- Shared conventions: [../../../docs/shared.md](../../../docs/shared.md).

## Dependencies
- Calls: `blobstore`, to write a blob, read a blob range, delete blobs and ask for write capacity. The interface is `Blobs` in `service/service.go`.
- Called by: `app` (wiring, listeners and workers).

## Invariants
- OBJ-1: only `s3` decides that a blob may be deleted: it is deleted in the transaction in which its reference count reaches zero (BD-0003).
- OBJ-2: an upload intent is committed before the first byte is sent to `blobstore` and removed in the commit transaction (BD-0003).
- OBJ-3: the manifest swap, the reference counts, the blob deletions and the intent removal are one transaction.
- OBJ-4: keys are valid UTF-8, at most 1024 bytes, without NUL, and are ordered by their bytes.
- OBJ-5: request and response bodies are streamed; every buffer is bounded.
- OBJ-6: the ETag of a single upload is the MD5 of the plaintext.
- OBJ-7: `s3` never evaluates permissions.
- OBJ-9: a request without `X-Owner-Id` is refused, so a request that did not pass the gateway never reaches the catalog.
- OBJ-11: the multipart ETag is the MD5 of the concatenated part MD5s plus `-<parts>`
- OBJ-12: a failure after the first byte of a response aborts the connection, and a blob that ends before its part is complete is an error, never the end of the object.
- OBJ-13: an upload that fails a declared digest is never committed; its intent stays for the cleaner.
- OBJ-14: a worker stops only when its context is cancelled; an error ends a round, never the loop.
- OBJ-15: a stale intent is removed only after its blob was deleted.
- OBJ-17: management routes are served only on the HTTP listener and require `X-Owner-Id: master`, because every path of the S3 listener can name an object.
- OBJ-19: completing an upload or copying an object copies no data and never lets a reference count touch zero for a referenced blob.
- OBJ-20: a hidden object is not listed; an unavailable one is never hidden, so a client does not overwrite data that may return.

## Failure behavior
- The storage is unavailable during a put -> `ServiceUnavailable` (503); the intent stays and the cleaner deletes the blob after `INTENT_TTL`.
- The storage is unavailable during a get before the first byte -> `ServiceUnavailable`; after the first byte the connection is aborted.
- A put or a part whose send-limit wait is above `ADMISSION_MAX_WAIT` -> `SlowDown` (503) with `Retry-After` before the body is read; no intent is written.
- No bot and chat can take an upload -> `ServiceUnavailable` with `Retry-After`.
- `blobstore` exhausts its limit wait during an upload -> `SlowDown`; the intent stays for the cleaner.
- A send limit before the first byte of a get -> `SlowDown` with `Retry-After`; at a later blob the stream waits, at most `MAX_LIMIT_WAIT`, then aborts.
- A referenced blob that `blobstore` cannot serve (missing, corrupted, wrong length) -> `InternalError` before the first byte, an aborted connection after it; the cause is logged with the blob id.
- An object with a hidden blob is hidden: get and head answer `NoSuchKey` (404), listings leave it and its common prefix out, and a copy from it is `NoSuchKey`; it is visible again when the blob is `ok` or `unavailable`.
- An object with an unavailable blob is listed, can be copied and answers head; a get is `ServiceUnavailable` with `Retry-After: 30` and `blobstore` is not called.
- A put or a delete of a hidden key removes it and releases its blobs; deleting a bucket that holds only hidden objects removes them. An unfinished multipart upload still blocks it.
- A put or a delete of a key that releases the last reference of a blob still being downloaded can interrupt that download: the connection is aborted.
- Head, list and bucket operations need only the catalog and keep working while Telegram is down.
- Body ends before the declared length -> `IncompleteBody`; body above `S3_MAX_OBJECT_BYTES` -> `EntityTooLarge`; both leave the intent.
- A declared digest or checksum does not match -> `BadDigest` or `XAmzContentSHA256Mismatch`; nothing is committed.
- The bucket is deleted while an object uploads -> `NoSuchBucket`; the intent stays.
- The process stops between intent and commit -> the intent cleaner removes the blob once the intent is older than `INTENT_TTL`.
- An unknown, completed, aborted or expired upload id -> `NoSuchUpload`; a part that is missing or whose ETag differs -> `InvalidPart`; parts not in ascending order -> `InvalidPartOrder`; nothing is committed.
- A part replaced by a new upload of the same number releases the old blob in the commit transaction of the new one.
- A part or a complete that fails midway leaves the upload intact and retryable; a part intent that did not commit is cleaned like any intent.
- An upload older than `MULTIPART_TTL` is aborted by the expirer; its part blobs are deleted.
- A round of the intent cleaner or the multipart expirer fails, or cannot remove a row -> it is run again with a backoff from 5 s to 1 h.
- A write whose blob `blobstore` no longer accepts -> `ServiceUnavailable` with `Retry-After`; the intent stays for the cleaner.
- A copy whose source is missing -> `NoSuchKey`; a copy onto itself without `REPLACE` -> `InvalidRequest`; a failed copy-source condition -> `PreconditionFailed`.
- `DeleteObjects` reports each key as `Deleted` or `Error`; one failed key never stops the others.
- A request without `X-Owner-Id` -> `AccessDenied` (403).
- Database unavailable -> `InternalError` for S3 operations.
- A bucket name or key that breaks the naming rules -> `InvalidBucketName`, `KeyTooLongError` or `InvalidArgument`.
- A management request without `X-Owner-Id` -> `401 unauthorized`; with another value -> `403 forbidden`.
- Database unavailable while a management route is read -> `500 internal`.

## Code map
- `api/api.go`: the S3 handler and dispatch; `api/address.go` splits path-style and virtual-host requests.
- `api/ctl.go`: the management routes and the master check.
- `service/catalog.go`, `repo/catalog.go`: what the management routes compute from the catalog, and the cache of its heavy queries.
- `api/buckets.go`, `api/objects.go`, `api/put.go`, `api/list.go`, `api/list_v1.go`: the operations and their XML.
- `api/multipart.go`, `api/copy.go`, `api/delete.go`: multipart calls, `CopyObject` with its source conditions, `DeleteObjects`.
- `api/awschunked.go`, `api/checksums.go`: body decoding and integrity checks.
- `api/ranges.go`, `api/conditional.go`: `Range` and conditional request rules.
- `api/errors.go`, `s3err/s3err.go`: error codes, statuses and the XML writer.
- `service/write.go`, `service/read.go`, `service/listing.go`, `service/buckets.go`, `service/names.go`: rules of the catalog.
- `service/release.go`: the transaction of a catalog change that releases blobs.
- `service/multipart.go`, `service/copy.go`: multipart uploads and their expirer, `CopyObject`, `DeleteObjects`.
- `service/intents.go`: the intent cleaner.
- `service/expiry.go`: the loop of the cleaner and the expirer, which sleeps until the next row expires.
- `repo/repo.go`, `repo/tx.go`, `repo/list.go`, `repo/multipart.go`, `repo/intents.go`: queries and transactions.

## Topics
- `docs/listing.md`: key ordering, prefix range, delimiter roll-up and skip, marker and continuation token.
- `docs/aws-chunked.md`: the body decoder, trailers, and the integrity checks of a put.
- `docs/write-path.md`: intents, manifest swap, reference counts, copy, blob deletion and the workers.
- `docs/multipart.md`: the ETag rule, reference accounting at upload, complete, abort and replace, and expiry.
