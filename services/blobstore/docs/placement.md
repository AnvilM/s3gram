---
covers: [services/blobstore/internal/service/replicate.go, services/blobstore/internal/service/poolhealth.go, services/blobstore/internal/service/stream.go, services/blobstore/internal/service/usage.go, services/blobstore/internal/repo/repair.go, services/blobstore/internal/repo/usage.go]
---
# Placement and repair of copies

Where the copies of a stored file are kept, how a missing copy is made, and what happens when a bot or chat is lost.

## Pools and slots
- A pool is a chat role that `tgpool` knows; `blobstore` only names it.
- `BLOBSTORE_COPY_POOLS` lists one pool per copy slot, in order; the default is the single pool `data`, an example with a mirror is `data,mirror`.
- A file group needs one counted copy per slot. The first slot is filled by the write, the others by the replicator.
- The pool of a stored file is chosen by `blobstore`, recorded on the file and never changes; the role of a chat never changes either.

## Classification of a location
`tgpool` reports which bots and chats are unreadable (dead or deleted), which are draining and which chats can be forwarded from. A location is:
- readable when its bot and its chat are both not unreadable;
- counted when it is readable and neither its bot nor its chat is draining;
- adoptable when its chat is not unreadable, its bot is unreadable and its chat can be forwarded from; such a file can be a source of a forward but not of a resend.

Before the first answer of `tgpool` every entity counts as healthy. A fetch that fails keeps the last known state.

## Health watcher
- Every `BLOBSTORE_POOL_HEALTH_INTERVAL` the watcher fetches the pool health.
- A bot or chat that newly appears as unreadable makes its groups due after `BLOBSTORE_REPAIR_GRACE`, so that a short outage does not cause copies to be made.
- A bot or chat that newly appears as draining makes its groups due at once.
- At the first fetch after the start every listed entity counts as new.
- A scheduling that failed is made again at the next fetch.
- The watcher never changes the state of a stored file (BLB-15).

## Replicator
- It polls every `BLOBSTORE_REPLICATE_INTERVAL` and repairs up to `BLOBSTORE_REPLICATE_CONCURRENCY` due groups at the same time.
- At the start it makes due every group with fewer `ok` files than slots, which covers a pool added to the slots.
- A group is claimed by pushing its due time ten minutes forward; a repair that dies leaves the claim to expire and the group is taken again.
- Slot matching: for each slot in order the replicator takes an unused counted file whose recorded pool is the pool of the slot; slots without one are missing. Counted files beyond the slots are kept (BLB-14).
- For each missing slot the pairs of all counted files and of the copies made in this round are passed to `tgpool` to avoid.
- Sources, best first: readable counted files, readable files being drained, adoptable files.
- A copy is first requested as a forward of a source, asking each source chat once. A forward is accepted only when the stored size equals the group size; otherwise the new file is deleted.
- When forwarding is impossible or fails, the replicator resends: it streams a readable source through `tgpool` at most `BLOBSTORE_REPLICATE_BYTES_PER_SECOND`, hashes the chunk ranges while the bytes pass and uploads them with the pool and the avoided pairs (BLB-9). A source that fails verification is marked `bad` and the next source is tried; a copy that does not match is deleted.
- The new file is recorded with its pool.
- When every slot is filled, the `bad` files of the group are deleted through `tgpool`, best effort, and their rows removed; the group is no longer due. A counted file is never deleted (BLB-14).
- A group that could not be completed, or has no target, is due again after five minutes.
- A group with no readable and no adoptable file is logged as data loss at error level in each round and tried again after five minutes.

## Draining
- Draining is set by the owner on a bot or chat in `tgpool`; its files stay readable but no longer count, so the replicator makes replacement copies elsewhere.
- The operator finishes it by checking `GET /admin/v1/storage/usage` until the entity holds no `ok` files, and then deleting the entity in `tgpool`.
- The usage route counts the `ok` files per bot, chat and pool, the `bad` files and the groups waiting for repair.
