---
covers: [services/tgpool/internal/driver/telegram/errors.go, services/tgpool/internal/prober/prober.go, services/tgpool/internal/service/health.go, services/tgpool/internal/registry/health.go]
---
# Health

How `tgpool` learns which bots, chats and links work, and what it does with that knowledge. The entities and their administrative states are in [pool-registry.md](pool-registry.md).

## States and derived flags
- Every bot, chat and link has `admin_state`, set only by the owner, and `health`, set only by `tgpool`. Neither changes the other (TGP-13).
- `health` is `pending` (not probed yet), `ok` (the last probe or call succeeded) or `dead` (a permanent answer was seen and no probe has succeeded since); a dead entity carries a reason.
- Deletion is a tombstone; a deleted entity keeps resolving as unreadable.
- Derived flags are never stored; they are methods of the registry snapshot.
- Usable: not deleted, `admin_state` active and health `ok`. For a link: active and `ok`.
- Unreadable: a bot or a chat that is deleted or dead.
- A location is readable when its bot and its chat are both not unreadable.
- A location counts as a healthy copy when it is readable and neither its bot nor its chat is draining.
- A location is adoptable when its chat is not unreadable, its bot is unreadable and its chat is forwardable.
- A chat is forwardable when it has a link with health `ok` whose bot is usable: such a bot can forward the chat's messages without the bot that uploaded them.
- The sets of unreadable, draining and forwardable entities are published to `blobstore` through the pool health route; deleted entities are listed as unreadable.

## Classification of answers
- `401`: the token is refused; the bot is dead with reason `unauthorized`.
- `403`: the bot may not act in the chat; the link is dead with reason `forbidden`.
- `400` with `chat not found`: the link is dead with reason `chat_not_found`.
- `400` with `message to forward not found` or `message not found`, on a forward: the source is gone; no health change and the caller gets not found.
- Any other `400`: a request error; no health change.
- `429`: the bot is blocked for `retry_after`; no health change.
- `5xx`, network errors and unparsable answers: transient, retried, never a health change.
- Descriptions are matched in lower case as substrings.
- Only calls about a chat can say something about a link. A file read or a download needs the bot only, so a `403` or a missing chat there changes nothing.

## Permanent answers
- A permanent answer marks health inside the failing call (TGP-13).
- The upload loop then chooses a target again; the dead entity is not a candidate, and the answer does not use up an attempt.
- The loop ends in `503 upstream_unavailable` when no candidate remains.
- Reads and deletes use a fixed bot, so a permanent answer there marks health and fails the call without choosing another bot.

## Chat health
- It is derived after every change of a link, never set directly.
- A chat is dead, with reason `chat_not_found`, when it has at least one link and every link is dead with that reason.
- A chat is `ok` when some link is `ok`; otherwise it is `pending`.

## Probing
- The prober runs once at start, then every `TGPOOL_PROBE_INTERVAL`, and on demand through the admin API.
- Rounds never overlap; a requested round waits for the running one.
- For every bot that is not deleted it calls `getMe`. Success sets `ok` and stores the username; `401` sets `dead`; a transient failure changes nothing.
- For every link whose bot is not dead it calls `getChatMember` for the bot itself, through that bot.
- Status `creator` or `administrator` sets the link `ok` and records the rights: posting is allowed unless forbidden explicitly, deleting needs the delete right, pinning needs the pin right or the edit right.
- An administrator that may not post makes the link dead with reason `no_post_right`.
- Any other status (`member`, `restricted`, `left`, `kicked`) makes the link dead with the status as the reason.
- `chat not found` makes the link dead with reason `chat_not_found`; `403` makes it dead with reason `forbidden`.
- A probe that succeeds revives a dead entity without the owner's help.
- Creating or changing a link probes it at once, best effort; the seed of an empty registry is probed by the first round.

## Effects
- Selection requires health `ok`, so a new entity is usable only after its first successful probe.
- A read or a pin of a location whose bot is deleted or dead answers `503 upstream_unavailable`; only a bot id that was never registered answers `404 not_found` (TGP-14).
- Delete and unpin use the bot of the location while it is usable. Otherwise they use the usable bot with the lowest id that has a healthy link to the chat with the needed right. When the chat is unreadable or no such bot exists, the call is logged and succeeds.
- The overview lists every dead bot, chat and link as a warning.
