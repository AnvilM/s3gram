---
covers: [services/tgpool/internal/registry/**, services/tgpool/internal/service/control.go, services/tgpool/internal/repo/**, services/tgpool/internal/migrations/0001_init.sql]
---
# Pool registry

The bots, chats and links that `tgpool` sends through, and how it chooses among them. The registry mirrors real Telegram bots and chats; the owner changes it at runtime through the management routes. The shapes of the objects are the Go types in `internal/registry/model.go`.

## Entities
- A bot is identified by its numeric id, the digits before the first `:` of its token. The token is a mutable credential kept sealed (TGP-10).
- A chat is a Telegram channel or group, identified by its Telegram chat id. Its type is `inbox` or `storage` and never changes while it is registered.
- An `inbox` chat receives uploads. Nothing is forwarded into it; it can be a forward source.
- A `storage` chat receives forwarded copies. Nothing is uploaded into it.
- A bot or a chat has no role and no state set by the owner: it is registered or not (BD-0018).
- A copy of a file is made by `forwardMessage` only; bytes are never uploaded twice (BD-0010).
- Which bots and chats a send may use, and how many copies must exist, is decided by the caller.
- Every registration gets a new `registration` value, so a caller tells a registration of an id from an earlier one.

## Links
- A link is the observed state of one (bot, chat) pair: its health and the rights a check found. The send limits count per pair.
- The link rows are exactly all pairs of the registered bots and chats (TGP-21).
- No route creates or deletes a link directly: a registration inserts its links as `pending`, a removal takes them with it.
- A dead link of a bot that is not a member of a chat is normal.

## Health
- `health` is `pending`, `ok` or `dead`; it is set only by `tgpool`, from what Telegram answers.
- A link also records the rights a check observed: `can_post`, `can_delete`.
- Usable and readable are computed from the view and never stored; their definitions are the methods in `internal/registry/view.go`.
- A location is readable when its bot and its chat are registered and neither is dead.

## The view
- Selection reads an immutable in-memory view of the registry. It is built from the database and rebuilt after every registry write.
- The view holds the opened tokens of the registered bots; they never leave memory.
- The database is the source of truth. A write goes to the database first; writes and rebuilds are serialized.

## Target selection
- Every send names the bots and the chats it may use; an id that is not registered is no candidate (TGP-19).
- An upload chooses among the named usable `inbox` chats and, in each, the named usable bots that have a healthy link to it. It goes round-robin over the chats, then round-robin over the bots of the chosen chat.
- A forward chooses among the named usable `storage` chats. A candidate bot is named, usable, and has healthy links to both the target and the source chat. The source may be of any type, and may be the target. It goes round-robin over the targets, then over the bots.
- A pair under a send limit is skipped.
- When every candidate is limited, nothing is reserved and the answer is the shortest wait among them; a selection never waits.
- The round-robin state lives in memory and starts after the chat and the bot that the previous send of the same kind used.
- The capacity route answers the shortest wait of an upload through the named lists, without reserving a slot or moving the rotation.
- Limits, rotation state and the block after a `429` live in memory outside the view, so they survive a rebuild.

## Warnings
- Dead bots, dead chats and pending links.

## Pool events
- A write that changes registry or health rows adds a `pool.events` entry in the same transaction; a write that changes nothing adds none (BD-0016).
- The revision of an entry is its outbox id.
- The entry is sent only after the view holds the change, so a reader of the pool health that follows the entry sees it.
- The pool health lists every bot with its registration and health, every chat with its registration, type and health, and every link with whether it is healthy.

## Changes by the owner
- A new bot is validated with `getMe` before it is stored; a replaced token must belong to the same bot id.
- A label can be changed; the type of a chat cannot.
- A registration and a change of a bot or chat check its links at once, after the commit and outside the writer lock; a check that cannot be done leaves their health.
- The answer of the change shows the state after the check.
- A removal starts no check.

## Removal
- Deleting a bot or a chat has no precondition. It removes the row and its links in one transaction (TGP-22).
- The same Telegram id can be registered again, and the files of a chat become usable again (BD-0019).
- A read of a file whose bot or chat is not registered answers `503 upstream_unavailable`, never `404`.
- A file of a bot that is not registered can still be forwarded by another bot with healthy links, out of a registered chat that is not dead.
- A deletion in a chat that is not registered is accepted and parked until the chat is registered again.
