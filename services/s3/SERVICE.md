---
service: s3
id: OBJ
port: 8084
db: yes
covers: [services/s3/**]
---
# s3

## Purpose
Terminates the S3 protocol and owns the catalog of buckets and objects.
An object is an ordered manifest of blobs kept in `blobstore`; `s3` is the single owner of which blobs are referenced.
Any S3 client or SDK talks to it.

## Boundaries
- Owns: buckets, objects with their headers and user metadata, manifests, blob reference counts, upload intents, multipart uploads and their parts, the outbox of blob deletions, the availability of referenced blobs as `blobstore` published it.
- Owns the S3 wire format: addressing, XML bodies, error codes, `Range`, conditional requests, `aws-chunked` decoding, integrity checks.
- Does not evaluate permissions and does not verify signatures: the caller is already authenticated by `gateway` and `iam`.
- Does not know chunks, encryption or Telegram: bytes go to and come from `blobstore` as blobs under ids chosen here.
- Does not delete a blob itself: it queues the deletion and `blobstore` marks the blob deleted.
- Never moves or re-sends object data for a copy or a completed multipart upload: manifests reference blobs that already exist.
- Operations outside the supported set answer `NotImplemented`, including `UploadPartCopy` and every sub-resource such as `?acl`, `?policy`, `?versioning` and `?tagging`.

## Interfaces
- Published through the gateway: the S3 endpoint of `gateway` forwards every S3 request here after `iam` allowed it; routes in `internal/api/api.go`.
- Supported: create, delete, head and list buckets, bucket location, put, get, head and delete of objects, `ListObjectsV2` and `ListObjectsV1`, `CopyObject`, `DeleteObjects`, and the multipart calls (create, upload part, complete, abort, list parts, list uploads).
- The `X-Amz-*` query parameters of presigning are ignored by every operation; the signature is `iam`'s concern.
- Addressing is path-style; virtual-host style is enabled by `S3_BASE_DOMAIN`.
- Every route except `/healthz` needs a non-empty `X-Owner-Id`, set by the gateway; its value is not interpreted.
- `GET /healthz` pings the database and answers the shared JSON envelope; it is the only route that is not S3.
- Errors are S3 XML, rendered by one writer in `internal/api/errors.go`; `x-amz-request-id` equals `X-Request-Id`.
- Consumes the stream `blob.events` of `blobstore` and reconciles with its blob states route.
- Shared conventions: [../../docs/shared.md](../../docs/shared.md).

## Dependencies
- Calls: `blobstore`, to write a blob, read a blob range, delete a blob, ask for write capacity and list the blobs that are not `ok`.
- Called by: `gateway`, which forwards the S3 requests of authenticated clients; no other service.
- `S3_BLOBSTORE_URL` is the only outbound HTTP address.
- Redis carries `blob.events` and the wake-up signal of the outbox worker; the service starts and serves uploads and downloads without it.

## Invariants
- OBJ-1: only `s3` decides that a blob may be deleted: a deletion is queued only in the transaction in which the reference count reaches zero (BD-0003).
- OBJ-2: an upload intent is committed before the first byte is sent to `blobstore` and removed in the commit transaction (BD-0003).
- OBJ-3: the manifest swap, the reference counts, the outbox rows and the intent removal are one transaction.
- OBJ-4: keys are valid UTF-8, at most 1024 bytes, without NUL, and are ordered by their bytes.
- OBJ-5: request and response bodies are streamed; every buffer is bounded.
- OBJ-6: the ETag of a single upload is the MD5 of the plaintext.
- OBJ-7: `s3` never evaluates permissions.
- OBJ-8: the bucket name `healthz` is reserved for the health endpoint.
- OBJ-9: a request without `X-Owner-Id` is refused, so a request that did not pass the gateway never reaches the catalog.
- OBJ-10: completing an upload or copying an object never copies data and never lets a reference count touch zero for a blob that stays referenced.
- OBJ-11: the multipart ETag is the MD5 of the concatenated part MD5s plus `-<parts>`
- OBJ-12: a failure after the first byte of a response aborts the connection, and a blob that ends before its part is complete is an error, never the end of the object.
- OBJ-13: an upload that fails a declared digest is never committed; its intent stays for the cleaner.
- OBJ-14: a worker stops only when its context is cancelled; an error ends a round, never the loop.
- OBJ-15: an outbox row or an intent is removed only after `blobstore` confirmed the deletion of its blob.
- OBJ-16: a `lost` object is hidden; an `unavailable` object is never hidden, so a client does not overwrite data that may return.

## Failure behavior
- `blobstore` unavailable during a put -> `ServiceUnavailable` (503); the intent stays and the cleaner deletes the blob after `S3_INTENT_TTL`.
- `blobstore` unavailable during a get before the first byte -> `ServiceUnavailable`; after the first byte the connection is aborted.
- A put or a part whose send-limit wait is above `S3_ADMISSION_MAX_WAIT` -> `SlowDown` (503) with `Retry-After` before the body is read; no intent is written.
- No bot and chat can take an upload -> `ServiceUnavailable` with `Retry-After`.
- `blobstore` exhausts its limit wait during an upload -> `SlowDown`; the intent stays for the cleaner.
- A send limit before the first byte of a get -> `SlowDown` with `Retry-After`; at a later blob the stream waits, at most `S3_IDLE_TIMEOUT` in total, then aborts.
- A transfer with `blobstore` that makes no progress for `S3_IDLE_TIMEOUT` is cancelled and treated as `blobstore` unavailable.
- A referenced blob that `blobstore` cannot serve (missing, corrupted, wrong length) -> `InternalError` before the first byte, an aborted connection after it; the cause is logged with the blob id.
- An object with a lost blob is hidden: get and head answer `NoSuchKey` (404), listings leave it and its common prefix out, and a copy from it is `NoSuchKey`.
- An object with an unavailable blob is listed, can be copied and answers head; a get is `ServiceUnavailable` with `Retry-After: 30` and `blobstore` is not called.
- A put or a delete of a hidden key erases it and releases its blobs; deleting a bucket that holds only hidden objects erases them. An unfinished multipart upload still blocks it.
- A put or a delete of a key that releases the last reference of a blob still being downloaded interrupts that download: the connection is aborted.
- Head, list and bucket operations need only the catalog and keep working while `blobstore` is down.
- Body ends before the declared length -> `IncompleteBody`; body above `S3_MAX_OBJECT_BYTES` -> `EntityTooLarge`; both leave the intent.
- A declared digest or checksum does not match -> `BadDigest` or `XAmzContentSHA256Mismatch`; nothing is committed.
- The bucket is deleted while an object uploads -> `NoSuchBucket`; the intent stays.
- The process stops between intent and commit -> the intent cleaner removes the blob once the intent is older than `S3_INTENT_TTL`.
- An unknown, completed, aborted or expired upload id -> `NoSuchUpload`; a part that is missing or whose ETag differs -> `InvalidPart`; parts not in ascending order -> `InvalidPartOrder`; nothing is committed.
- A part replaced by a new upload of the same number releases the old blob in the commit transaction of the new one.
- A part or a complete that fails midway leaves the upload intact and retryable; a part intent that did not commit is cleaned like any intent.
- An upload older than `S3_MULTIPART_TTL` is aborted by the expirer; its part blobs are queued for deletion.
- A round of the intent cleaner or the multipart expirer fails, or cannot remove a row -> it is run again with a backoff from 5 s to 1 h.
- A copy whose source is missing -> `NoSuchKey`; a copy onto itself without `REPLACE` -> `InvalidRequest`; a failed copy-source condition -> `PreconditionFailed`.
- `DeleteObjects` reports each key as `Deleted` or `Error`; one failed key never stops the others.
- `blobstore` unavailable when a deletion is due -> the outbox row stays and is retried with a backoff from 5 s to 1 h.
- A request without `X-Owner-Id` -> `AccessDenied` (403); `/healthz` is exempt.
- Redis down -> only background work is delayed: the recorded blob states are reconciled once it is back, and a deletion whose first delivery failed waits for the signal or the next due row.
- Database unavailable -> `InternalError` for S3 operations and `503` on `/healthz`; at start the service does not start.
- A bucket name or key that breaks the naming rules -> `InvalidBucketName`, `KeyTooLongError` or `InvalidArgument`.
- `CHANGE_ME` in the database URL -> the service does not start.

## Code map
- `cmd/s3/main.go`: wiring, migrations at startup, workers, the `healthcheck` argument.
- `internal/config/config.go`: configuration and start-up validation.
- `internal/api/api.go`: addressing and dispatch; `address.go` splits path-style and virtual-host requests.
- `internal/api/buckets.go`, `objects.go`, `put.go`, `list.go`, `list_v1.go`: the operations and their XML.
- `internal/api/multipart.go`, `copy.go`, `delete.go`: multipart calls, `CopyObject` with its source conditions, `DeleteObjects`.
- `internal/api/awschunked.go`, `checksums.go`: body decoding and integrity checks.
- `internal/api/ranges.go`, `conditional.go`: `Range` and conditional request rules.
- `internal/api/errors.go`, `internal/s3err/s3err.go`: error codes, statuses and the XML writer.
- `internal/service/write.go`, `read.go`, `listing.go`, `buckets.go`, `names.go`: rules of the catalog.
- `internal/service/multipart.go`, `copy.go`: multipart uploads and their expirer, `CopyObject`, `DeleteObjects`.
- `internal/service/intents.go`: the intent cleaner.
- `internal/service/expiry.go`: the loop of the cleaner and the expirer, which sleeps until the next row expires.
- `internal/service/blobstates.go`: applying blob events and reconciling blob states.
- `internal/repo/*.go`: queries and transactions, pool, migrations; `multipart.go` holds uploads and parts, `blobstates.go` the blob states.
- `internal/outbox/outbox.go`: delivery of blob deletions.
- `internal/clients/blobstore/client.go`: client of `blobstore`, retries, error mapping; `idle.go` holds the idle timeout of transfers, `states.go` the pages of blob states.
- `internal/platform/events`: copied outbox relay and stream consumer.
- `internal/platform/wake`: copied wake-up signals of the outbox worker.
- `internal/migrations/0001_init.sql`: the schema.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- `docs/listing.md`: key ordering, prefix range, delimiter roll-up and skip, marker and continuation token.
- `docs/aws-chunked.md`: the body decoder, trailers, and the integrity checks of a put.
- `docs/write-path.md`: intents, manifest swap, reference counts, copy, the outbox and the cleaners.
- `docs/multipart.md`: the ETag rule, reference accounting at upload, complete, abort and replace, and expiry.
