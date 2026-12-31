---
module: blobstore
id: BLB
covers: [backend/internal/blobstore/**]
---
# blobstore

## Purpose
Stores blobs: opaque byte streams under an id chosen by the caller.
It cuts a stream into chunks, seals each chunk and keeps it as a file in `tgpool`; small blobs share a file.
It stores the first file inside a write and forwards the other copies in the background, and it serves verified plaintext ranges back.
One placement says which bots upload and forward and which chats hold the data.
It knows nothing of S3.

## Boundaries
- Owns: chunking, the chunk file format, the data key of every blob and its wrapping, the placement, the stored files and their copies, the repair schedule of every file group, the place of every chunk inside a stored file, MD5 and SHA-256 of the plaintext, the state and the availability of a blob.
- Does not decide whether a blob is still referenced: the caller says when to delete it.
- Does not know Telegram: files are handed to and read from `tgpool`, and a location is kept as `tgpool` gave it.
- Does not choose the (bot, chat) of a send: it names the bots and chats of the placement and `tgpool` picks among them.
- Does not keep the registry: it reads from `tgpool` which bots, chats and links exist and their health ([placement](docs/placement.md)).
- Keeps a readable file of every file group in every storage chat of the placement, by forwarding only (BD-0010, BD-0012).
- Derives the availability of every stored blob (`ok`, `unavailable`, `hidden`) into `blobs.availability`, which `s3` reads.
- Removes the stored files of a deleted blob from `tgpool` with the purge: first the chunk rows of the blob, then the files of every group that no chunk refers to; the wrapped key is dropped when the blob is deleted.
- A stored file shared by packed blobs is removed only after the last of its chunks is purged (BLB-11).
- After the purge a deleted blob stays as a tombstone row without chunks.
- Never sees an object, only blobs; one object is a list of blobs held by `s3`.

## Interfaces
- Management routes for the `master` caller kind: `/ctl/v1/storage/placement`, where the four member lists are replaced together, and `/ctl/v1/storage/warnings`, the list of warnings of the placement.
- Management routes of the same caller kind: the read-only routes of `api/storage.go`, one list or one set of figures each ([route rules](../../../docs/shared.md#management-routes)).
- `GET /ctl/v1/storage/history` computes written, deleted and live blobs and bytes from the blob rows, tombstones included, per `hour` or `day`; a blob without a plaintext size is left out.
- For `s3`: write, read a range, delete a blob, the capacity for a new write, and deletion inside the transaction of the caller (`DeleteTx`, then `NotifyPurge` after the commit). Its errors are those of `service/errors.go`.
- For `app`: the callbacks and signals of the workers, and `PoolHealth.Refresh`, which succeeds once before anything is served.
- Background workers have no route: the purge physically deletes the files of deleted blobs, the packer uploads the files of small blobs, the replicator makes the missing copies, the availability worker derives the availability, the pool health worker follows the registry.
- A write takes a stream of unknown length and answers with the size, the MD5 and the SHA-256 of the plaintext.
- A write waits out send limits, at most `MAX_LIMIT_WAIT` for one stored file.
- The capacity answer is that of `tgpool`, at least one second while every write slot is taken.
- Shared conventions: [../../../docs/shared.md](../../../docs/shared.md).

## Dependencies
- Calls: `tgpool`, to upload a sealed chunk file, forward a stored file, read a byte range of a file, delete a file nobody refers to, read the registry with its health, and ask for upload capacity. The interface is `Pool` in `service/pool.go`.
- Called by: `s3`, `app` (wiring and management routes).
- The master key wraps the data keys; without it no blob can be decrypted.
- `MAX_STORED_FILE_BYTES` bounds both the packs and the files that `tgpool` accepts.

## Invariants
- BLB-1: a stored file, a chunk file or a pack, is below 20,000,000 bytes; the chunk size and the limit are checked at start and the application refuses to run above it (BD-0001).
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
- BLB-17: stored file rows are removed only after `tgpool` accepted the deletion of every file concerned.
- BLB-20: only a readable file in a chat of the placement counts as a copy; repair never deletes an `ok` file.
- BLB-21: a change of pool, registry or placement never changes the `state` of a stored file; only a verification failure marks a file `bad`.
- BLB-22: availability is derived from stored files, the placement and pool health, and only the differences are saved.
- BLB-24: nothing is forwarded into an `inbox` chat.

## Failure behavior
- The placement has no upload bot or no inbox chat, or no healthy pair of them can take an upload -> `NoTargetError` with its wait.
- `tgpool` fails during a write -> `ErrUnavailable`; the blob is marked `deleted` and its key dropped.
- A send limit during a write -> the upload waits and is sent again; a wait beyond `MAX_LIMIT_WAIT` -> `LimitError`.
- A send limit stops a copy of the replicator -> the group is due again after the wait; the replicator does not wait.
- Every readable copy of a chunk is under a send limit -> `LimitError` before the first byte; after it the read waits, at most `MAX_LIMIT_WAIT` per chunk, then fails. No copy is marked.
- A missing copy has no copy bot, source or target -> the group is parked until the next read of the pool health; writes are unaffected.
- A forward fails for a passing reason -> the group is tried again after five minutes.
- A source cannot be forwarded from -> the next source chat is asked.
- The source message of a forward is gone -> the source is marked `bad` and the repair is tried again after five minutes.
- A forwarded file has another size than the group -> it is deleted and the repair is tried again after five minutes.
- The pool health cannot be read at start -> the application does not start; later the last placement stays and the read is made again with a backoff.
- A placement write with an unknown id or a chat of the wrong type -> `422 validation_failed`.
- A round of the replicator or the purge fails or makes no progress, or the recomputation of availability fails -> it is run again with a backoff of 5 seconds doubling to 1 hour.
- A group has no `ok` file -> logged as data loss at error level and parked.
- A blob is deleted while it is written -> the write fails `ErrConflict` and a file it uploaded and did not record is deleted.
- A copy is missing, short or fails its tag during a read -> it is marked `bad`, its group becomes due for repair and the next readable copy is read; a failed call to `tgpool` moves on without marking anything.
- Every readable copy of a chunk is bad -> `ErrCorrupted` before the first byte, a failed stream after it; the placement has no readable copy -> the group is due for repair at once and the read answers `ErrUnavailable`.
- A copy fails after the first byte of its chunk was delivered -> it is marked `bad` and the stream fails.
- The process stops during a repair -> the claim of the group expires after ten minutes and the group is repaired again.
- The packer stops while a small blob waits for it -> the write fails and its blob is marked `deleted`.
- `tgpool` does not accept the deletion of a file of a purged group -> the rows stay, the group is postponed with a backoff of 5 seconds doubling to 1 hour and the round goes on.
- `tgpool` does not accept the deletion of a bad file -> its row stays and the group is repaired again after five minutes.
- `tgpool` does not accept the deletion of a file that no row refers to -> a group holding the file and no chunk is recorded and the purge repeats the deletion; when the database fails too, the location is logged and the file stays in Telegram.
- The process stops during a purge round -> the next round finishes it, because it finds every file group without chunks.
- A frame fails its tag, a chunk is short or missing, or the wrapped key cannot be opened -> `ErrCorrupted` before the first byte, a failed stream after it; no unverified plaintext is written.
- The database fails after a chunk was uploaded -> the file is deleted through `tgpool`, the blob is marked `deleted`.
- Write with an id that exists -> `ErrConflict`; the existing blob is untouched.
- Write of an empty stream -> `ErrEmpty`; the id is spent and the blob is `deleted`.
- Read of an unknown or `deleted` blob -> `ErrNotFound`; offset at or after the end -> `ErrRange`.
- Delete of an unknown or already deleted blob -> success.
- The process stops during a write -> the blob stays `writing` and is never readable; the caller removes it by deleting its id.
- A history with an unknown metric or step, an empty range or more than 1500 points -> `422 validation_failed`.
- Database unavailable while a management route is read -> `500 internal`.

## Code map
- `api/api.go`, `api/placement.go`: the placement and warning routes.
- `api/storage.go`, `service/storage.go`, `repo/storage.go`: the figures of the storage and the master check.
- `service/history.go`, `repo/history.go`: the history of the blobs.
- `service/service.go`: options, the choice between the large and the small write path, chunk upload, deletion.
- `service/pool.go`: what the module needs of `tgpool`.
- `service/errors.go`: the errors that callers see.
- `service/store.go`: upload of a new stored file, waiting for send limits, write capacity, locations of tgpool and of the catalog.
- `service/packer.go`: the packer, group commit of small blobs into packs.
- `service/read.go`: read path, chunk planning, the choice of a copy, error mapping.
- `service/purge.go`: the purge worker.
- `service/drop.go`: deletion of a file that no row refers to, with the fallback group for the purge.
- `service/replicate.go`: the replicator, choice of sources, removal of bad files.
- `service/availability.go`: the availability worker.
- `service/poolhealth.go`: the pool health worker, publication of the placement.
- `service/placement.go`: the registry and the placement as one snapshot, readability and source order.
- `service/settings.go`: reading and writing the placement; its warnings.
- `sealed/sealed.go`: the chunk file format, range planning, frame decryption; depends on the standard library only.
- `keys/keys.go`: derivation of the wrapping key, data key generation, wrapping.
- `repo/repo.go`, `repo/placement.go`, `repo/repair.go`, `repo/availability.go`: queries, the placement, the repair schedule, availability.

## Topics
- `docs/chunk-format.md`: chunk file layout, frames, nonces, additional data, offsets, the wrapped key.
- `docs/blob-lifecycle.md`: blob states, write, copies of stored files, read, purge, availability.
- `docs/placement.md`: the placement, required copies, readable files, the replicator, the pool health worker.
- `docs/packing.md`: which blobs are packed, pack layout, group commit, offsets inside a pack, removal.
