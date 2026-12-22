---
covers: [services/tgpool/internal/driver/telegram/errors.go, services/tgpool/internal/linkcheck/linkcheck.go, services/tgpool/internal/linkcheck/recheck.go, services/tgpool/internal/service/health.go, services/tgpool/internal/registry/health.go]
---
# Health

How `tgpool` learns which bots, chats and links work, and what it does with that knowledge.
Health changes from real requests, owner actions and checks of broken links (BD-0014). The entities are in [pool-registry.md](pool-registry.md).

## Health and derived flags
- Every bot, chat and link has `health`, set only by `tgpool` (TGP-20).
- `health` is `pending` (not checked yet), `ok` (the check succeeded and no permanent answer has been seen since) or `dead` (a permanent answer was seen and no check has succeeded since); a dead entity carries a reason.
- Derived flags are never stored; they are methods of the registry view.
- Usable: health `ok`. A link is healthy when its health is `ok`.
- Unreadable: a bot or a chat that is dead. An id that is not registered is unreadable too.
- A location is readable when its bot and its chat are both not unreadable.
- The pool health route publishes the health of every bot and chat, and whether every link is healthy, to `blobstore`, which reads it on each `pool.events` entry.
- Which files count as copies and which can be a source of a forward is decided by `blobstore` ([placement](../../blobstore/docs/placement.md)).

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
- A permanent answer marks health inside the failing call (TGP-20).
- The send loop then chooses a target again; the dead entity is not a candidate, and the answer does not use up an attempt.
- The loop ends in `503 no_target` when no candidate remains.
- Reads and deletes use a fixed bot, so a permanent answer there marks health and fails the call without choosing another bot.

## Chat health
- It is derived after every change of a link, never set directly.
- A chat is dead, with reason `chat_not_found`, when it has at least one link and every link is dead with that reason.
- A chat is `ok` when some link is `ok`; otherwise it is `pending`.

## Sources of change
- A real request: a permanent answer to a send, forward, read or delete marks a bot or link `dead`.
- Registering or changing a bot or a chat: the check of its links, and of their bots.
- A forced check of all links or of those of named bots and chats.
- The periodic check of broken links.
- Registering a bot or replacing its token: Telegram has accepted the token, so the bot is `ok`.
- Registering or deleting a bot: chat health is derived again for every chat.

## Link check
- It covers a link and its bot.
- It calls `getMe` for the bot. Success sets `ok` and stores the username; `401` sets `dead`.
- When the bot is not dead it calls `getChatMember` for the bot itself, through that bot.
- Status `creator` or `administrator` sets the link `ok` and records the rights: posting is allowed unless forbidden explicitly, deleting needs the delete right.
- An administrator that may not post makes the link dead with reason `no_post_right`.
- Any other status (`member`, `restricted`, `left`, `kicked`) makes the link dead with the status as the reason.
- `chat not found` makes the link dead with reason `chat_not_found`; `403` makes it dead with reason `forbidden`.
- A successful check makes a dead bot and link `ok` and derives chat health again.
- A transient failure leaves a new link `pending`, which is unusable, and leaves an existing link with its health; a forced check answers `"checked": false`.
- The overview lists every `pending` link with the advice to check it.

## Forced check
- Without a filter it checks every link; bot ids and chat ids limit it, and both together select their pairs.
- It ignores health and delays and answers after the check.
- An id that is not registered refuses the whole check.

## Periodic check
- A pair is broken when its link is not `ok` or its bot is `dead`; a dead bot may still have `ok` links.
- With no broken pair nothing is asked.
- The first check of a broken pair comes one minimum delay after it is seen; each check that leaves it broken doubles the delay up to the maximum (TGP-23).
- A dead link of a bot that was never added to a chat is normal and stays at the maximum delay.
- Every check of a pair on change or by force starts its delay anew; a restart does too.

## Batches
- All checks but the real requests run one bot at a time, at most 10 links a call with a pause between calls, so that they take turns.

## Effects
- Selection requires health `ok`, so a new link is usable only after a successful check.
- A read of a location whose bot or chat is not registered or is dead answers `503 upstream_unavailable` (TGP-14).
- A deletion uses the bot of the location while it is usable. Otherwise it uses the usable bot with the lowest id that has a healthy link to the chat with the right to delete. When the chat is unreadable or no such bot exists, the deletion waits parked until a rebuild of the view gives the chat such a bot (see [telegram-driver.md](telegram-driver.md#deletion-queue)).
- The overview lists every dead bot and chat and every pending link as a warning, and the number of failed deletions with a warning when it is above zero.

## Consequences
- A damaged file is found only when it is read or copied.
- A lost chat whose links are `ok` may stay unnoticed until a send, copy or delete hits it, or it is checked by force.
- A revoked token is replaced by the owner; the change checks its links.
