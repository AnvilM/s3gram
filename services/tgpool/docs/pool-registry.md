---
covers: [services/tgpool/internal/registry/**, services/tgpool/internal/service/admin.go, services/tgpool/internal/service/seed.go, services/tgpool/internal/repo/**, services/tgpool/internal/migrations/0001_init.sql]
---
# Pool registry

The bots, chats and links that `tgpool` sends through, and how it chooses among them. The owner changes them at runtime through the admin routes; the shapes of the objects are the Go types in `internal/registry/model.go` (BD-0008).

## Entities
- A bot is identified by its numeric id, the digits before the first `:` of its token. The token is a mutable credential kept sealed (TGP-10).
- A chat is a Telegram channel or group, identified by its Telegram chat id.
- The role of a chat is a lower-case name that never changes. `data` and `mirror` are conventional names; `control` is reserved for the chats that hold recovery snapshots.
- A pool is the set of chats with one role. A copy of a file is always requested from one pool.
- A link is the right of one bot to act in one chat. There is at most one link per pair, and the send limits count per pair.
- The duties of a link are `ingest` (new files from the host), `replicate` (extra copies) and `control` (recovery snapshots).
- A chat of role `control` accepts exactly the duty `control`; any other chat accepts a non-empty subset of `ingest` and `replicate`.
- The domain of a bot or a chat names a failure domain, typically the Telegram account that owns it. An empty domain means unknown and never conflicts.
- `tgpool` validates only the shape of a role. Which roles exist as copy slots is decided by `blobstore`.

## States
- `admin_state` is set only by the owner. A bot or a chat is `active`, `disabled` or `draining`; a link is `active` or `disabled`.
- `disabled` pauses new sends; the files stay readable and keep counting as healthy copies.
- `draining` pauses new sends and the files stop counting as healthy copies, so that `blobstore` replaces them elsewhere.
- `health` is `pending`, `ok` or `dead`; it is set only by `tgpool` and never by the owner.
- A link also records the rights a probe observed: `can_post`, `can_delete`, `can_pin`.
- Derived flags are computed from the snapshot and never stored: usable, readable, counts, forwardable, adoptable. Their definitions are the methods in `internal/registry/snapshot.go`.
- A location is readable when its bot and its chat are known and neither is deleted or dead.
- A location counts as a healthy copy when it is readable and neither its bot nor its chat is draining.

## The snapshot
- Selection reads an immutable in-memory snapshot of the registry. It is built from the database and replaced after every registry write.
- The snapshot holds the opened tokens of the bots that are not deleted; they never leave memory.
- The database is the source of truth. A write goes to the database first; writes and rebuilds are serialized.

## Target selection
- One function chooses the target of every upload, forward and control upload. Its inputs are the purpose (a duty), the pool, a list of pairs to avoid and, for a forward, the chat of the source.
- Candidates are the links that are usable, whose bot and chat are usable, that carry the duty, whose chat has the role of the pool, and, for a forward, whose bot also has a healthy link to the source chat.
- A chat named by the avoid list is never used.
- Tier 1 drops the bots of the avoid list and every bot or chat whose domain is a domain of an avoided pair.
- Tier 2 drops only the bots of the avoid list; tier 3 keeps all candidates.
- The first non-empty tier is used; with none, the send fails as unavailable.
- Inside the tier the links rotate round-robin, and the first one whose limits allow a send now is taken and its slot reserved.
- When every link of the tier is limited, the call waits for the earliest availability, bounded by the request context, and chooses the tier again after each wait, because the registry may change meanwhile.
- The plan route of the admin API answers what a selection would choose now, without reserving a slot.
- Limits, rotation state and the block after a `429` live in memory outside the snapshot, so they survive a rebuild.

## Bootstrap seeding
- At start, when the registry has no bot row and no chat row, it is seeded from `TGPOOL_BOOTSTRAP_BOT_TOKENS` and `TGPOOL_BOOTSTRAP_CHATS` in one transaction.
- Every seeded bot and chat has the label `bootstrap-<id>` and the domain `bootstrap`.
- Every seeded bot is linked to every seeded chat, with the duty `control` for a chat of role `control` and `ingest` and `replicate` for any other.
- The bootstrap variables are read for nothing else; once a row exists they are ignored.
- An invalid entry or a `CHANGE_ME` token is a start error.
- The seed gives a restore on a clean host the control bot and the control chat it needs; see [../../recovery/docs/restore.md](../../recovery/docs/restore.md).

## Changes by the owner
- A new bot is validated with `getMe` before it is stored; a replaced token must belong to the same bot id.
- A link needs a bot and a chat that exist and are not deleted; its duties are validated against the role of its chat.
- A bot or chat that is deleted answers not found to every change.
- Deleting a link only removes the right; the files uploaded through it stay readable.

## Tombstones
- Deleting a bot or a chat is allowed only while it is `disabled` or `draining`; otherwise `409 conflict`.
- Deletion sets `deleted_at`, wipes the sealed token of a bot and removes the links of the entity, in one transaction (TGP-11).
- The row and its id stay for ever (BD-0009); a deleted id cannot be registered again.
- A file whose bot is deleted answers `503 upstream_unavailable`, never `404`; a bot id that was never registered answers `404 not_found`.
- The overview omits deleted entities unless asked for them.
