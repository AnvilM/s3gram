---
covers: [services/tgpool/internal/driver/telegram/**, services/tgpool/internal/pool/**, services/tgpool/internal/cache/**]
---
# Telegram driver

How `tgpool` uses the Bot API. The facts about Telegram it relies on are in [../../../docs/project.md](../../../docs/project.md#telegram-facts-the-design-relies-on).

## Bots and chats
- Bots, chats and links come from the registry, not from configuration; the registry and the rules of target selection are in [pool-registry.md](pool-registry.md).
- A bot id is the digits before the first `:` of its token. The token of a bot is read from the registry view by bot id.
- Chats are opaque integer ids. Their type comes from the registry; the send limits do not depend on it and are configuration.
- A bot acts only in the chats where its link is healthy; there is no assumption that every bot is a member of every chat.

## Upload
- `sendDocument`, multipart, fields `chat_id`, `disable_notification=true` and one `document` part.
- The part file name is a random 32-hex string plus `.bin`; there is no caption.
- The content length is computed up front from the multipart prefix and suffix, so the file is not buffered.
- The body of every attempt is reopened from the spool file.
- The answer provides `result.message_id`, `result.document.file_id`, `result.document.file_unique_id` and `result.chat.id`; the chat id of the answer is stored, not the one that was requested.
- A retried upload may leave an unreferenced duplicate message; this is accepted.

## Forward
- A copy by forwarding calls `forwardMessage` with `chat_id` the target chat, `from_chat_id` the chat of the source, `message_id` the source message and `disable_notification=true` (BD-0010).
- The caller names the bots and the target chats. The registry chooses the pair among them, again on every attempt: a bot with healthy links to the target and to the source chat, because forwarding needs only the source chat and message, not the bot that uploaded the source.
- The source chat must be registered and not dead; the bot of the source does not have to be registered.
- A forward through a pair that proves a fault asks about the cause before it marks anything: on a `403` or a missing chat the bot is asked about the source chat with `getChatMember`. When that fails for good or the bot is not an administrator that may post there, the link to the source chat is marked dead; otherwise the link to the target chat is. Another bot is then chosen without using an attempt. A transient answer marks nothing.
- The answer must carry a `document` whose size equals the size the caller gave and whose file unique id equals the one of the source; otherwise the forwarded message is deleted best effort and the copy is refused as impossible by forwarding.
- The new location carries the forwarding bot and the file id of the new message.
- A source message that no longer exists is reported as not found.
- When no usable named bot has healthy links to a target and to the source chat, the copy is refused as impossible by forwarding without any call to Telegram. Nothing uploads the bytes instead.

## Targets and rate limits
- The registry chooses the target of an upload among the lists of the caller, again on every attempt of the upload.
- An upload takes its send slot before its body is read; with no free slot the call fails at once as limited (BD-0015).
- A forward without a free slot fails the same way.
- Forwards use at most the forward share of the rate of a bot, so that copying does not block uploads. The minimum spacing between two forwards of one bot is the bot spacing times 100 divided by the share in percent. Every other limit counts forwards and uploads alike.
- The limits, all in memory: minimum spacing per bot, minimum spacing per chat, and per (bot, chat) pair a minimum spacing and a sliding one-minute window.
- The pair spacing spreads the sends of a minute: it trades burst speed for short stalls instead of one long one.
- Sequential small uploads get faster with more (bot, chat) pairs.
- The send slot of the chosen pair is reserved when the target is chosen.
- A `429` blocks the whole bot until the full `retry_after` has passed.
- The limiter state is kept apart from the registry view, so it survives every rebuild of it.
- A read or a delete uses no send slot; a read uses the bot of the location, a delete uses the actor chosen by the registry view.
- All limits are configuration; the values of a chosen chat type are measured, not assumed.

## Retries
- Network errors, `5xx` answers and unparsable answers are retried with exponential backoff, starting at the base delay and capped at 30 seconds.
- A `429` is not retried and uses no attempt: the call answers the limit with its `retry_after` at once.
- A retry of a send takes a free pair; with none it reuses its pair, when that pair can still carry the send, and records the send without gating it.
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

## Counting
- Every Bot API attempt is counted by itself, so retries are visible; a call that made no request is not counted.
- The latency of a download is the time until its headers.
- Downloaded bytes are counted on the response body, so aborted downloads and skipped prefixes are included.
- The other events are refused sends, the cache results and the bytes served.
- The series metrics are `calls`, `bytes`, `retry_after`, `latency`, `events` and `event_bytes`.

## Secrets
- The token appears in the request URL only; the URL is built in one function.
- Every error of the HTTP client is reduced to its underlying error before it is wrapped, so no error text or log line holds a URL.
- Log lines carry the bot id, never the token.

## Temporary files
- Spool files and cache downloads live in `tmp/`.
- At start everything in `tmp/` is removed.

## Deletion queue
- A delete request is recorded in `pending_deletes` and answered `204`; the worker carries it out later (TGP-16).
- A request for a message that is recorded already changes nothing.
- The worker claims one due `pending` row at a time with `FOR UPDATE SKIP LOCKED`, moves its due time forward by a lease and makes one Telegram attempt; no transaction is open meanwhile.
- A deleted message and a message that Telegram no longer has end the row.
- A `429` or a blocked bot postpones the row by the wait given, without counting an attempt.
- A transient failure postpones the row with a backoff of 5 seconds doubling to 1 hour.
- A `401` or `403` marks health as a send does; the row is tried again and the registry chooses another actor.
- An unreadable chat, or a chat with no bot that may delete, parks the row; every rebuild of the registry view releases the parked rows whose chat has an actor again.
- Any other refusal makes the row `failed`; it is kept for the owner and counted in the overview.
- The worker sleeps until a signal or the earliest due time, and waits for a signal only when no row is pending.
- A new or released row signals the worker, see [wake-up signals](../../../docs/shared.md#wake-up-signals).
