---
covers: [services/tgpool/internal/registry/**, services/tgpool/internal/service/admin.go, services/tgpool/internal/repo/**, services/tgpool/internal/migrations/0001_init.sql]
---
# Pool registry

The bots, chats and links that `tgpool` sends through, and how it chooses among them. The owner changes them at runtime through the admin routes; the shapes of the objects are the Go types in `internal/registry/model.go` (BD-0008).

## Entities
- A bot is identified by its numeric id, the digits before the first `:` of its token. The token is a mutable credential kept sealed (TGP-10).
- A chat is a Telegram channel or group, identified by its Telegram chat id. Its type is `storage` or `forward` and never changes.
- A storage chat has bots; new files are uploaded into it through them.
- A forward chat has bots and source chats. It receives forwarded copies of the files of its sources. A source is always a storage chat.
- One bot may be attached to any number of chats of both types.
- A copy of a file is made by `forwardMessage` only; bytes are never uploaded twice (BD-0010).
- `tgpool` knows the type and the sources of every chat. How many copies of a file must exist, and where, is decided by `blobstore`.

## Links
- A link is the observed state of one (bot, chat) pair: its health and the rights a check found. There is at most one link per pair, and the send limits count per pair.
- The link rows are exactly these pairs: every (bot, chat) attached to the chat, and every (bot, source chat) for each bot of a forward chat (TGP-17).
- The pairs are derived from the chat configuration; no route creates or deletes a link directly.
- A change of the configuration inserts the links it implies as `pending` and deletes the links it stops implying, in the same transaction. Existing links keep their health and rights.
- Every bot must be an administrator with the right to post in every linked chat, the source chats included. One check rule serves all links.

## States
- `admin_state` is set only by the owner. A bot or a chat is `active`, `disabled` or `draining`; a link has none.
- `disabled` pauses new sends; the files stay readable and keep counting as healthy copies.
- `draining` pauses new sends and the files stop counting as healthy copies, so that `blobstore` makes copies elsewhere.
- `health` is `pending`, `ok` or `dead`; it is set only by `tgpool` and never by the owner.
- A link also records the rights a check observed: `can_post`, `can_delete`.
- Derived flags are computed from the view and never stored: usable, readable, counts, forwardable, adoptable. Their definitions are the methods in `internal/registry/view.go`.
- A location is readable when its bot and its chat are known and neither is deleted or dead.
- A location counts as a healthy copy when it is readable and neither its bot nor its chat is draining.

## The view
- Selection reads an immutable in-memory view of the registry. It is built from the database and rebuilt after every registry write.
- A chat in the view carries its bot ids and its source chat ids, in id order.
- The view holds the opened tokens of the bots that are not deleted; they never leave memory.
- The database is the source of truth. A write goes to the database first; writes and rebuilds are serialized.

## Target selection
- An upload chooses among the usable storage chats and, in each, the usable bots that have a healthy link to it. It goes round-robin over the chats, then round-robin over the bots of the chosen chat.
- A forward is given the allowed target chats by the caller. A candidate bot is attached to the target, usable, and has healthy links to both the target and the source chat. The source and a target may be the same chat. It goes round-robin over the targets, then over the bots.
- A pair under a send limit is skipped.
- When every candidate is limited, nothing is reserved and the answer is the shortest wait among them; a selection never waits.
- The round-robin state lives in memory and starts after the chat and the bot that the previous send of the same kind used.
- The capacity route answers the shortest wait of an upload, without reserving a slot or moving the rotation.
- Limits, rotation state and the block after a `429` live in memory outside the view, so they survive a rebuild.

## Dead bots and lost chats
- A `file_id` belongs to one bot. When that bot dies, another bot with a healthy link to the chat forwards the message and gets its own `file_id`; the target may be the same chat.
- A lost storage chat is restored by a bot that is attached to another storage chat and linked to the chat of a surviving copy.

## Warnings
- Dead bots, chats and links, and pending links.
- No usable storage chat.
- A chat without bots, and a forward chat without sources.
- A storage chat that is a source of no forward chat.
- A (forward chat, source) pair for which no usable bot has healthy links to both.
- A chat with exactly one usable bot: its files cannot be forwarded out of it once that bot dies.
- A storage chat that could not be restored: no forward chat that has it as a source has a healthy link to a bot of another storage chat.

## Pool events
- A write that changes registry or health rows adds a `pool.events` entry in the same transaction; a write that changes nothing adds none (BD-0016).
- A change of the configuration of a chat adds one entry, whatever number of rows it changes.
- The revision of an entry is its outbox id.
- The entry is sent only after the view holds the change, so a reader of the pool health that follows the entry sees it.
- The pool health lists, besides the unreadable, draining and forwardable sets, every chat that is not deleted with its type, its state and its source chat ids.

## Changes by the owner
- A new bot is validated with `getMe` before it is stored; a replaced token must belong to the same bot id.
- The bots of a chat and the sources of a forward chat are each replaced as a whole list. An empty list is valid.
- A list may name only bots and chats that exist and are not deleted, each once. Sources are accepted only on a forward chat and only when they are storage chats.
- The links the change creates are checked at once, after the commit and outside the writer lock; a check that cannot be done leaves them `pending`.
- A bot or chat that is deleted answers not found to every change.
- Detaching a bot or dropping a source stops sends through the pair; the files uploaded through it stay readable.

## Tombstones
- Deleting a bot or a chat is allowed only while it is `disabled` or `draining`; otherwise `409 conflict`.
- Deletion sets `deleted_at` and wipes the sealed token of a bot. It deletes the attachments of the entity: for a bot its chat bots; for a chat its bots and its sources, and its place among the sources of other chats. The links follow, all in one transaction (TGP-11).
- The row and its id stay for ever (BD-0009); a deleted id cannot be registered again.
- A file whose bot is deleted answers `503 upstream_unavailable`, never `404`; a bot id that was never registered answers `404 not_found`.
- The overview omits deleted entities unless asked for them.
