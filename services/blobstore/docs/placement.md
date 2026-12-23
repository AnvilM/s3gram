---
covers: [services/blobstore/internal/service/replicate.go, services/blobstore/internal/service/poolhealth.go, services/blobstore/internal/service/placement.go, services/blobstore/internal/service/settings.go, services/blobstore/internal/repo/placement.go, services/blobstore/internal/repo/repair.go]
---
# Placement and repair of copies

Which bots and chats serve the blobs, where the copies of a stored file are kept and how a missing copy is made.

## The placement
- The placement lists upload bots, inbox chats, copy bots and storage chats (BD-0023).
- It is global: it applies to every blob.
- It is empty at first; uploads are refused until it names an upload bot and an inbox chat.
- A bot may be in the upload and the copy list at once.
- A file in a chat that is not in the placement does not count: when every chat that holds a file is removed, its blobs are hidden until such a chat is put back.
- Rows of stored files are not removed when a chat or bot leaves the placement or the registry; with the chat back, the files count again.

## Members
- A member is stored with the registration that `tgpool` reported for it when the placement was written.
- Each read of the pool health removes every member whose id and registration are not registered, so a removed bot or chat leaves the placement.
- An entity that is registered again is not put back into the placement.
- A placement write and a read of the pool health never run at the same time, and a write is judged by a fresh read.
- The role of a chat of the placement is its type in the registry.

## Warnings
Each warning is a code and, when it concerns one chat, that chat:
- `no_upload_bot`, `no_inbox_chat`: uploads are unavailable;
- `no_storage_chat`, or `no_copy_bot` when there are storage chats: no copies are made;
- `inbox_without_upload_bot`, `storage_without_copy_bot`: the chat has no healthy bot of that role;
- `copy_source_unreachable`: no copy bot reaches both this storage chat and another chat of the placement.

## Requirements
- A file is present when its state is `ok` and its chat is in the placement.
- A file is readable when it is present, its chat is not dead and its bot is registered and not dead (BLB-20).
- Every file group has a readable file in every storage chat of the placement.
- Inbox chats require nothing; nothing is forwarded into them (BLB-24).
- A copy, as counted for the owner, is a chat of the placement with a usable file of the group, inbox chats included; before the pool health is read, health is not considered (BLB-20).
- Bot lists decide who uploads and who forwards, chat lists decide what data exists: a read may use the file of any healthy registered bot.

## Pool health watcher
- It reads the registry with its health at the start, on each entry of the stream `pool.events`, on reconciliation and on each placement write.
- An event whose revision is applied already changes nothing; an event is acknowledged only after its consequences are committed.
- The first read is retried with a backoff until it succeeds, whether Redis is up or not.
- Each new snapshot of the registry and the placement makes every parked group that misses a requirement due, recomputes availability and wakes the replicator.
- A read that fails keeps the last snapshot.

## Replicator
- It runs when a group becomes due and at the earliest repair time, and repairs up to `BLOBSTORE_REPLICATE_CONCURRENCY` due groups at the same time.
- It is signalled when a group becomes due, see [wake-up signals](../../../docs/shared.md#wake-up-signals).
- A group is claimed by pushing its due time ten minutes forward; a repair that dies leaves the claim to expire.
- A group that no live blob refers to is left to the purge.
- Storage chats without a readable file are filled one by one in id order; a copy made counts for the following ones.
- A source is a present file in a chat that is not dead: readable files first, then files whose bot cannot be used; inside each, inbox chats before storage chats, then by chat id and file row.
- A forward is made by a copy bot of the placement. A file whose bot is gone is restored this way into a storage chat, possibly the same one.
- Each source chat is asked once; a source that cannot be forwarded from is passed over, one whose message is gone is marked `bad`.
- A forwarded file is accepted only when its size equals the group size; otherwise it is deleted.
- When nothing is missing, the `bad` files of the group are deleted through `tgpool` and then their rows removed (BLB-17). An `ok` file is never deleted (BLB-20).
- A group that could not be completed for a passing reason is due again after five minutes.
- A group with no copy bot, source or target is parked until the next snapshot; when one arrived during the repair, it is due at once.
- A group without any `ok` file is logged as data loss at error level.
- The replicator never waits for a send limit: a limited group is due again after the answered wait.
