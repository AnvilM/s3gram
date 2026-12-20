---
service: blobstore
id: BLB
port: 8083
db: yes
covers: [services/blobstore/**]
---
# blobstore

## Purpose
Stores blobs: opaque byte streams under an id chosen by the caller.
It cuts a stream into chunks, seals each chunk and keeps it as a file in `tgpool`, one copy per configured copy pool; small blobs share a file.
It stores the first copy inside a write and completes the other copies in the background, and it serves verified plaintext ranges back.
It can also scrub the stored files in the background.
`s3` is the only caller; `blobstore` knows nothing about buckets, keys or S3.

## Boundaries
- Owns: chunking, the chunk file format, the data key of every blob and its wrapping, the stored files and their copies, the copy policy (`BLOBSTORE_COPY_POOLS`), the repair schedule of every file group, the place of every chunk inside a stored file, MD5 and SHA-256 of the plaintext, the state of a blob, the position of the scrub.
- Does not decide whether a blob is still referenced: the caller says when to delete it.
- Does not know Telegram: files are handed to and read from `tgpool`, and a location is kept as `tgpool` gave it.
- Does not choose the (bot, chat) of a file: it names the pool a copy belongs to and the pairs that `tgpool` must avoid, so that copies lie apart.
- Does not know why an entity is unreadable: it learns from `tgpool` which bots and chats are unreadable or draining and classifies its files by that (BLB-14, BLB-15).
- Brings every file group to one counted copy per copy slot with the replicator, forwarding when `tgpool` can and resending otherwise (BD-0010, BD-0012).
- Removes the stored files of a deleted blob from `tgpool` only when the last successful snapshot started after the deletion (BLB-8); until then a deleted blob keeps its chunk rows and its files, only the wrapped key is gone.
- A stored file shared by packed blobs is removed only after the last of its chunks is purged (BLB-11).
- After the purge a deleted blob stays as a tombstone row without chunks.
- Never sees an object, only blobs; one object is a list of blobs held by `s3`.

## Interfaces
- Published through the gateway: `GET /admin/v1/storage/usage`, for the `master` caller kind; it counts the `ok` stored files per bot, chat and pool, the `bad` files and the groups waiting for repair.
- Internal (`/internal/v1/*`), routes in `internal/api/api.go`: write, read a range and delete a blob, called by `s3`.
- Background workers have no route: the purge physically deletes the files of deleted blobs, the packer uploads the files of small blobs, the replicator makes the missing copies, the health watcher follows `tgpool`, the scrub verifies stored files and is off unless it is given a read rate.
- A write takes a stream of unknown length and answers with the size, the MD5 and the SHA-256 of the plaintext.
- A read answers with an exact `Content-Length`; a failure after the first byte aborts the connection.
- `GET /healthz`: pings the database only; `tgpool` is not probed.
- Shared conventions: [../../docs/shared.md](../../docs/shared.md).

## Dependencies
- Calls: `tgpool`, to put a sealed chunk file into a pool, forward a stored file into a pool, read a byte range of a file, delete a file nobody refers to and fetch the pool health.
- Calls: `recovery`, for the start time of the last successful snapshot, which gates the purge.
- Called by: `s3`.
- `BLOBSTORE_MASTER_KEY` is the master key of the whole system; without it no blob can be decrypted.
- `BLOBSTORE_MAX_STORED_FILE_BYTES` is at most `TGPOOL_MAX_FILE_BYTES`, because `tgpool` refuses a larger file.

## Invariants
- BLB-1: a stored file, a chunk file or a pack, is below 20,000,000 bytes; the chunk size and the limit are checked at start and the service refuses to run above it (BD-0001).
- BLB-2: plaintext never leaves the process: only sealed chunk files reach `tgpool`.
- BLB-3: the additional data of a frame covers the header (blob id, chunk index) and the last-frame flag, so chunks cannot be swapped between blobs and a truncated chunk is detected (BD-0002).
- BLB-4: the data key is random per blob; setting a blob `deleted` and dropping its wrapped key is one transaction.
- BLB-5: a read verifies every frame before its plaintext is written to the caller.
- BLB-6: an existing blob id is never overwritten.
- BLB-7: the master key and data keys never reach a log or an error text.
- BLB-8: a blob is physically deleted from Telegram only when it was marked deleted before the start of the last successful snapshot; with no successful snapshot nothing is deleted (BD-0005).
- BLB-9: every copy of a stored file is byte-identical to the first file of its group; a resent copy is verified while it is sent, and a forwarded copy is checked by size and file unique id and by the next scrub pass.
- BLB-10: the scrub reads one stored file at a time, only ciphertext, and does not repair.
- BLB-11: a stored file and its group are deleted only while no chunk refers to the group.
- BLB-12: a pack holds whole sealed chunk files one after another, so a chunk never spans two stored files and no two chunks overlap.
- BLB-13: only the first copy is stored inside a write; every further copy is made by the replicator (BD-0012).
- BLB-14: a file whose bot or chat is unreadable or draining never counts toward a copy slot, and repair never deletes a counted file.
- BLB-15: unreadability of an entity never changes the `state` of a stored file; only a verification failure marks a file `bad`.

## Failure behavior
- `recovery` unreachable, or no snapshot has succeeded yet -> the purge pauses and nothing is deleted from Telegram; reads and writes are unaffected.
- The first copy cannot be stored (no target in the first pool, `tgpool` down) -> `503 upstream_unavailable`; the blob is marked `deleted`.
- A pool of a later slot has no target, or a forward and a resend fail -> the group is tried again after five minutes; writes and reads are unaffected.
- A forward is impossible or its result does not match -> the copy is resent through a readable source.
- A bot or chat becomes unreadable -> its groups are repaired after `BLOBSTORE_REPAIR_GRACE`; a bot or chat that starts draining is repaired at once.
- `tgpool` unreachable for the health watcher -> the last known state stays; before the first answer every entity counts as healthy.
- A group has no readable or adoptable file -> logged as data loss at error level in every repair round; the group is retried after five minutes.
- A copy is missing, short or fails its tag during a read -> it is marked `bad`, its group becomes due for repair and the next readable copy is read; a failed call to `tgpool` moves on without marking anything.
- Every readable copy of a chunk is bad -> `502 data_corrupted` before the first byte, an aborted connection after it; no copy is readable because their bots or chats are unreadable -> `503 upstream_unavailable`.
- A copy fails after the first byte of its chunk was delivered -> it is marked `bad` and the connection is aborted.
- The scrub finds a file that does not match -> the file is marked `bad` and its group becomes due for repair.
- `tgpool` fails during the scrub -> nothing is marked, the group is retried after a minute.
- A resent copy does not match its source -> it is deleted, the source is marked `bad` and the repair is tried again after five minutes.
- The service stops during a repair -> the claim of the group expires after ten minutes and the group is repaired again.
- The packer stops while a small blob waits for it -> the write fails and its blob is marked `deleted`.
- The service stops during a scrub pass -> the cursor is in the database and the pass continues from it.
- `tgpool` fails to delete a purged file -> logged, the rows are removed anyway and the file stays in Telegram.
- The service stops during a purge round -> the next round finishes it, because it finds every file group without chunks.
- `tgpool` unavailable during a write -> `503 upstream_unavailable`; the blob is marked `deleted` and its key dropped.
- `tgpool` unavailable during a read before the first byte -> `503 upstream_unavailable`; after the first byte the connection is aborted.
- A frame fails its tag, a chunk is short or missing, or the wrapped key cannot be opened -> `502 data_corrupted` before the first byte, an aborted connection after it; no unverified plaintext is written.
- The database fails after a chunk was uploaded -> the file is deleted through `tgpool` (best effort), the blob is marked `deleted`.
- Write with an id that exists -> `409 conflict`; the existing blob is untouched.
- Write of an empty stream -> `422 validation_failed`; the id is spent and the blob is `deleted`.
- Read of an unknown or `deleted` blob -> `404 not_found`; offset at or after the end -> `422 validation_failed`.
- Delete of an unknown or already deleted blob -> `204`.
- The service stops during a write -> the blob stays `writing` and is never readable; the caller removes it by deleting its id.
- Database unavailable at start -> the service does not start; while it runs, `/healthz` answers `503` when the database fails.
- A master key that is not 32 bytes of base64, a chunk size outside 1 MiB..19 MiB, `chunk size + header + tags` above the stored file limit, a pack limit above the chunk size, no copy pool, a copy pool named `control` or with an invalid name, or a scrub rate too low to read one stored file within the transfer timeout -> the service does not start.
- `CHANGE_ME` in the master key or the database URL -> the service does not start.

## Code map
- `cmd/blobstore/main.go`: wiring, migrations at startup, the purge, packer, replicator, health watcher and scrub workers, the `healthcheck` argument.
- `internal/config/config.go`: configuration and start-up validation.
- `internal/api/api.go`: routes, range parsing, streaming of reads.
- `internal/api/usage.go`: the admin usage route and the master check.
- `internal/service/service.go`: options, the choice between the large and the small write path, chunk upload, deletion.
- `internal/service/store.go`: upload of the first copy of a stored file, locations of tgpool and of the catalog.
- `internal/service/packer.go`: the packer, group commit of small blobs into packs.
- `internal/service/read.go`: read path, chunk planning, the choice of a copy, error mapping.
- `internal/service/purge.go`: the purge worker and the snapshot gate.
- `internal/service/scrub.go`: the scrub worker, verification of stored files.
- `internal/service/replicate.go`: the replicator, slot matching, forward and resend, removal of bad files.
- `internal/service/poolhealth.go`: the health watcher, the classification of locations, the scheduling of repair for unhealthy entities.
- `internal/service/stream.go`: verified, throttled streaming of a stored file, shared by the replicator and the scrub.
- `internal/service/usage.go`: the usage report.
- `internal/sealed/sealed.go`: the chunk file format, range planning, frame decryption; depends on the standard library only.
- `internal/keys/keys.go`: derivation of the wrapping key, data key generation, wrapping.
- `internal/repo/repo.go`, `internal/repo/scrub.go`, `internal/repo/repair.go`, `internal/repo/usage.go`, `internal/repo/db.go`: queries, the scrub state, the repair schedule, the usage counts, pool, migrations.
- `internal/migrations/0001_init.sql`: the schema.
- `internal/clients/tgpool/client.go`: client of `tgpool`, retries, error mapping.
- `internal/clients/recovery/client.go`: client of `recovery`, the last snapshot start, retries.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- `docs/chunk-format.md`: chunk file layout, frames, nonces, additional data, offsets, the wrapped key.
- `docs/blob-lifecycle.md`: blob states, write, copies of stored files, read, purge, scrub.
- `docs/placement.md`: copy pools and slots, readable, counted and adoptable files, the replicator, the health watcher and draining.
- `docs/packing.md`: which blobs are packed, pack layout, group commit, offsets inside a pack, removal.
