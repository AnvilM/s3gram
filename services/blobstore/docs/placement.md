---
covers: [services/blobstore/internal/service/replicate.go, services/blobstore/internal/service/poolhealth.go, services/blobstore/internal/service/usage.go, services/blobstore/internal/repo/repair.go, services/blobstore/internal/repo/usage.go]
---
# Placement and repair of copies

Where the copies of a stored file are kept, how a missing copy is made, and what happens when a bot or chat is lost.

## Requirements
- `tgpool` reports every chat with its type, `storage` or `forward`, and the source chats of a forward chat; sources are storage chats.
- A file group belongs to a storage chat when it has a stored file row in it, in any state, readable or not.
- R1, restore: if at least one storage chat exists, every file group has a counted file in some storage chat.
- R2, forward: for every forward chat that is not draining, every group that belongs to one of its sources has a counted file in that chat.
- A new file is uploaded into one storage chat; every other copy is made by forwarding its message (BD-0010).
- A chat gets at most one counted file of a group.

## Classification of a location
`tgpool` reports which bots and chats are unreadable (dead or deleted), which are draining and which chats can be forwarded from. A location is:
- readable when its bot and its chat are both not unreadable;
- counted when it is readable and neither its bot nor its chat is draining;
- adoptable when its chat is not unreadable, its bot is unreadable and its chat can be forwarded from; such a file can be a source of a forward.

Before the first answer of `tgpool` every entity counts as healthy. A fetch that fails keeps the last known state.

## Health watcher
- The watcher reads the pool health at the start, on each entry of the stream `pool.events` and on reconciliation; repair scheduling follows each read.
- An event whose revision is applied already changes nothing.
- The first read is retried with a backoff until it succeeds, whether Redis is up or not.
- A bot or chat that newly appears as unreadable makes a group with no readable `ok` file due at once and its other groups due after `BLOBSTORE_REPAIR_GRACE`, so that a short outage does not cause copies to be made.
- A bot or chat that newly appears as draining makes its groups due at once.
- Each read makes every parked group that misses a requirement due, so a new chat or source takes effect on stored groups.
- At the first read after the start every listed entity counts as new.
- An event is acknowledged only after the repairs are scheduled.
- The watcher never changes the state of a stored file (BLB-15).

## Replicator
- It runs when a group becomes due and at the earliest repair time, and repairs up to `BLOBSTORE_REPLICATE_CONCURRENCY` due groups at the same time.
- It is signalled when a group becomes due, see [wake-up signals](../../../docs/shared.md#wake-up-signals).
- A group is claimed by pushing its due time ten minutes forward; a repair that dies leaves the claim to expire and the group is taken again.
- Before the first read of the pool health a claimed group is only put off (BLB-18).
- Restore comes first: all storage chats are passed to `tgpool` as targets.
- Then each forward chat that misses the group is the only target of its own forward, in id order; files added in the same repair count.
- Sources, best first: counted files in a source of the target, other counted files, readable draining files, adoptable files. Each source chat is asked once.
- A source that cannot be forwarded from is passed over. A source whose message is gone is marked `bad` and passed over.
- A forwarded file is accepted only when its size equals the group size; otherwise it is deleted.
- When nothing is missing, the `bad` files of the group are deleted through `tgpool` and then their rows removed (BLB-17); the group is no longer due. A counted file is never deleted (BLB-14).
- A group that could not be completed for a passing reason is due again after five minutes.
- A group with no usable source or no usable target is parked: it is not due until a read of the pool health. When the pool health was read during the repair, it is due at once.
- A group with no readable and no adoptable file is logged as data loss at error level in each repair and parked.
- A read that finds no readable copy of a chunk makes its group due at once.
- The replicator never waits for a send limit: a limited group is due again after the answered wait.

## Dead bots and lost chats
- A file id belongs to one bot. When the bot dies, another bot linked to the chat forwards the message to get its own file id, possibly into the same chat.
- A lost storage chat is restored from a surviving copy by a bot that is attached to another storage chat and linked to the chat of that copy.

## Draining
- Draining is set by the owner on a bot or chat in `tgpool`; its files stay readable but no longer count, so the replicator makes replacement copies.
- A draining forward chat requires no copies.
- The operator finishes it by checking `GET /admin/v1/storage/usage` until the entity holds no `ok` files that are needed elsewhere (no pending groups), and then deleting the entity in `tgpool`.
