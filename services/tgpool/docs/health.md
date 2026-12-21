---
covers: [services/tgpool/internal/driver/telegram/errors.go, services/tgpool/internal/linkcheck/linkcheck.go, services/tgpool/internal/service/health.go, services/tgpool/internal/registry/health.go]
---
# Health

How `tgpool` learns which bots, chats and links work, and what it does with that knowledge.
Health changes only from real requests and admin actions (BD-0014). The entities and their administrative states are in [pool-registry.md](pool-registry.md).

## States and derived flags
- Every bot, chat and link has `admin_state`, set only by the owner, and `health`, set only by `tgpool`. Neither changes the other (TGP-13).
- `health` is `pending` (not checked yet), `ok` (the check succeeded and no permanent answer has been seen since) or `dead` (a permanent answer was seen and no check has succeeded since); a dead entity carries a reason.
- Deletion is a tombstone; a deleted entity keeps resolving as unreadable.
- Derived flags are never stored; they are methods of the registry view.
- Usable: not deleted, `admin_state` active and health `ok`. A link is healthy when its health is `ok`; it has no `admin_state`.
- Unreadable: a bot or a chat that is deleted or dead.
- A location is readable when its bot and its chat are both not unreadable.
- A location counts as a healthy copy when it is readable and neither its bot nor its chat is draining.
- A location is adoptable when its chat is not unreadable, its bot is unreadable and its chat is forwardable.
- A chat is forwardable when it has a link with health `ok` whose bot is usable: such a bot can forward the chat's messages without the bot that uploaded them.
- The sets of unreadable, draining and forwardable entities are published to `blobstore` through the pool health route, which `blobstore` reads on each `pool.events` entry; deleted entities are listed as unreadable.

## Classification of answers
- `401`: the token is refused; the bot is dead with reason `unauthorized`.
- `403`: the bot may not act in the chat; the link is dead with reason `forbidden`.
- `400` with `chat not found`: the link is dead with reason `chat_not_found`.
- On a forward, a `403` or a missing chat may come from the source chat. The link that is marked is chosen as described in [telegram-driver.md](telegram-driver.md#forward).
- `400` with `message to forward not found` or `message not found`, on a forward: the source is gone; no health change and the caller gets not found.
- Any other `400`: a request error; no health change.
- `429`: the bot is blocked for `retry_after`; no health change.
- `5xx`, network errors and unparsable answers: transient, retried, never a health change.
- Descriptions are matched in lower case as substrings.
- Only calls about a chat can say something about a link. A file read or a download needs the bot only, so a `403` or a missing chat there changes nothing.

## Permanent answers
- A permanent answer marks health inside the failing call (TGP-13).
- The send loop then chooses a target again; the dead entity is not a candidate, and the answer does not use up an attempt.
- The loop ends in `503 no_target` when no candidate remains.
- Reads and deletes use a fixed bot, so a permanent answer there marks health and fails the call without choosing another bot.

## Chat health
- It is derived after every change of a link, never set directly.
- A chat is dead, with reason `chat_not_found`, when it has at least one link and every link is dead with that reason.
- A chat is `ok` when some link is `ok`; otherwise it is `pending`.

## Sources of change
- A real request: a permanent answer to a send, forward, read or delete marks a bot or link `dead`.
- Changing the bots or the sources of a chat: the check of the links the change creates, and of their bots.
- A check on demand of one link.
- Registering a bot or replacing its token: Telegram has accepted the token, so the bot is `ok`.
- Changing the bots or the sources of a chat, deleting a bot or a chat: chat health is derived again for every chat whose links changed.

## Link check
- It runs for every link that a change of the configuration creates, and on demand for one existing link; it covers the link and its bot.
- It calls `getMe` for the bot. Success sets `ok` and stores the username; `401` sets `dead`.
- When the bot is not dead it calls `getChatMember` for the bot itself, through that bot.
- Status `creator` or `administrator` sets the link `ok` and records the rights: posting is allowed unless forbidden explicitly, deleting needs the delete right.
- An administrator that may not post makes the link dead with reason `no_post_right`.
- Any other status (`member`, `restricted`, `left`, `kicked`) makes the link dead with the status as the reason.
- `chat not found` makes the link dead with reason `chat_not_found`; `403` makes it dead with reason `forbidden`.
- A successful check makes a dead bot and link `ok` and derives chat health again.
- A transient failure leaves a new link `pending`, which is unusable, and leaves an existing link with its health; the answer carries `"checked": false`.
- The overview lists every `pending` link with the advice to check it.

## Effects
- Selection requires health `ok`, so a new link is usable only after a successful check.
- A read of a location whose bot is deleted or dead answers `503 upstream_unavailable`; only a bot id that was never registered answers `404 not_found` (TGP-14).
- A deletion uses the bot of the location while it is usable. Otherwise it uses the usable bot with the lowest id that has a healthy link to the chat with the right to delete. When the chat is unreadable or no such bot exists, the deletion waits parked until a rebuild of the view gives the chat such a bot (see [telegram-driver.md](telegram-driver.md#deletion-queue)).
- The overview lists every dead bot, chat and link as a warning, and the number of failed deletions with a warning when it is above zero.

## Consequences
- A damaged file is found only when it is read or copied.
- A lost chat may stay unnoticed until a send, copy or delete hits it.
- A revoked token is replaced first, then its links are checked.
