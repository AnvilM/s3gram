---
covers: [services/blobstore/internal/repo/availability.go, services/blobstore/internal/service/availability.go, services/blobstore/internal/service/service.go, services/blobstore/internal/service/store.go, services/blobstore/internal/service/read.go, services/blobstore/internal/service/purge.go, services/blobstore/internal/repo/repo.go, services/blobstore/internal/repo/repair.go]
---
# Blob lifecycle

How a blob and its stored files are created, read and removed. Copies and repair are in [placement](placement.md).

## States
- A blob row is `writing`, `stored` or `deleted`, and belongs to one bucket.
- `writing` lasts from the claim of the id until the last chunk is recorded; a blob in this state is never readable.
- `stored` is set together with the size, the MD5 and the SHA-256; only a `stored` blob is readable.
- `deleted` records the time and drops the wrapped key in the same transaction (BLB-4); the row stays as a tombstone.
- A write that fails marks its blob `deleted`; the id is spent and is not reused (BLB-6).
- A blob left `writing` by a stopped service is removed by deleting its id.
- Chunks recorded for a blob that was deleted are removed by the purge like those of any deleted blob.

## Write
- A write is refused before anything is stored when the namespace of the bucket has no upload bot or no inbox chat.
- Every upload, a repeated one included, names the upload bots and inbox chats that the namespace holds at that time.
- The data key is random; its wrapped form is stored with the blob row before the first byte is uploaded.
- Large blobs are cut into chunks; each chunk is sealed and uploaded once, as a stored file of its own, then recorded (BLB-13).
- Recording a chunk is one transaction: the file group, its first stored file and the chunk row; it requires the blob to be `writing`, else the write fails `409`.
- A chunk whose recording fails has its uploaded file deleted through `tgpool`; when `tgpool` does not accept that, a group with the file and no chunk is recorded and the purge deletes it.
- The blob is marked `stored` after its last chunk is recorded.
- A write slot is held while chunk buffers are in use, so `BLOBSTORE_MAX_CONCURRENT_WRITES` bounds the memory of writes.
- A send limit makes the write wait the answered time plus up to a tenth of it and send the same bytes again; this is not a failed attempt.
- The waits of one stored file add up to at most `BLOBSTORE_MAX_LIMIT_WAIT` (BD-0015).
- A stream that ends inside the first `BLOBSTORE_PACK_MAX_BLOB_BYTES` bytes takes the path of [packing](packing.md).

## Copies
- A stored file and its copies form a file group; every member is a `stored_files` row.
- A write uploads each stored file once and returns; its group is committed as due for repair at once, and the replicator forwards the copies (BLB-13, BD-0012).
- Required copies and repair are described in [placement](placement.md).

## Read
- The candidates of a chunk are the readable files of its group for the namespace of the bucket ([placement](placement.md#requirements)).
- Files in inbox chats are tried first, then files in storage chats; inside each by chat id, then file row.
- A file that is missing, has the wrong length or fails verification is marked `bad`, its group becomes due for repair, and the next file is tried.
- A failed call to `tgpool` moves to the next file and marks nothing: it says nothing about the file.
- A copy under a send limit is passed over and not marked. When limits are all that stands in the way, the read answers `503 rate_limited` before the first byte, and waits at a later chunk.
- The first frame of a chunk is verified before the answer starts, so a bad file is replaced before a byte is delivered.
- After the first byte of a chunk was delivered another copy cannot take over: the file is marked `bad` and the connection aborts.
- Every readable copy of a chunk missing or failing verification is `502 data_corrupted`.
- No readable copy, because the namespace, the registry or health leaves none, is `503 upstream_unavailable`; that never marks a file (BLB-21).
- A `bad` file is not read again; the replicator deletes it after the group is complete.

## Purge
- The purge runs when a blob is marked deleted, when a group without chunks is inserted and when a postponed group is due; a round handles up to `BLOBSTORE_PURGE_BATCH` blobs.
- The request that creates the work signals the purge, see [wake-up signals](../../../docs/shared.md#wake-up-signals).
- The chunks of every blob marked deleted are removed; the blob row stays as a tombstone.
- A file group is deleted, with all its stored files, only when no chunk refers to it (BLB-11).
- A group shared by packed blobs therefore lives until the chunk of its last blob is purged.
- The rows of a group are removed only after `tgpool` accepted the deletion of every file of it (BLB-17).
- A group whose deletion `tgpool` did not accept is postponed with a backoff of 5 seconds doubling to 1 hour, tracked by `purge_attempts` and `purge_retry_at`, and the round goes on; only due groups are selected.
- A round cut short is finished by the next one, which finds every group without chunks.

## Availability
Every stored blob has an availability, derived from the files of its chunks, the namespace of its bucket and the pool health (BLB-22).

- Presence and readability of a file are defined in [placement](placement.md#requirements).
- A chunk is `ok` with a readable file, `unavailable` with present files none of which is readable, and `hidden` without a present file.
- A blob takes the worst state of its chunks: `hidden`, then `unavailable`, then `ok`; `hidden` is reversible.
- `erased` is set only by the deletion of a namespace and is final until acknowledged.
- One worker derives it: for every stored blob after a change of the placement, for the blobs of a dirty group after a change of its files or the completion of a write.
- The worker is signalled when a group is marked dirty and when a placement is published; it has no due time of its own.
- Nothing is computed before the first read of the pool health.
- Only differences are saved: the revision counter advances, the blobs take the revision and one `blob.events` entry per blob is written, in one transaction.
- The internal blob states route lists the stored blobs that are not `ok` and the deleted blobs still `erased`, page by page, with the revision of the first page as watermark.

## Counters
- The series metrics are `operations`, `bytes`, `latency`, `events` and `event_duration`.
- An operation is counted once, with `ok` or the code of its error as the outcome; `cancelled` means that its caller left, `cannot_forward` that a source could not be forwarded.
- `write` counts the plaintext bytes of a stored blob.
- `read` is counted when its stream ends, with the plaintext bytes delivered.
- `replicate` is one forward asked of `tgpool`, `pack` one pack, `purge` one file group.
- `limit_wait` is one wait of a write or a read for a send limit.
- `copy_marked_bad` and `tag_failure` are a file marked `bad`, the latter for a frame that fails its tag.
- `data_loss` is counted every time the replicator finds a group without an `ok` file.
- `replication_lag` is the time from the creation of a group to its first extra copy; later copies are not counted.
