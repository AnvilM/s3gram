---
covers: [services/tgpool/internal/registry/**, services/tgpool/internal/service/admin.go, services/tgpool/internal/repo/**, services/tgpool/internal/migrations/0001_init.sql]
---
# Pool registry

The bots, chats and links that `tgpool` sends through, and how it chooses among them. The owner changes them at runtime through the admin routes; the shapes of the objects are the Go types in `internal/registry/model.go` (BD-0008).

## Entities
- A bot is identified by its numeric id, the digits before the first `:` of its token. The token is a mutable credential kept sealed (TGP-10).
- A chat is a Telegram channel or group, identified by its Telegram chat id.
- The role of a chat is a lower-case name that never changes. `data` and `mirror` are conventional names.
- A pool is the set of chats with one role. A copy of a file is always requested from one pool.
- A link is the right of one bot to act in one chat. There is at most one link per pair, and the send limits count per pair.
- The duties of a link are `ingest` (new files from the host) and `replicate` (extra copies).
- A link accepts a non-empty subset of `ingest` and `replicate`.
- The domain of a bot or a chat names a failure domain, typically the Telegram account that owns it. An empty domain means unknown and never conflicts.
- `tgpool` validates only the shape of a role. Which roles exist as copy slots is decided by `blobstore`.

## States
- `admin_state` is set only by the owner. A bot or a chat is `active`, `disabled` or `draining`; a link is `active` or `disabled`.
- `disabled` pauses new sends; the files stay readable and keep counting as healthy copies.
- `draining` pauses new sends and the files stop counting as healthy copies, so that `blobstore` replaces them elsewhere.
- `health` is `pending`, `ok` or `dead`; it is set only by `tgpool` and never by the owner.
- A link also records the rights a check observed: `can_post`, `can_delete`.
- Derived flags are computed from the view and never stored: usable, readable, counts, forwardable, adoptable. Their definitions are the methods in `internal/registry/view.go`.
- A location is readable when its bot and its chat are known and neither is deleted or dead.
- A location counts as a healthy copy when it is readable and neither its bot nor its chat is draining.

## The view
- Selection reads an immutable in-memory view of the registry. It is built from the database and replaced after every registry write.
- The view holds the opened tokens of the bots that are not deleted; they never leave memory.
- The database is the source of truth. A write goes to the database first; writes and rebuilds are serialized.

## Target selection
- One function chooses the target of every upload and forward. Its inputs are the purpose (a duty), the pool, a list of pairs to avoid and, for a forward, the chat of the source.
- Candidates are the links that are usable, whose bot and chat are usable, that carry the duty, whose chat has the role of the pool, and, for a forward, whose bot also has a healthy link to the source chat.
- A chat named by the avoid list is never used.
- Tier 1 drops the bots of the avoid list and every bot or chat whose domain is a domain of an avoided pair.
- Tier 2 drops only the bots of the avoid list; tier 3 keeps all candidates.
- The first non-empty tier is used; with none, the send fails as `no_target`.
- Inside the tier the links rotate round-robin, and the first one whose limits allow a send now is taken and its slot reserved.
- When every link of the tier is limited, nothing is reserved and the answer is the shortest wait among them; a selection never waits.
- The capacity route answers that wait for an upload into a pool, without reserving a slot or moving the rotation.
- The plan route of the admin API answers what a selection would choose now, without reserving a slot.
- Limits, rotation state and the block after a `429` live in memory outside the view, so they survive a rebuild.

## Warnings
- A chat with an `ingest` bot and no other usable bot with a usable `replicate` link to it is listed as having no second bot with the replicate duty: its files cannot be re-copied out of it once that bot dies.

## Pool events
- A write that changes registry or health rows adds a `pool.events` entry in the same transaction; a write that changes nothing adds none (BD-0016).
- The revision of an entry is its outbox id.
- The entry is sent only after the view holds the change, so a reader of the pool health that follows the entry sees it.

## Changes by the owner
- A new bot is validated with `getMe` before it is stored; a replaced token must belong to the same bot id.
- A link needs a bot and a chat that exist and are not deleted; its duties are validated.
- A bot or chat that is deleted answers not found to every change.
- Deleting a link only removes the right; the files uploaded through it stay readable.

## Tombstones
- Deleting a bot or a chat is allowed only while it is `disabled` or `draining`; otherwise `409 conflict`.
- Deletion sets `deleted_at`, wipes the sealed token of a bot and removes the links of the entity, in one transaction (TGP-11).
- The row and its id stay for ever (BD-0009); a deleted id cannot be registered again.
- A file whose bot is deleted answers `503 upstream_unavailable`, never `404`; a bot id that was never registered answers `404 not_found`.
- The overview omits deleted entities unless asked for them.
