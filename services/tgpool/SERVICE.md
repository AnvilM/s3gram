---
service: tgpool
id: TGP
port: 8082
db: yes
covers: [services/tgpool/**]
---
# tgpool

## Purpose
The only service that knows Telegram exists. Everything else sees "put a file, read a byte range of it, delete it".
`blobstore` stores sealed chunk files through it.
It keeps the registry that the owner manages at runtime: bots, chats of the type `inbox` or `storage`, and a link for every (bot, chat) pair.
It chooses the pair a send goes through among the bots and chats that the caller names, and learns from Telegram answers and link checks which bots, chats and links are dead.
It copies a stored file into other chats by forwarding it; bytes are never uploaded twice (BD-0010).
It answers statistics about the pool, the queues, the send limits, the cache and its own traffic.
Files are stored only in Telegram, through the cloud Bot API; there is no other storage mode, in dev or anywhere else (BD-0006).

## Boundaries
- Owns: the registry of bots, chats and links with its database, the sealing of bot tokens, send limits, target selection, health and link checks, forwarding, retries, the download cache, temporary files.
- Owns the format of a location: bot id, chat id, message id, file id, file unique id. Callers store it and hand it back.
- Knows the type of a chat, but not which bots and chats a send may use: the caller names them.
- Does not know: namespaces, copies, blobs, chunks, encryption, buckets, what a file contains, which blob a file belongs to, or who the caller is.
- Does not decide what to delete or when; it deletes the file it is told to, after it accepted the request.
- State lives in Postgres (the registry, the queue of accepted deletions and the outbox of pool events), in memory (send limits) and in the data directory (cache, temporary files).
- Owns the statistics of its own data, computed and served here; no other service reads them (BD-0017).

## Interfaces
- Published through the gateway: the management routes under `/ctl/v1/pool`, in `internal/api/ctl.go`, for the `master` caller kind only.
- `POST /ctl/v1/pool/check` checks links at once, all or those of the named bots and chats.
- The current state is `GET /ctl/v1/pool/stats`; `GET /ctl/v1/pool/stats/deletes` lists the rows of the deletion queue of one state, page by page.
- `GET /ctl/v1/pool/stats/series` answers the history of the Bot API attempts and of what `tgpool` does without asking Telegram, see [counting](docs/telegram-driver.md#counting).
- The same route answers the hourly [samples](../../docs/shared.md#statistics) `delete_queue` (dimension: state) and `cache_bytes`.
- Reading statistics changes nothing: it creates no send-limit state and does not ask Telegram.
- Internal (`/internal/v1/*`), routes in `internal/api/api.go`: data files (put, forward-copy, read a range, accept a delete), the pool health (bots, chats and links with their health) and the upload capacity, called by `blobstore`.
- Publishes the stream `pool.events` through an outbox: every change of the registry or of health is announced to `blobstore`.
- `GET /healthz`: healthy while the database answers; Telegram and Redis are not asked.
- Shared conventions: [../../docs/shared.md](../../docs/shared.md).

## Dependencies
- Calls: the Bot API at `TGPOOL_API_BASE`; no other service.
- Called by: `blobstore` (data files), `gateway` (management routes).
- Postgres: the database `tgpool`; `TGPOOL_DATABASE_URL`.
- `TGPOOL_MASTER_KEY` is the master key of the whole system, the same value as `BLOBSTORE_MASTER_KEY`; it seals the bot tokens of the registry.
- Redis carries `pool.events` and the wake-up signals of the deletion worker and the event relay; the service starts and serves uploads and downloads without it.
- Data directory, a named volume private to this service: `cache/`, `tmp/`.

## Invariants
- TGP-1: a bot token never reaches a log, an error text, a response or a metric, including the URL inside a Go `*url.Error`; the token is built into a URL in one function only and is never part of a location.
- TGP-2: a file above `TGPOOL_MAX_FILE_BYTES` is refused before anything is sent; the limit is below 20,000,000 bytes and is checked at start (BD-0001).
- TGP-3: a failed or abandoned download leaves no file in `cache/` or `tmp/`.
- TGP-4: an accepted deletion is kept until Telegram confirms it or refuses it for good.
- TGP-5: sends respect the per-bot spacing, the per-chat spacing, the minimum spacing and the window per minute of a (bot, chat) pair, and forwards also the forward share of the bot's rate; a `429` blocks the bot for the full `retry_after`.
- TGP-6: the file name in Telegram is random and there is no caption, so nothing about the content is visible there.
- TGP-7: every route except `/healthz` is under `/internal/v1/` or `/ctl/v1/pool`; only the `/ctl/v1/pool` prefix is published by the gateway.
- TGP-9: a read answers with an exact `Content-Length`; a failure after the first byte aborts the connection, never a short body.
- TGP-10: a bot token is stored only sealed with a key derived from the master key (AES-256-GCM, HKDF-SHA256 with no salt and info `tgs/pool-token`, additional data the decimal bot id); the plaintext exists only in process memory and in the one function that builds a Bot API URL.
- TGP-14: a read or copy that cannot proceed because an entity is not registered or is dead answers `503 upstream_unavailable`, never `404`.
- TGP-15: a send never waits for a slot; a limit answers `429` with nothing stored (BD-0015).
- TGP-16: a delete answers `204` only after its row is committed.
- TGP-18: statistics never fail or delay a request ([../../docs/shared.md](../../docs/shared.md#statistics)).
- TGP-19: a send goes only through a healthy bot and chat of the lists the caller named; uploads only into `inbox`, forwards only into `storage`; a forward needs a healthy link to its source.
- TGP-20: a permanent Telegram answer marks health at once, a transient one never does; the owner cannot set health or any state (BD-0018).
- TGP-21: the link rows are exactly all (bot, chat) pairs and change in the same transaction as the registry.
- TGP-22: deleting an entity removes its row and links; every registration gets a new `registration` value (BD-0019).
- TGP-23: only broken pairs are checked on a timer, with a delay that doubles up to the maximum (BD-0014).

## Failure behavior
- Telegram unreachable or failing after all attempts -> `503 upstream_unavailable`; nothing is stored.
- No usable bot and usable `inbox` chat of the named lists can take an upload -> `503 no_target` with `Retry-After: 60`.
- Registry empty -> the service starts; every send answers `503 no_target` until bots and chats are registered and their links are healthy.
- Upload larger than the limit -> `413 payload_too_large` before any byte is sent to Telegram.
- Unknown or expired file on read -> `404 not_found`.
- A permanent answer (refused token, forbidden, chat not found) -> the bot or link is marked dead inside the failing call, the send chooses another target at once and the answer does not use up an attempt; see [docs/health.md](docs/health.md).
- A `403` or a missing chat on a forward -> the bot is asked about the source chat first; the link to the source chat is marked dead when that fails for good or the bot is not an administrator there, otherwise the link to the target chat; another bot is chosen at once.
- Every candidate of a send is dead -> `503 no_target`; the overview lists dead bots and chats as warnings.
- No send slot is free for an upload or a forward -> `429 rate_limited` with `Retry-After` before the body is read; nothing is stored.
- Telegram answers `429` to a send, forward, `getFile` or download -> the bot is blocked for `retry_after` and the call answers `429 rate_limited` at once.
- A location whose bot or chat is not registered or is dead -> `503 upstream_unavailable` on a read.
- A copy whose source chat is not registered or is dead -> `503 upstream_unavailable`; the bot of the source does not have to be registered.
- Forwarding impossible (no usable named bot has healthy links to a target and to the source chat, or the forwarded message is not the source file) -> `409 conflict`; the forwarded message is deleted best effort.
- No target chat of a forward is usable -> `503 no_target`.
- Source message of a forward gone -> `404 not_found`.
- A link check that fails for a transient reason -> no health change, a new link stays `pending` and is checked again later; a forced check answers `"checked": false`.
- Offset at or after the end of the file -> `422 validation_failed`.
- A retried upload that failed after Telegram stored it leaves an unreferenced duplicate message; it is accepted and not cleaned.
- Delete while the database fails -> `503`; the caller keeps its own row and asks again.
- Redis down -> only background work is delayed: pool events wait in the outbox and are sent in order, and accepted deletions are carried out, once it is back.
- The registry view cannot be rebuilt after a write -> pool events are held until a rebuild succeeds.
- Telegram or the bot is unavailable during a deletion -> the row stays `pending` and is tried again with a backoff of 5 seconds doubling to 1 hour; a `429` postpones it by the full `retry_after`.
- A deletion whose chat is unreadable or has no bot that may delete -> the row is `parked` and becomes `pending` after the next rebuild of the registry view that gives the chat such a bot; the rows of a chat that is not registered stay parked until it is registered again.
- A deletion that Telegram refuses for good -> the row is `failed` with its last error, stays in the table and is counted as `failed_deletes` in the overview, with a warning.
- Restart -> a claimed row is tried again when its lease of ten minutes ends.
- Failure while streaming a read after its first byte -> the connection is aborted.
- Cache directory full or a cache download fails -> the file is read directly or the read fails; no partial file stays.
- Restart -> everything in `tmp/` is removed; `cache/` stays; the registry is loaded from the database.
- Database unreachable at start, a failed migration, or a sealed token that the master key cannot open -> the service does not start; while it runs, `/healthz` answers `503` when the database fails.
- `CHANGE_ME` in the database URL or the master key, or a master key that is not 32 bytes of base64 -> the service does not start.
- A file limit above 19,999,999 bytes -> the service does not start.
- The send limits in the statistics are those held in memory: only bots and pairs with such state are listed, and a restart empties the lists.
- The database fails or the cache directory cannot be listed while statistics are read -> `500 internal`.

## Code map
- `cmd/tgpool/main.go`: wiring, migrations, emptying `tmp/` at start, the deletion worker, the event relay, the `healthcheck` argument.
- `internal/config/config.go`: configuration and start-up validation.
- `internal/keys/keys.go`: sealing and opening of bot tokens.
- `internal/registry/model.go`: bots, chats and their types, links, health values and validation.
- `internal/registry/view.go`: the immutable registry view, derived flags, selection of an upload and of a forward, the pool health, warnings.
- `internal/registry/health.go`: derivation of chat health, observations of a check.
- `internal/repo/db.go`: connection pool and migrations.
- `internal/repo/repo.go`: repository, transactions.
- `internal/repo/registry.go`: queries of bots, chats and links; registration and removal with their links.
- `internal/repo/deletes.go`: the queue of accepted deletions: insert, claim with a lease, postpone, park, count of failed rows.
- `internal/repo/events.go`: the outbox of pool events.
- `internal/platform/events`: copied outbox relay and stream consumer.
- `internal/platform/wake`: copied wake-up signals of the background workers.
- `internal/migrations/0001_init.sql`: the schema.
- `internal/service/control.go`: the rules of registry changes, token validation, view rebuild, forced checks and checks on change.
- `internal/service/writer.go`: serialized registry writes and view rebuild shared by the management rules and the health sink.
- `internal/service/health.go`: the health sink: marks of bots and links, chat health derivation, outcome of a check.
- `internal/service/service.go`: spooling, size limit, location validation, error mapping, acceptance of a delete.
- `internal/service/traffic.go`: the counters of attempts and events and their metrics.
- `internal/service/snapshots.go`: the gauges that are sampled every hour.
- `internal/service/deleter.go`: the deletion worker, one Telegram attempt per claimed row, the release of parked rows after a view rebuild.
- `internal/api/api.go`: internal routes, JSON decoding, streaming of reads.
- `internal/api/ctl.go`: management routes and the master check.
- `internal/api/stats.go`, `internal/service/stats.go`, `internal/repo/stats.go`: the statistics of the pool and the list of the deletion queue.
- `internal/driver/driver.go`: the storage interface, `Location`, storage errors.
- `internal/driver/util.go`: sleep with a context, exact-length reader.
- `internal/driver/telegram/telegram.go`: the Telegram implementation of the storage interface, forwarding and the blame for its failures, retries, health marks.
- `internal/driver/telegram/observer.go`: what the driver reports about its attempts and events.
- `internal/driver/telegram/errors.go`: classification of Bot API answers.
- `internal/linkcheck/linkcheck.go`: the check of a saved link and its bot.
- `internal/linkcheck/recheck.go`: the timer of broken links, their delays, batching of checks.
- `internal/driver/telegram/botapi.go`: Bot API requests, token handling, redaction.
- `internal/pool/pool.go`: send limits in memory, including the forward share of a bot, and their read-only snapshot.
- `internal/cache/cache.go`: download cache, shared downloads, eviction, its use for the statistics.
- `internal/sweep/sweep.go`: emptying `tmp/` at start.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- `docs/pool-registry.md`: chat types, links, selection of a target, registration and removal.
- `docs/health.md`: health and derived flags, classification of Telegram answers, the link check, effects on selection, read and delete.
- `docs/telegram-driver.md`: Bot API calls, forwarding, target use, rate limiting and the forward share, retries, range downloads, the cache.
