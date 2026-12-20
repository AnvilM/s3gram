---
service: tgpool
id: TGP
port: 8082
db: none
covers: [services/tgpool/**]
---
# tgpool

## Purpose
The only service that knows Telegram exists. Everything else sees "put a file, read a byte range of it, delete it".
`blobstore` stores sealed chunk files through it; `recovery` stores snapshot parts and the pinned manifest through it.
Files are stored only in Telegram, through the cloud Bot API; there is no other storage mode, in dev or anywhere else (BD-0006).

## Boundaries
- Owns: the pool of bots and data chats, send rate limits, retries, the download cache, temporary files, the control chat documents.
- Owns the format of a location: bot id, chat id, message id, file id, file unique id. Callers store it and hand it back.
- Does not know: blobs, chunks, encryption, buckets, what a file contains, or who the caller is.
- Does not keep state in a database; the state it needs is its configuration, in-memory limiters and files in its data directory.
- Does not decide what to delete or when; it deletes the file it is told to.

## Interfaces
- Published through the gateway: none.
- Internal (`/internal/v1/*`), routes in `internal/api/api.go`: data files (put, read a range, delete) are called by `blobstore`; control documents (put, pin, unpin, read the pinned one) are called by `recovery`.
- `GET /healthz`: healthy whenever the process runs, because Telegram is not probed.
- Shared conventions: [../../docs/shared.md](../../docs/shared.md).

## Dependencies
- Calls: the Bot API at `TGPOOL_API_BASE`; no other service.
- Called by: `blobstore` (data files), `recovery` (control documents).
- Data directory, a named volume private to this service: `cache/`, `tmp/`.

## Invariants
- TGP-1: a bot token never reaches a log, an error text, a response or a metric, including the URL inside a Go `*url.Error`; the token is built into a URL in one function only and is never part of a location.
- TGP-2: a file above `TGPOOL_MAX_FILE_BYTES` is refused before anything is sent; the limit is below 20,000,000 bytes and is checked at start (BD-0001).
- TGP-3: a failed or abandoned download leaves no file in `cache/` or `tmp/`.
- TGP-4: delete is best effort and never fails the caller because of the storage.
- TGP-5: sends respect the per-bot spacing, the per-chat spacing and the per-chat window per minute; a `429` blocks the bot for `retry_after`.
- TGP-6: the file name in Telegram is random and there is no caption, so nothing about the content is visible there.
- TGP-7: every route except `/healthz` is under `/internal/v1/`; the service is never published.
- TGP-9: a read answers with an exact `Content-Length`; a failure after the first byte aborts the connection, never a short body.

## Failure behavior
- Telegram unreachable or failing after all attempts -> `503 upstream_unavailable`; nothing is stored.
- Upload larger than the limit -> `413 payload_too_large` before any byte is sent to Telegram.
- Unknown or expired file on read -> `404 not_found`.
- Offset at or after the end of the file -> `422 validation_failed`.
- A retried upload that failed after Telegram stored it leaves an unreferenced duplicate message; it is accepted and not cleaned.
- Delete fails -> logged, the caller still gets `204`.
- Failure while streaming a read after its first byte -> the connection is aborted.
- Cache directory full or a cache download fails -> the file is read directly or the read fails; no partial file stays.
- Restart -> everything in `tmp/` is removed; `cache/` stays.
- `CHANGE_ME` in the bot tokens -> the service does not start.
- A limit above 19,999,999 bytes, no bots, no data chats, or duplicate bot ids -> the service does not start.

## Code map
- `cmd/tgpool/main.go`: wiring, the temp sweep, the `healthcheck` argument.
- `internal/config/config.go`: configuration and start-up validation.
- `internal/api/api.go`: routes, JSON decoding, streaming of reads.
- `internal/service/service.go`: spooling, size limit, location validation, error mapping, best-effort delete.
- `internal/driver/driver.go`: the storage interface, `Location`, storage errors.
- `internal/driver/util.go`: sleep with a context, exact-length reader.
- `internal/driver/telegram/telegram.go`: the Telegram implementation of the storage interface, retries, error mapping.
- `internal/driver/telegram/botapi.go`: Bot API requests, token handling, redaction.
- `internal/pool/pool.go`: pair selection and send limits.
- `internal/cache/cache.go`: download cache, shared downloads, eviction.
- `internal/sweep/sweep.go`: removal of stale temp files.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- `docs/telegram-driver.md`: Bot API calls, rate limiting, retries, range downloads, the cache.
- `docs/control-documents.md`: the control chat and pinning.
