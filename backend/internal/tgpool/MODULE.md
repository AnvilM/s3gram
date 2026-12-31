---
module: tgpool
id: TGP
covers: [backend/internal/tgpool/**]
---
# tgpool

## Purpose
The only module that knows Telegram exists. Everything else sees "put a file, read a byte range of it, delete it".
`blobstore` stores sealed chunk files through it.
It keeps the registry that the owner manages at runtime: bots, chats of the type `inbox` or `storage`, and a link for every (bot, chat) pair.
It chooses the pair a send goes through among the bots and chats that the caller names, and learns from Telegram answers and link checks which bots, chats and links are dead.
It copies a stored file into other chats by forwarding it; bytes are never uploaded twice (BD-0010).
Files are stored only in Telegram, through the cloud Bot API; there is no other storage mode, in dev or anywhere else (BD-0006).

## Boundaries
- Owns: the registry of bots, chats and links with its tables, the sealing of bot tokens, send limits, target selection, health and link checks, forwarding, retries, the download cache, temporary files.
- Owns the format of a location: bot id, chat id, message id, file id, file unique id. Callers store it and hand it back.
- Knows the type of a chat, but not which bots and chats a send may use: the caller names them.
- Does not know: copies, blobs, chunks, encryption, buckets, what a file contains, which blob a file belongs to, or who the caller is.
- Does not decide what to delete or when; it deletes the file it is told to, after it accepted the request.
- State lives in the database (the registry, the queue of accepted deletions), in memory (send limits) and in the data directory (cache, temporary files).

## Interfaces
- Management routes under `/ctl/v1/pool`, in `api/ctl.go`, for the `master` caller kind only; one list or one set of figures each ([route rules](../../../docs/shared.md#management-routes)).
- `POST /ctl/v1/pool/check` checks links at once, all or those of the named bots and chats.
- The deletion queue is listed by state, page by page; its counts, the top errors of failed deletions and its age have their own routes.
- Management reads change nothing: they create no send-limit state and do not ask Telegram.
- For `blobstore`, in `service/pool.go`: put, forward-copy, read a range, accept a delete, the upload capacity and the pool health (bots, chats and links with their health). Its errors are those of `service/errors.go`.
- For `app`: a callback after every registry write (`Writer.OnWrite`), which must not block.
- Shared conventions: [../../../docs/shared.md](../../../docs/shared.md).

## Dependencies
- Calls: the Bot API at `TELEGRAM_API_BASE`; no other module.
- Called by: `blobstore`, `app` (wiring and management routes).
- The master key seals the bot tokens of the registry.
- Data directory: `cache/`, `tmp/`.

## Invariants
- TGP-1: a bot token never reaches a log, an error text, a response or a metric, including the URL inside a Go `*url.Error`; the token is built into a URL in one function only and is never part of a location.
- TGP-2: a file above `MAX_STORED_FILE_BYTES` is refused before anything is sent; the limit is below 20,000,000 bytes and is checked at start (BD-0001).
- TGP-3: a failed or abandoned download leaves no file in `cache/` or `tmp/`.
- TGP-4: an accepted deletion is kept until Telegram confirms it or refuses it for good.
- TGP-5: sends respect the per-bot spacing, the per-chat spacing, the minimum spacing and the window per minute of a (bot, chat) pair, and forwards also the forward share of the bot's rate; a `429` blocks the bot for the full `retry_after`.
- TGP-6: the file name in Telegram is random and there is no caption, so nothing about the content is visible there.
- TGP-7: every route of the module is under `/ctl/v1/pool`.
- TGP-9: a read yields exactly its length or an error, never a short stream with a clean end.
- TGP-10: a bot token is stored only sealed with a key derived from the master key (AES-256-GCM, HKDF-SHA256 with no salt and info `tgs/pool-token`, additional data the decimal bot id); the plaintext exists only in process memory and in the one function that builds a Bot API URL.
- TGP-14: a read or copy that cannot proceed because an entity is not registered or is dead is a failure of the storage, never a missing file.
- TGP-15: a send never waits for a slot; a limit answers `LimitError` with nothing stored (BD-0015).
- TGP-16: a delete returns only after its row is committed.
- TGP-19: a send goes only through a healthy bot and chat of the lists the caller named; uploads only into `inbox`, forwards only into `storage`; a forward needs a healthy link to its source.
- TGP-20: a permanent Telegram answer marks health at once, a transient one never does; the owner cannot set health or any state (BD-0018).
- TGP-21: the link rows are exactly all (bot, chat) pairs and change in the same transaction as the registry.
- TGP-22: deleting an entity removes its row and links; every registration gets a new `registration` value (BD-0019).
- TGP-23: only broken pairs are checked on a timer, with a delay that doubles up to the maximum (BD-0014).

## Failure behavior
- Telegram unreachable or failing after all attempts -> the call fails; nothing is stored.
- No usable bot and usable `inbox` chat of the named lists can take an upload -> `NoTargetError` with a wait of one minute.
- Registry empty -> the application starts; every send answers `NoTargetError` until bots and chats are registered and their links are healthy.
- Unknown or expired file on read -> `ErrNotFound`.
- A permanent answer (refused token, forbidden, chat not found) -> the bot or link is marked dead inside the failing call, the send chooses another target at once and the answer does not use up an attempt; see [docs/health.md](docs/health.md).
- A `403` or a missing chat on a forward -> the bot is asked about the source chat first; the link to the source chat is marked dead when that fails for good or the bot is not an administrator there, otherwise the link to the target chat; another bot is chosen at once.
- Every candidate of a send is dead -> `NoTargetError`; the pool warnings list dead bots and chats.
- No send slot is free for an upload or a forward -> `LimitError` before the body is read; nothing is stored.
- Telegram answers `429` to a send, forward, `getFile` or download -> the bot is blocked for `retry_after` and the call answers `LimitError` at once.
- A location whose bot or chat is not registered or is dead -> the read fails.
- A copy whose source chat is not registered or is dead -> the copy fails; the bot of the source does not have to be registered.
- Forwarding impossible (no usable named bot has healthy links to a target and to the source chat, or the forwarded message is not the source file) -> `ErrCannotForward`; the forwarded message is deleted best effort.
- Source message of a forward gone -> `ErrNotFound`.
- A link check that fails for a transient reason -> no health change, a new link stays `pending` and is checked again later; a forced check answers `"checked": false`.
- A retried upload that failed after Telegram stored it leaves an unreferenced duplicate message; it is accepted and not cleaned.
- Delete while the database fails -> the call fails; the caller keeps its own row and asks again.
- The registry view cannot be rebuilt after a write -> a worker rebuilds it with a backoff; until then selection judges by the previous view.
- Telegram or the bot is unavailable during a deletion -> the row stays `pending` and is tried again with a backoff of 5 seconds doubling to 1 hour; a `429` postpones it by the full `retry_after`.
- A deletion whose chat is unreadable or has no bot that may delete -> the row is `parked` and becomes `pending` after the next rebuild of the registry view that gives the chat such a bot; the rows of a chat that is not registered stay parked until it is registered again.
- A deletion that Telegram refuses for good -> the row is `failed` with its last error and stays in the table.
- The process stops during a deletion attempt -> the row stays due and is tried again after the start.
- Cache directory full or a cache download fails -> the file is read directly or the read fails; no partial file stays.
- Restart -> everything in `tmp/` is removed; `cache/` stays; the registry is loaded from the database.
- A sealed token that the master key cannot open -> the application does not start.
- The listed send limits are those held in memory: only bots and pairs with such state are listed, and a restart empties the lists.
- The database fails or the cache directory cannot be listed while a management route is read -> `500 internal`.

## Code map
- `keys/keys.go`: sealing and opening of bot tokens.
- `registry/model.go`: bots, chats and their types, links, health values and validation.
- `registry/view.go`: the immutable registry view, derived flags, selection of an upload and of a forward, the pool health, warnings.
- `registry/health.go`: derivation of chat health, observations of a check.
- `repo/repo.go`: repository, transactions.
- `repo/registry.go`: queries of bots, chats and links; registration and removal with their links.
- `repo/deletes.go`: the queue of accepted deletions: insert, the due row, postpone, park, listing and figures.
- `service/control.go`: the rules of registry changes, token validation, forced checks and checks on change.
- `service/writer.go`: serialized registry writes, view rebuild and its retry, shared by the management rules and the health sink.
- `service/health.go`: the health sink: marks of bots and links, chat health derivation, outcome of a check.
- `service/service.go`: spooling, size limit, location validation, error mapping, acceptance of a delete.
- `service/pool.go`: the face of the module for `blobstore`, exact-length reads.
- `service/errors.go`: the errors that callers see.
- `service/deleter.go`: the deletion worker, one Telegram attempt per due row, the release of parked rows after a view rebuild.
- `api/api.go`, `api/ctl.go`: management routes and the master check.
- `api/deletes.go`, `service/deletes.go`: the list and figures of the deletion queue.
- `api/limits.go`, `service/limits.go`, `api/cache.go`: send limits and cache use.
- `driver/driver.go`: the storage interface, `Location`, storage errors.
- `driver/util.go`: sleep with a context, exact-length reader.
- `driver/telegram/telegram.go`: the Telegram implementation of the storage interface, forwarding and the blame for its failures, retries, health marks.
- `driver/telegram/errors.go`: classification of Bot API answers.
- `driver/telegram/botapi.go`: Bot API requests, token handling, redaction.
- `linkcheck/linkcheck.go`: the check of a saved link and its bot.
- `linkcheck/recheck.go`: the timer of broken links, their delays, batching of checks.
- `pool/pool.go`: send limits in memory, including the forward share of a bot, and their read-only snapshot.
- `cache/cache.go`: download cache, shared downloads, eviction, its current use.
- `sweep/sweep.go`: emptying `tmp/` at start.

## Topics
- `docs/pool-registry.md`: chat types, links, selection of a target, registration and removal.
- `docs/health.md`: health and derived flags, classification of Telegram answers, the link check, effects on selection, read and delete.
- `docs/telegram-driver.md`: Bot API calls, forwarding, target use, rate limiting and the forward share, retries, range downloads, the cache.
