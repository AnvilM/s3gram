---
covers: [services/tgpool/internal/driver/telegram/**, services/tgpool/internal/pool/**, services/tgpool/internal/cache/**]
---
# Telegram driver

How `tgpool` uses the Bot API. The facts about Telegram it relies on are in [../../../docs/project.md](../../../docs/project.md#telegram-facts-the-design-relies-on).

## Bots and chats
- Bots, chats and links come from the registry, not from configuration; the registry and the rules of target selection are in [pool-registry.md](pool-registry.md).
- A bot id is the digits before the first `:` of its token. The token of a bot is read from the registry snapshot by bot id.
- Chats are opaque integer ids. The chat type is not a code input; limits are configuration.
- A bot acts only in the chats it is linked to; there is no assumption that every bot is a member of every chat.

## Upload
- `sendDocument`, multipart, fields `chat_id`, `disable_notification=true` and one `document` part.
- The part file name is a random 32-hex string plus `.bin`; there is no caption.
- The content length is computed up front from the multipart prefix and suffix, so the file is not buffered.
- The body of every attempt is reopened from the spool file.
- The answer provides `result.message_id`, `result.document.file_id`, `result.document.file_unique_id` and `result.chat.id`; the chat id of the answer is stored, not the one that was requested.
- A retried upload may leave an unreferenced duplicate message; this is accepted.

## Forward
- A copy by forwarding calls `forwardMessage` with `chat_id` the target chat, `from_chat_id` the chat of the source, `message_id` the source message and `disable_notification=true` (BD-0010).
- The target is chosen like an upload with the duty `replicate`, from the pool asked for; the bot must also have a healthy link to the source chat, because forwarding needs only the source chat and message, not the bot that uploaded the source.
- The answer must carry a `document` whose size equals the size the caller gave and whose file unique id equals the one of the source; otherwise the forwarded message is deleted best effort and the copy is refused as impossible by forwarding.
- The new location carries the forwarding bot and the file id of the new message.
- A source message that no longer exists is reported as not found.
- When no bot of the pool can see the source chat, the copy is refused as impossible by forwarding without any call to Telegram.

## Targets and rate limits
- An upload names its purpose, its pool and the pairs to avoid; the registry chooses the target, again on every attempt of the upload.
- When no link is free the call waits for the earliest availability, bounded by the request context.
- Three limits apply, all in memory: minimum spacing per bot, minimum spacing per chat, and a sliding one-minute window per (bot, chat) pair.
- The send slot of the chosen pair is reserved when the target is chosen.
- Control uploads wait on the same limits for the pair of their control target.
- A `429` blocks the whole bot until `retry_after` has passed.
- The limiter state is kept apart from the registry snapshot, so it survives every rebuild of it.
- A read or a delete uses the bot of the location, and no send slot.
- All limits are configuration; the values of a chosen chat type are measured, not assumed.

## Retries
- Network errors, `5xx` answers and unparsable answers are retried with exponential backoff, starting at the base delay and capped at 30 seconds.
- A `429` is retried after `retry_after`; a `retry_after` above the configured maximum fails that attempt and the next one backs off normally.
- A `4xx` answer other than `429` is not retried.
- A permanent answer of the classes in [health.md](health.md#classification-of-answers) marks health at once; an upload then chooses another target without using up an attempt.
- After the last attempt the call fails as storage unavailable.
- A context cancelled by the caller ends the loop at once.
- `getFile` with an unknown or malformed file id, and a download answered `404`, are reported as not found.
- Retries apply to the calls before the first body byte of a download, never to a stream that already started.

## Download
- A read calls `getFile` for every download, because a `file_path` is valid for a limited time and is never stored.
- The size of the file comes from `getFile`; an answer without a size or a path is treated as storage failure.
- The request carries `Range: bytes=a-b`.
- On `206` the body is the range and is streamed as it arrives.
- On `200` the endpoint ignored the range: the prefix is read and discarded, then only the requested length is streamed and the connection is closed early.
- The reader the caller gets ends after exactly the requested length and reports an error when the stream ends sooner.
- The first byte reaches the caller as soon as it arrives.

## Cache
- With a cache limit above 0, a read of a file that fits the cache downloads the whole file instead of a range.
- The download is written to a temp file in `tmp/`; the requested range is served from that file while it grows.
- On success the file is renamed into `cache/`; its name is the SHA-256 of the file unique id.
- A hit does not call Telegram at all; it marks the file as recently used by touching its modification time.
- Concurrent reads of one file share one download; the download is not tied to one request.
- When the last reader of an unfinished download leaves, the download is cancelled and its temp file removed.
- A download that fails, or ends with a different size than `getFile` reported, removes its temp file.
- Eviction runs after each completed download: least recently used files go first until the total fits the limit; the file just added stays.
- A file larger than the cache limit is never cached and is read directly.
- A reader that holds an open file keeps reading it after eviction.

## Secrets
- The token appears in the request URL only; the URL is built in one function.
- Every error of the HTTP client is reduced to its underlying error before it is wrapped, so no error text or log line holds a URL.
- Log lines carry the bot id, never the token.

## Temporary files
- Spool files and cache downloads live in `tmp/`.
- At start everything in `tmp/` is removed.
- A periodic sweep removes entries older than the configured age.
