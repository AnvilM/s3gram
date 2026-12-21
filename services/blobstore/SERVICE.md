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
It cuts a stream into chunks, seals each chunk and keeps it as a file in `tgpool`; small blobs share a file.
It stores the first file inside a write and forwards the other copies in the background, and it serves verified plaintext ranges back.
`s3` is the only caller; `blobstore` knows nothing about buckets, keys or S3.

## Boundaries
- Owns: chunking, the chunk file format, the data key of every blob and its wrapping, the stored files and their copies, the requirements on copies, the repair schedule of every file group, the place of every chunk inside a stored file, MD5 and SHA-256 of the plaintext, the state of a blob.
- Does not decide whether a blob is still referenced: the caller says when to delete it.
- Does not know Telegram: files are handed to and read from `tgpool`, and a location is kept as `tgpool` gave it.
- Does not choose the (bot, chat) of a file: an upload goes where `tgpool` puts it, and a copy names only the chats that may receive it.
- Does not know why an entity is unreadable: it learns from `tgpool` which bots and chats are unreadable or draining and classifies its files by that (BLB-14, BLB-15).
- Keeps a counted file of every file group in a storage chat and in every forward chat whose sources the group belongs to, by forwarding only (BD-0010, BD-0012).
- Derives the availability of every stored blob (`ok`, `unavailable`, `lost`) and publishes its changes.
- Removes the stored files of a deleted blob from `tgpool` with the purge: first the chunk rows of the blob, then the files of every group that no chunk refers to; the wrapped key is dropped when the blob is deleted.
- A stored file shared by packed blobs is removed only after the last of its chunks is purged (BLB-11).
- After the purge a deleted blob stays as a tombstone row without chunks.
- Never sees an object, only blobs; one object is a list of blobs held by `s3`.

## Interfaces
- Published through the gateway: `GET /admin/v1/storage/usage`, for the `master` caller kind; it counts per (bot, chat) the `ok` stored files and their groups that miss a copy, plus the `bad` files and the groups waiting for repair.
- Internal (`/internal/v1/*`), routes in `internal/api/api.go`: write, read a range and delete a blob, and the capacity for a new write, called by `s3`.
- Consumes the stream `pool.events` of `tgpool`.
- Publishes the stream `blob.events` through an outbox; the internal blob states route lists the blobs that are not `ok`.
- Background workers have no route: the purge physically deletes the files of deleted blobs, the packer uploads the files of small blobs, the replicator makes the missing copies, the health watcher follows `tgpool` through its events.
- A write takes a stream of unknown length and answers with the size, the MD5 and the SHA-256 of the plaintext.
- A write waits out send limits, at most `BLOBSTORE_MAX_LIMIT_WAIT` for one stored file.
- The capacity answer is that of `tgpool`, at least one second while every write slot is taken.
- A read answers with an exact `Content-Length`; a failure after the first byte aborts the connection.
- `GET /healthz`: pings the database only; `tgpool` is not asked.
- Shared conventions: [../../docs/shared.md](../../docs/shared.md).

## Dependencies
- Calls: `tgpool`, to upload a sealed chunk file, forward a stored file into one of several chats, read a byte range of a file, delete a file nobody refers to, fetch the pool health with the chats and their sources, and ask for upload capacity.
- Redis carries `pool.events`, `blob.events` and the wake-up signals of the background workers; the service starts and serves uploads and downloads without it.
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
- BLB-9: every copy of a stored file is made by forwarding and is checked by size and file unique id (BD-0010).
- BLB-11: a stored file and its group are deleted only while no chunk refers to the group.
- BLB-12: a pack holds whole sealed chunk files one after another, so a chunk never spans two stored files and no two chunks overlap.
- BLB-13: only the first file of a group is stored inside a write; every copy is made by the replicator (BD-0012).
- BLB-14: a file whose bot or chat is unreadable or draining never counts as a copy, and repair never deletes a counted file.
- BLB-15: unreadability of an entity never changes the `state` of a stored file; only a verification failure marks a file `bad`.
- BLB-16: availability is derived from the stored files and the pool health and published as differences, in the transaction that saves them (BD-0016).
- BLB-17: stored file rows are removed only after `tgpool` accepted the deletion of every file concerned.
- BLB-18: the replicator takes no action before the pool health was read.

## Failure behavior
- No bot and storage chat can take an upload -> `503 no_target` with `Retry-After`; `tgpool` down -> `503 upstream_unavailable`; the blob is marked `deleted`.
- A send limit during a write -> the upload waits and is sent again; a wait beyond `BLOBSTORE_MAX_LIMIT_WAIT` -> `503 rate_limited` with `Retry-After`.
- A send limit stops a copy of the replicator -> the group is due again after `Retry-After`; the replicator does not wait.
- Every readable copy of a chunk is under a send limit -> `503 rate_limited` before the first byte; after it the read waits, at most `BLOBSTORE_MAX_LIMIT_WAIT` per chunk, then aborts. No copy is marked.
- A transfer with `tgpool` that makes no progress for `BLOBSTORE_IDLE_TIMEOUT` is cancelled and treated as `tgpool` unavailable.
- A missing copy has no usable target -> the group is parked until the pool health is read again; writes and reads are unaffected.
- A forward fails for a passing reason -> the group is tried again after five minutes.
- A source cannot be forwarded from -> the next source chat is asked; with none left the group is parked until the pool health is read again.
- The source message of a forward is gone -> the source is marked `bad` and the repair is tried again after five minutes.
- A forwarded file has another size than the group -> it is deleted and the repair is tried again after five minutes.
- A bot or chat becomes unreadable -> its groups are repaired after `BLOBSTORE_REPAIR_GRACE`, those without a readable copy at once; a bot or chat that starts draining is repaired at once.
- `tgpool` unreachable for the health watcher -> the last known state stays and the event is applied again with a backoff; before the first answer every entity counts as healthy for reads and the replicator waits (BLB-18).
- Redis down -> only background work is delayed: changes of the pool are learned once it is back, newly committed repairs, purges and recomputations of availability wait, and `blob.events` entries stay in the outbox.
- A round of the replicator or the purge fails or makes no progress -> it is run again with a backoff of 5 seconds doubling to 1 hour.
- The recomputation of availability fails -> it is retried with a backoff of 5 seconds doubling to 1 hour.
- A group has no readable or adoptable file -> logged as data loss at error level and parked until the pool health is read again.
- A copy is missing, short or fails its tag during a read -> it is marked `bad`, its group becomes due for repair and the next readable copy is read; a failed call to `tgpool` moves on without marking anything.
- Every readable copy of a chunk is bad -> `502 data_corrupted` before the first byte, an aborted connection after it; no copy is readable because their bots or chats are unreadable -> the group is due for repair at once and the read answers `503 upstream_unavailable` with `Retry-After: 30`.
- A copy fails after the first byte of its chunk was delivered -> it is marked `bad` and the connection is aborted.
- The service stops during a repair -> the claim of the group expires after ten minutes and the group is repaired again.
- The packer stops while a small blob waits for it -> the write fails and its blob is marked `deleted`.
- `tgpool` does not accept the deletion of a file of a purged group -> the rows stay, the group is postponed with a backoff of 5 seconds doubling to 1 hour and the round goes on.
- `tgpool` does not accept the deletion of a bad file -> its row stays and the group is repaired again after five minutes.
- `tgpool` does not accept the deletion of a file that no row refers to -> a group holding the file and no chunk is recorded and the purge repeats the deletion; when the database fails too, the location is logged and the file stays in Telegram.
- The service stops during a purge round -> the next round finishes it, because it finds every file group without chunks.
- `tgpool` unavailable during a write -> `503 upstream_unavailable`; the blob is marked `deleted` and its key dropped.
- `tgpool` unavailable during a read before the first byte -> `503 upstream_unavailable`; after the first byte the connection is aborted.
- A frame fails its tag, a chunk is short or missing, or the wrapped key cannot be opened -> `502 data_corrupted` before the first byte, an aborted connection after it; no unverified plaintext is written.
- The database fails after a chunk was uploaded -> the file is deleted through `tgpool`, the blob is marked `deleted`.
- Write with an id that exists -> `409 conflict`; the existing blob is untouched.
- Write of an empty stream -> `422 validation_failed`; the id is spent and the blob is `deleted`.
- Read of an unknown or `deleted` blob -> `404 not_found`; offset at or after the end -> `422 validation_failed`.
- Delete of an unknown or already deleted blob -> `204`.
- The service stops during a write -> the blob stays `writing` and is never readable; the caller removes it by deleting its id.
- Database unavailable at start -> the service does not start; while it runs, `/healthz` answers `503` when the database fails.
- A master key that is not 32 bytes of base64, a chunk size outside 1 MiB..19 MiB, `chunk size + header + tags` above the stored file limit, a pack limit above the chunk size or `BLOBSTORE_IDLE_TIMEOUT` not above `BLOBSTORE_MAX_LIMIT_WAIT` -> the service does not start.
- `CHANGE_ME` in the master key or the database URL -> the service does not start.

## Code map
- `cmd/blobstore/main.go`: wiring, migrations at startup, the purge, packer, replicator and health watcher workers, the pool event consumer, the availability worker, the event relay, the `healthcheck` argument.
- `internal/config/config.go`: configuration and start-up validation.
- `internal/api/api.go`: routes, range parsing, streaming of reads.
- `internal/api/usage.go`: the admin usage route and the master check.
- `internal/service/service.go`: options, the choice between the large and the small write path, chunk upload, deletion.
- `internal/service/store.go`: upload of a new stored file, waiting for send limits, write capacity, locations of tgpool and of the catalog.
- `internal/service/packer.go`: the packer, group commit of small blobs into packs.
- `internal/service/read.go`: read path, chunk planning, the choice of a copy, error mapping.
- `internal/service/purge.go`: the purge worker.
- `internal/service/drop.go`: deletion of a file that no row refers to, with the fallback group for the purge.
- `internal/service/replicate.go`: the replicator, restore and forward requirements, choice of sources, removal of bad files.
- `internal/service/availability.go`: the availability worker and the pages of blob states.
- `internal/service/poolhealth.go`: the health watcher, the pool event handler, the topology, the classification of locations, the scheduling of repair.
- `internal/service/usage.go`: the usage report.
- `internal/sealed/sealed.go`: the chunk file format, range planning, frame decryption; depends on the standard library only.
- `internal/keys/keys.go`: derivation of the wrapping key, data key generation, wrapping.
- `internal/repo/repo.go`, `internal/repo/repair.go`, `internal/repo/availability.go`, `internal/repo/events.go`, `internal/repo/usage.go`, `internal/repo/db.go`: queries, the repair schedule, availability, the outbox, the usage counts, pool, migrations.
- `internal/migrations/0001_init.sql`: the schema.
- `internal/clients/tgpool/client.go`: client of `tgpool`, retries, error mapping; `idle.go` holds the idle timeout of transfers.
- `internal/platform/events`: copied outbox relay and stream consumer.
- `internal/platform/wake`: copied wake-up signals of the background workers.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- `docs/chunk-format.md`: chunk file layout, frames, nonces, additional data, offsets, the wrapped key.
- `docs/blob-lifecycle.md`: blob states, write, copies of stored files, read, purge.
- `docs/placement.md`: required copies, readable, counted and adoptable files, the replicator, dead bots, the health watcher and draining.
- `docs/packing.md`: which blobs are packed, pack layout, group commit, offsets inside a pack, removal.
