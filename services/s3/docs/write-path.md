---
covers: [services/s3/internal/service/**, services/s3/internal/repo/**, services/s3/internal/outbox/**]
---
# Write path and blob liveness

## Put
- The key and the bucket are validated first; a declared size above `S3_MAX_OBJECT_BYTES` is refused before anything is sent.
- For a body that is not declared empty, `s3` asks `blobstore` for the capacity of the bucket before it reads the body; see [admission](#admission).
- `s3` generates the blob id and commits an upload intent for it before the first byte goes to `blobstore`.
- The body is streamed to `blobstore` under that id, labelled with the bucket; the size cap is enforced while the stream flows.
- `blobstore` answers with the size, MD5 and SHA-256 of the plaintext; the declared digests are checked then ([aws-chunked](aws-chunked.md#declared-digests)).
- One transaction then commits the object; see below.
- An empty body creates an object with an empty manifest and no blob, so it has no intent either.

## Admission
- A wait above `S3_ADMISSION_MAX_WAIT` is `SlowDown`; a missing target is `ServiceUnavailable`; both carry `Retry-After`.
- A rejected upload writes no intent.
- An accepted body is not consumed while `blobstore` waits for a send limit, so the client is slowed down instead of failed (BD-0015).
- Only an exhausted limit wait of `blobstore` answers `SlowDown` after admission.

## Commit transaction
- The bucket row is locked `FOR SHARE`, so a concurrent `DeleteBucket` waits or fails the put.
- An existing object row of the key is locked `FOR UPDATE`.
- The object row is inserted or replaced; the manifest of the replaced object is dropped and the new one inserted.
- The download counts of a replaced object are deleted.
- The intents of the new blobs are locked and a blob recorded as `erased` fails the commit with `ServiceUnavailable`, see [erasure](#erasure).
- The reference count of the new blob is incremented.
- The count of each blob of the dropped manifest is decremented; a blob that reaches zero loses its `blob_refs` row and gets a `blob.delete` outbox row in the same transaction.
- The intent of the new blob is deleted.
- Overwriting a key with the same blob never happens: every put has a new blob id.

## Copy
- A blob belongs to exactly one bucket (BD-0021).
- A copy inside a bucket makes the destination object reference the blobs of the source manifest; no byte is read or sent.
- One transaction locks the source row `FOR SHARE` and the destination row `FOR UPDATE`, in the order of their bucket and key so that opposite copies cannot deadlock.
- A copy onto itself locks the one row `FOR UPDATE`.
- The copy-source conditions are evaluated against the locked source.
- Each blob of the new manifest gains a reference before the replaced manifest of the destination is dropped, so a blob shared by both never reaches zero.
- A blob of the replaced manifest that reaches zero gets an outbox row in the same transaction.
- The copy keeps the source ETag and size; the attributes come from the source, or from the request with the `REPLACE` directive.
- Copying an object onto itself is allowed only with `REPLACE`.
- A copy inside a bucket has no intent, because no blob is written.
- Multipart uploads and their parts: [multipart.md](multipart.md).

## Copy between buckets
- The source object, its manifest and its availability are read in one snapshot and the copy-source conditions are evaluated against it.
- An unavailable source is `ServiceUnavailable` with `Retry-After: 30`; a hidden one is `NoSuchKey`.
- The destination bucket is asked for [admission](#admission) when the manifest is not empty.
- For each manifest entry in order: the source blob is read, a new blob id gets an intent, and the stream is written to `blobstore` with the destination bucket.
- No database lock is held while bytes move.
- One transaction then locks both buckets and both objects, checks that the source row, its ETag, its modification time and its manifest are unchanged, and commits.
  - The destination manifest lists the new blobs in the same order and sizes; ETag and attributes are those of the source, or of the request with `REPLACE`.
  - The new blobs gain their references, the replaced manifest of the destination is dropped, the intents are removed.
- A source that changed, a source blob that disappeared meanwhile and a new blob recorded as `erased` end the copy with `SlowDown` or `ServiceUnavailable` and `Retry-After`; a client repeats the copy.
- On any failure the new blobs are deleted at once and each intent is removed after `blobstore` confirmed the deletion; an intent that stays is handled by the intent cleaner.

## Delete
- `DeleteObject` locks the object, drops its manifest, deletes the object row and queues the blobs that reached zero, in one transaction.
- A missing key and a missing object are not an error.
- `DeleteObjects` deletes each key as `DeleteObject` does, in its own transaction; a failed key is reported and the others go on.
- `DeleteBucket` locks the bucket row `FOR UPDATE` and refuses while any object exists.

## Outbox
- Right after the commit the rows it wrote are tried once in a detached goroutine with `S3_UPSTREAM_TIMEOUT`.
- The outbox worker runs when rows are written and at the earliest next attempt, takes up to `S3_OUTBOX_BATCH` due rows and calls `blobstore` to delete each blob.
- A commit that writes rows is followed by a signal to the worker, see [wake-up signals](../../../docs/shared.md#wake-up-signals).
- A delivered row is removed; a failed row is postponed with a backoff that doubles from 5 s up to 1 h.
- Deleting a blob that `blobstore` does not know succeeds, so a repeated delivery is harmless.

## Intent cleaner
- The cleaner sleeps until the oldest intent is older than `S3_INTENT_TTL`, and one TTL when there is none; no signal is needed, since a new intent always expires later.
- It takes the stale intents in batches.
- For each it asks `blobstore` to delete the blob and removes the intent only after that succeeded.
- An intent that is older than the TTL belongs to a put that did not commit: the commit transaction removes every intent it belongs to.
- A put that fails a digest check, a put cut short and a put that crashed all end this way.

## Workers
- The outbox worker, the intent cleaner and the multipart expirer start with the process and stop when it is told to stop.
- Only the outbox worker is signalled; the cleaner and the expirer sleep until their next row expires.
- An error ends a round, never the loop.
- A round of the cleaner or the expirer that fails or leaves expired rows behind is run again with a backoff that doubles from 5 s up to 1 h.
- On shutdown the HTTP server stops first, then the workers are awaited before the database pool closes.

## Blob states
- `s3` records the availability that `blobstore` publishes, with its revision; a blob without a record is `ok`.
- The states are `ok`, `unavailable`, `hidden` and `erased`.
- A state is applied only to a blob that has a reference or an upload intent, and only with a higher revision.
- The record goes with the last reference of the blob, or with its stale intent.
- Reconciliation runs when the consumer of `blob.events` starts a session: every page of the blob states route is applied, then each record that is not `ok`, is not listed and has a revision up to the watermark becomes `ok` at that revision.
- A hidden object is not listed, answers `NoSuchKey`, is replaced by a put and is removed with its bucket; it is visible again when `blobstore` reports `ok` or `unavailable` for its blobs.

## Erasure
- `erased` means the data of the blob is gone for good.
- Applying it is one transaction. The locks are taken in the order of the writers: the intent of the blob, the buckets `FOR SHARE`, then the objects and uploads `FOR UPDATE`.
  - Every object whose manifest references the blob is removed as `DeleteObject` does: its manifest is dropped, its row is deleted, blobs that reach zero get an outbox row.
  - Every multipart part that references the blob is deleted and its reference released.
  - The passes repeat until nothing references the blob, because a copy that commits meanwhile adds an object.
  - When only an upload intent names the blob, the state is recorded, so that the commit of that upload fails.
- A blob that nothing references and no intent names needs no action: its deletion is already queued.
- The normal outbox deletion of the blob acknowledges the erasure at `blobstore`; no other call is made.
- A write that `blobstore` refuses because its blob is no longer being written is `ServiceUnavailable` with `Retry-After`.
