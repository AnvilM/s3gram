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
`blobstore` stores sealed chunk files through it; `recovery` stores snapshot parts and the pinned manifest through it.
It keeps the registry of bots, chats and links that the owner manages at runtime, chooses the pair a send goes through, and learns from Telegram answers and probes which bots, chats and links are dead.
It can also copy a stored file into another chat by forwarding it.
Files are stored only in Telegram, through the cloud Bot API; there is no other storage mode, in dev or anywhere else (BD-0006).

## Boundaries
- Owns: the registry of bots, chats and links with its database, the sealing of bot tokens, send limits, target selection, health and probing, forwarding, retries, the download cache, temporary files, the control chat documents, the export and import of the registry document (BD-0008, BD-0011).
- Owns the format of a location: bot id, chat id, message id, file id, file unique id. Callers store it and hand it back.
- Does not know: blobs, chunks, encryption, buckets, what a file contains, which blob a file belongs to, how many copies exist, or who the caller is.
- Does not decide what to delete or when; it deletes the file it is told to.
- State lives in Postgres (the registry), in memory (send limits) and in the data directory (cache, temporary files).

## Interfaces
- Published through the gateway: the admin routes under `/admin/v1/pool`, in `internal/api/admin.go`, for the `master` caller kind only.
- Internal (`/internal/v1/*`), routes in `internal/api/api.go`: data files (put, forward-copy, read a range, delete) and the pool health sets are called by `blobstore`; control documents (targets, put, pin, unpin, list the pinned ones) and the registry document (export, import) are called by `recovery`.
- `GET /healthz`: healthy while the database answers; Telegram is not probed.
- Shared conventions: [../../docs/shared.md](../../docs/shared.md).

## Dependencies
- Calls: the Bot API at `TGPOOL_API_BASE`; no other service.
- Called by: `blobstore` (data files), `recovery` (control documents), `gateway` (admin routes).
- Postgres: the database `tgpool`; `TGPOOL_DATABASE_URL`.
- `TGPOOL_MASTER_KEY` is the master key of the whole system, the same value as `BLOBSTORE_MASTER_KEY`; it seals the bot tokens of the registry.
- Data directory, a named volume private to this service: `cache/`, `tmp/`.

## Invariants
- TGP-1: a bot token never reaches a log, an error text, a response or a metric, including the URL inside a Go `*url.Error`; the token is built into a URL in one function only and is never part of a location.
- TGP-2: a file above `TGPOOL_MAX_FILE_BYTES` is refused before anything is sent; the limit is below 20,000,000 bytes and is checked at start (BD-0001).
- TGP-3: a failed or abandoned download leaves no file in `cache/` or `tmp/`.
- TGP-4: delete is best effort and never fails the caller because of the storage.
- TGP-5: sends respect the per-bot spacing, the per-chat spacing and the per-pair window per minute; a `429` blocks the bot for `retry_after`.
- TGP-6: the file name in Telegram is random and there is no caption, so nothing about the content is visible there.
- TGP-7: every route except `/healthz` is under `/internal/v1/` or `/admin/v1/pool`; only the `/admin/v1/pool` prefix is published by the gateway.
- TGP-9: a read answers with an exact `Content-Length`; a failure after the first byte aborts the connection, never a short body.
- TGP-10: a bot token is stored only sealed with a key derived from the master key (AES-256-GCM, HKDF-SHA256 with no salt and info `tgs/pool-token`, additional data the decimal bot id); the plaintext exists only in process memory and in the one function that builds a Bot API URL.
- TGP-11: bots and chats are never removed from the registry; deletion is a tombstone that keeps the id and wipes the token (BD-0009).
- TGP-12: a send, forward or control upload uses only a link that is usable for its purpose and pool; a chat named by `avoid` is never used.
- TGP-13: a permanent Telegram answer marks health at once, a transient one never does, and health and `admin_state` never change each other.
- TGP-14: a read, delete or copy that cannot proceed because of an unreadable entity answers `503 upstream_unavailable`, never `404`.
- TGP-15: the registry document carries tokens only sealed, and an import never revives a tombstone (BD-0011).

## Failure behavior
- Telegram unreachable or failing after all attempts -> `503 upstream_unavailable`; nothing is stored.
- No link is usable for the purpose and pool of an upload, or no control target exists -> `503 upstream_unavailable`; the overview of the pool lists a warning.
- A control target that cannot be looked up -> reported as a failure in the list of pinned documents; the other targets are still listed.
- A control upload that names a chat that is not a control target -> `422 validation_failed`.
- A registry document that is invalid, or holds a token that the master key cannot open -> `422 validation_failed`; nothing is imported.
- Registry empty and no bootstrap variables -> the service starts; every send answers `503 upstream_unavailable` until bots, chats and links are registered.
- Upload larger than the limit -> `413 payload_too_large` before any byte is sent to Telegram.
- Unknown or expired file on read -> `404 not_found`; a bot id that was never registered is `404 not_found` too.
- A permanent answer (refused token, forbidden, chat not found) -> the bot or link is marked dead inside the failing call, the send chooses another target at once and the answer does not use up an attempt; see [docs/health.md](docs/health.md).
- Every candidate of a send is dead -> `503 upstream_unavailable` and the overview lists the dead entities as warnings.
- A location whose bot is deleted or dead -> `503 upstream_unavailable`; a chat that is dead or deleted makes delete and unpin succeed silently.
- Forwarding impossible (no bot of the pool is a member of the source chat, or the forwarded message is not the source file) -> `409 conflict`; the forwarded message is deleted best effort.
- Source message of a forward gone -> `404 not_found`.
- A probe that fails for a transient reason -> no health change; the next round tries again.
- Offset at or after the end of the file -> `422 validation_failed`.
- A retried upload that failed after Telegram stored it leaves an unreferenced duplicate message; it is accepted and not cleaned.
- Delete fails -> logged, the caller still gets `204`.
- Failure while streaming a read after its first byte -> the connection is aborted.
- Cache directory full or a cache download fails -> the file is read directly or the read fails; no partial file stays.
- Restart -> everything in `tmp/` is removed; `cache/` stays; the registry is loaded from the database.
- Database unreachable at start, a failed migration, or a sealed token that the master key cannot open -> the service does not start; while it runs, `/healthz` answers `503` when the database fails.
- `CHANGE_ME` in the database URL, the master key or a bootstrap token, a master key that is not 32 bytes of base64, or a malformed bootstrap entry -> the service does not start.
- A file limit above 19,999,999 bytes -> the service does not start.

## Code map
- `cmd/tgpool/main.go`: wiring, migrations, the bootstrap seed, the first registry snapshot, the temp sweep, the `healthcheck` argument.
- `internal/config/config.go`: configuration and start-up validation.
- `internal/keys/keys.go`: sealing and opening of bot tokens.
- `internal/registry/model.go`: bots, chats, links, duties, states and their validation.
- `internal/registry/snapshot.go`: the immutable registry view, derived flags, target selection, control targets, pool health sets, warnings.
- `internal/registry/health.go`: derivation of chat health, observations of a probe round.
- `internal/registry/export.go`: the registry document, export from a snapshot, validation.
- `internal/repo/db.go`: connection pool and migrations.
- `internal/repo/repo.go`: repository, transactions, the bootstrap seed insert.
- `internal/repo/registry.go`: queries of bots, chats and links.
- `internal/repo/tombstone.go`: tombstoning of bots and chats.
- `internal/repo/transfer.go`: the upsert of an imported registry document.
- `internal/migrations/0001_init.sql`: the schema.
- `internal/service/admin.go`: the rules of registry changes, token validation, snapshot rebuild, dry-run of a selection, probe on demand.
- `internal/service/writer.go`: serialized registry writes and snapshot rebuild shared by the admin and the health sink.
- `internal/service/health.go`: the health sink: marks of bots and links, chat health derivation, outcome of a probe round.
- `internal/service/seed.go`: the bootstrap seed of an empty registry.
- `internal/service/transfer.go`: export and import of the registry document, the probe round after an import.
- `internal/service/service.go`: spooling, size limit, location validation, error mapping, best-effort delete.
- `internal/api/api.go`: internal routes, JSON decoding, streaming of reads.
- `internal/api/admin.go`: admin routes and the master check.
- `internal/driver/driver.go`: the storage interface, `Location`, storage errors.
- `internal/driver/util.go`: sleep with a context, exact-length reader.
- `internal/driver/telegram/telegram.go`: the Telegram implementation of the storage interface, forwarding, retries, health marks.
- `internal/driver/telegram/errors.go`: classification of Bot API answers.
- `internal/prober/prober.go`: the background probe of bots and links.
- `internal/driver/telegram/botapi.go`: Bot API requests, token handling, redaction.
- `internal/pool/pool.go`: send limits in memory.
- `internal/cache/cache.go`: download cache, shared downloads, eviction.
- `internal/sweep/sweep.go`: removal of stale temp files.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- `docs/pool-registry.md`: entities, states, duties, target selection, bootstrap seeding, tombstones.
- `docs/health.md`: health and derived flags, classification of Telegram answers, probing, effects on selection, read and delete.
- `docs/telegram-driver.md`: Bot API calls, target use, rate limiting, retries, range downloads, the cache.
- `docs/control-documents.md`: control targets, the control chat and pinning, the registry document.
