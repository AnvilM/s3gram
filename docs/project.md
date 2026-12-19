# Project: S3 over Telegram

Product-level design of the system built in this repository.
Read it before adding or reshaping a service.
When a planned service gets its `services/<name>/SERVICE.md`, the facts about that service live there and this document keeps only the role.

## Purpose
- A self-hosted object storage with an Amazon S3 compatible API.
- Any S3 client or SDK works against it unchanged: `aws` CLI, boto3, AWS SDKs, rclone, restic, s3fs.
- The bytes of every object are stored as files in Telegram chats, written and read by Telegram bots through the regular (cloud) Bot API.
- Postgres holds the only index of what is stored where; Telegram holds the data.
- A recovery snapshot of that index is kept in a pinned message in Telegram, so a total loss of the host is survivable.

## Status
- Only `gateway` and `template` exist; implementation of the planned services has not started.
- Everything else in this document is planned. The order of work is in [Milestones](#milestones).
- The split into services is fixed; internals are decided when each service is implemented.

## Scope and non-goals
- One deployment serves one owner (or a small trusted group); there is no multi-tenancy, billing or quotas.
- One host, one replica of each service; no high availability.
- No bucket versioning, lifecycle rules, object lock, events, website hosting or SSE-KMS in the first versions.
- Bucket policies and ACLs are not implemented; access is scoped per access key (see `iam`).
- Data is always encrypted by the system before it leaves the host; S3 server-side-encryption headers are accepted and ignored.
- Throughput is bounded by Telegram; the target is correctness and durability, not speed.

## Telegram facts the design relies on
The system talks to the cloud Bot API at `https://api.telegram.org`; there is no local Bot API server and no `api_id` or `api_hash` (BD-0001).
- A bot is identified by its token, which is part of every request URL; a URL that contains a token is a secret.
- Upload: `sendDocument` with a multipart body; a file of up to 50 MB.
- Download: `getFile` returns a `file_path`; the bytes are fetched from `https://api.telegram.org/file/bot<token>/<file_path>`; a bot can download files of up to 20 MB only.
- A `file_path` stays valid for at least one hour; it is not stored, `getFile` is called for each download.
- The download limit decides the size of everything the system stores: a stored file (chunk or snapshot part) is kept below 19 MiB, under both readings of "20 MB".
- Whether the download endpoint honours `Range` is not verified (see [Open points](#open-points)); the design works either way.
- A `file_id` belongs to the bot that received it; another bot cannot use it.
- A bot cannot list or read the history of a chat; it only learns a message's `file_id` at upload time.
- `getChat` returns the most recently pinned message of a chat, including its document; this is what makes the recovery snapshot discoverable with nothing but a bot token and a chat id.
- Pinning needs the `can_pin_messages` administrator right in a group or supergroup and `can_edit_messages` in a channel.
- Sending is rate limited: about 1 message per second per chat, at most 20 messages per minute in a group, about 30 messages per second per bot; an exceeded limit is `429` with `retry_after`. The limits of the chosen chat type are measured, not assumed.
- `deleteMessage` has age restrictions, so deletion from Telegram is best effort and its failure is never an error for the user.
- Telegram does not guarantee retention; the design treats it as a cheap, large, not fully trusted disk.

## Deployment model
- One docker compose project: `postgres`, `gateway` and the Go services; nothing else.
- Each Go service follows the rules of `AGENTS.md`: own module, own database and role (if it has a database), own env file, HTTP only between services.
- Only `tgpool` needs the internet (outbound HTTPS to `api.telegram.org`); it accepts no inbound traffic from outside the compose network.
- No volume is shared between services. `tgpool` may keep a cache and temporary files in a directory of its own.
- Development works without Telegram: `tgpool` has a filesystem driver that stores files in a directory.
- Tests never use real Telegram: the `telegram` driver is tested against a fake Bot API server inside the tests.

## Services
Planned IDs are the prefixes of invariants in each future `SERVICE.md`; ports are reserved here and move to `AGENTS.md` when a service is created.

| Service | ID | Port | DB | Role |
|---|---|---|---|---|
| gateway | GWY | 8080 | none | exists; gets an S3 entry point |
| iam | IAM | 8085 | yes | access keys, SigV4 verification, master token, coarse permissions |
| s3 | OBJ | 8084 | yes | S3 protocol and the catalog of buckets and objects |
| blobstore | BLB | 8083 | yes | blobs: chunking, encryption, chunk locations |
| tgpool | TGP | 8082 | none | the only service that talks to Telegram |
| recovery | RCV | 8086 | yes | snapshots of the databases into Telegram, restore |

### gateway
- Gets a dedicated `server` block with its own listen port for the S3 endpoint, so S3 paths never collide with other routes.
- Path-style addressing works out of the box; virtual-host style (`bucket.<base domain>`) is enabled by a configured base domain.
- Uses `auth_request` to `iam` for every S3 request, in the same way as the existing caller kinds ([auth-flow](../services/gateway/docs/auth-flow.md)).
- The auth subrequest carries the original method, the original URI with its query string, `Host` and the signed headers, because SigV4 signs them.
- On success it sets `X-Owner-Id: account:<access key id>` through a new `hdr_s3.conf`; no new trusted headers are introduced.
- Streams request and response bodies (no buffering, no body size limit).
- Errors produced by nginx on the S3 endpoint are S3 XML, not the JSON envelope, because S3 SDKs only parse XML.
- Admin routes (access keys, recovery control) live on the main server and use the `master` caller kind, verified by `iam`.

### iam
- Owns access keys: id, secret, name, status, scope.
- Scope is a mode (read-only or read-write) and a list of buckets or all buckets.
- Secrets are stored encrypted, not hashed: SigV4 needs the secret itself.
- Verifies SigV4 for header-signed and presigned (query-signed) requests.
- Decides the coarse permission from the method, the bucket and `x-amz-copy-source`; `s3` never checks permissions.
- A root access key is created from the environment on first start; further keys are managed through the admin routes.
- Verifies the master token (from its environment) for the `master` caller kind; compares it in constant time.
- Exposes an internal call that gives `s3` a derived signing key when a request uses signed streaming payloads (later milestone).

### s3
- Terminates the S3 protocol: path-style and virtual-host addressing, XML bodies, S3 error codes, Range, conditional requests, `Content-MD5`.
- Decodes `aws-chunked` request bodies from the first version, in the unsigned and trailing-checksum forms that current SDKs send by default; only verification of chunk signatures is a later milestone.
- Owns the catalog: buckets, objects, multipart uploads and parts, and the liveness of every blob.
- An object is an ordered manifest of blobs; replacing or deleting an object swaps or drops its manifest in one transaction.
- Listing (`ListObjectsV2`) uses a byte-wise ordered key index; prefix, delimiter and continuation token are served from the database.
- Generates blob ids itself and records an upload intent before sending a byte to `blobstore`; the intent is removed in the commit transaction.
- Is the single owner of "which blobs are referenced": nothing else decides that a blob may be deleted.
- Cleanup after deletions and overwrites goes through an outbox ([shared conventions](shared.md#outbox)).
- Background work: stale intents, expired multipart uploads, outbox delivery.

### blobstore
- Stores blobs: an opaque byte stream under an id chosen by the caller; knows nothing about buckets, keys or S3.
- Cuts a stream into chunks of a configured size (default 16 MiB), seals each chunk and hands it to `tgpool`.
- Records for each chunk its index, sizes, ciphertext hash and one or more locations in Telegram.
- Computes MD5 and SHA-256 of the plaintext while streaming and returns them with the blob size.
- Serves plaintext ranges: maps the range to frames, fetches the frame range of the encrypted chunk from `tgpool`, verifies and decrypts.
- Keeps a wrapped (encrypted) data key per blob; dropping the wrapped key erases the blob even if its Telegram messages survive.
- Deleting a blob first marks it deleted; physical deletion in Telegram is gated by recovery snapshots (see [Recovery](#recovery)).
- Accepts a stream of unknown length.

### tgpool
- The only service that knows Telegram exists; everything else sees "put, get range, delete a file".
- Holds the pool of bots and storage chats from its configuration; a pool of one bot and one chat is valid.
- Picks the bot and chat for an upload, rate limits per bot and per chat, retries on `429` honouring `retry_after`, and retries transient errors; a retried upload may leave an unreferenced duplicate message, which is harmless.
- Upload: receives one stored file (at most the size limit of [Telegram facts](#telegram-facts-the-design-relies-on); larger is refused), sends it with a multipart `sendDocument`, returns a location.
- Download: calls `getFile`, then streams the file from the download URL; it asks for a byte range when the endpoint supports it and otherwise reads and discards the prefix; the first byte goes to the caller as soon as it arrives.
- May keep a bounded on-disk cache of downloaded files in a directory of its own (`TGPOOL_CACHE_MAX_BYTES`, `0` disables), least recently used first; concurrent reads of one file share a single download.
- A download that fails or is abandoned leaves no file behind; temporary files older than a configured age are deleted by a periodic sweep.
- Delete: `deleteMessage`, best effort.
- Control documents: send a document to the control chat, pin it, read the pinned document with `getChat`; used by `recovery` only.
- A location is `bot id`, `chat id`, `message id`, `file id`, `file unique id`; it is stored by the caller and handed back to read or delete.
- Drivers: `telegram` and `fs` (development and tests); the choice is configuration.
- Never writes a bot token to a log, a metric or an error text, including the URL inside a Go `*url.Error`.
- Has no database; the state it needs is its configuration and in-memory rate limiters.

### recovery
- Produces recovery snapshots and restores from them; see [Recovery](#recovery).
- Connects to Postgres with a dedicated role that can only read (`pg_read_all_data`); restore uses superuser credentials given at restore time and never stored.
- Its database holds the history of snapshots and the start time of the last successful one.
- Exposes to `blobstore` the start time of the last successful snapshot (the purge gate).
- Admin routes: run a snapshot now, list snapshots, show status.
- Has a one-off `restore` command that needs only `postgres` and `tgpool`, because `tgpool` is the only service that talks to Telegram and has no database.

## Data model
Concepts only; columns are defined by migrations.
- bucket: name, creation time.
- object: bucket, key, current manifest, size, ETag, content type, user metadata.
- manifest entry: blob id, blob size, position.
- upload intent: blob id, creation time.
- multipart upload: id, bucket, key, metadata; part: number, blob id, size, MD5.
- blob reference: blob id, reference count.
- blob: id, plaintext size, MD5, SHA-256, wrapped data key, state (`stored`, `deleted`), deletion time.
- chunk: blob id, index, plaintext size, stored size, ciphertext hash.
- chunk location: chunk, location in Telegram; several locations per chunk are allowed so that replicas can be added without a migration.

## Chunking and encryption
- Chunk size is the plaintext size of a chunk; it is configurable from 1 MiB to 19 MiB, default 16 MiB, and the stored file (header, frames, tags) stays below 20,000,000 bytes (BD-0001).
- `blobstore` and `tgpool` both check the limit at start and refuse to run above it.
- The chunk size of every chunk is recorded, so changing the setting never affects stored data.
- A smaller chunk lowers the cost of a range read; a larger chunk means fewer Telegram messages and fewer rate-limit hits.
- The data key of a blob is random and wrapped with the master key.
- A chunk file starts with a small authenticated header (format version, blob id, chunk index, nonce prefix).
- The body is a sequence of frames of 64 KiB of plaintext, each sealed with AES-256-GCM.
- The frame nonce is the chunk nonce prefix plus the frame counter.
- The authenticated data of a frame includes blob id, chunk index and a last-frame flag, so chunks cannot be swapped between blobs and a truncated chunk is detected.
- Frames let a range read fetch and decrypt only the needed part of a chunk file.
- The file sent to Telegram has a random name and no caption, so nothing about the object is visible in Telegram.
- Object ETag for a single upload is the MD5 of the plaintext; for multipart it is the MD5 of the concatenated part MD5s plus the part count.

## Data flows

### Put object
1. `gateway` authenticates through `iam` and streams the body to `s3`.
2. `s3` validates bucket and key, generates a blob id, records an upload intent.
3. `s3` streams the body to `blobstore` under that id and, when the client sent a payload hash, hashes the stream.
4. `blobstore` seals chunks, `tgpool` uploads them, `blobstore` stores locations and returns size and MD5.
5. `s3` checks the payload hash and `Content-MD5`; on mismatch it abandons the blob and answers an error.
6. `s3` commits in one transaction: new manifest, reference counts, intent removed, outbox rows for a replaced blob.
7. `s3` answers `200` with the ETag.
- A failure before step 6 leaves the intent; the intent cleaner deletes the blob later.

### Get object
1. `gateway` authenticates through `iam` and forwards to `s3`.
2. `s3` reads the manifest, evaluates conditional headers, maps the requested range to blobs.
3. For each blob in order, `s3` asks `blobstore` for the plaintext range and streams it to the client.
4. `blobstore` asks `tgpool` for the frame range of each chunk; `tgpool` streams it from Telegram, or from its cache.
- A tag mismatch while decrypting aborts the response; the client sees a broken stream, never wrong bytes.

### Multipart upload
- Each part is its own blob, written like a put with its own intent.
- Completing the upload builds the manifest from the part blobs in order; no data is copied or re-uploaded.
- Aborting or expiring an upload sends its part blobs to the outbox.
- Part size is not constrained by the chunk size; `blobstore` chunks each part independently.

### Copy object
- A copy creates a new manifest that references the same blobs and raises their reference counts; no data moves.
- Copying a byte range of an object into a part is not supported at first.

### Delete object
1. `s3` drops the manifest, lowers reference counts, writes outbox rows for blobs that reach zero.
2. The outbox worker tells `blobstore` to delete the blob; `blobstore` marks it `deleted` and drops its wrapped key.
3. Physical deletion of the Telegram messages happens later, when the purge gate allows it.

## Recovery
The database index is the only way to find data in Telegram, so it is protected explicitly.

### What a snapshot is
- A logical dump of every service database that holds state (`iam`, `s3`, `blobstore`, `recovery`), compressed and encrypted.
- The snapshot key is derived from the master key; the snapshot has the same frame format as a chunk.
- A small manifest records snapshot time, database names, schema versions, part list (message id, file id, size, hash) and the bot that uploaded each part.
- The manifest holds no bot tokens and no secrets.
- A snapshot is split into parts no larger than the stored-file limit; the parts are sent to the control chat.
- The manifest is sent last and pinned; `getChat` of the control chat returns it.
- Older snapshots are kept up to a configured count; unpinning and deleting the older ones is best effort.

### Dump order and the purge gate
- Databases are dumped one after another, not at one instant; `s3` is dumped first and `blobstore` after it.
- Because blobs are written before they are referenced, a `blobstore` dump taken later contains every blob that an earlier `s3` dump references.
- A blob deleted after a snapshot must still exist in Telegram if that snapshot is ever restored.
- Therefore `blobstore` physically deletes a blob from Telegram only when it was marked deleted before the start of the last successful snapshot.
- If snapshots stop succeeding, physical deletion pauses; no data is lost, storage in Telegram only grows.

### Recovery point
- Objects committed after the last snapshot are lost from the index after a restore; their chunks remain in Telegram as unreferenced ciphertext.
- The snapshot interval is the recovery point objective and is configurable; default is hourly, plus on demand and at shutdown.

### Restore procedure
1. Start `postgres` and `tgpool` on the new host; leave the other Go services stopped.
2. Provide the offline secrets (see below) in the env files.
3. Run the `recovery restore` command with superuser database credentials.
4. It reads the pinned manifest and the parts through `tgpool`, verifies and decrypts them, and loads the dumps into empty databases.
5. Start all services; intent cleaners and the outbox reconcile leftovers; the purge gate starts from the restored snapshot.

### Secrets the owner must keep outside the system
- The master key; without it neither data nor snapshots can be decrypted.
- Bot tokens, at least of the bot that uploads snapshots and of every bot that holds data (a `file_id` is only usable by its own bot).
- The id of the control chat.
- Nothing else is required; access keys are restored from the snapshot.

## One-time Telegram setup
- Create one or more bots with BotFather.
- Create a private channel or group for data chats and a separate one for the control chat.
- Add every bot to the chats as an administrator; the control chat bot needs the right to pin messages, and every bot needs the rights to post and to delete messages.
- Nothing else: no server, no `api_id`, no `logOut`.

## Failure behavior across services
- `tgpool` cannot reach Telegram: puts and gets fail with `503 upstream_unavailable` to the S3 client; the catalog is untouched.
- A chunk download fails or a hash mismatches: the get request aborts; a repeated request retries from Telegram.
- `blobstore` unavailable: `s3` answers `503`; listing and head requests, which need only the catalog, keep working.
- `iam` unavailable: the gateway answers `500`; there is no unauthenticated fallback.
- Postgres lost: restore from the snapshot; see [Recovery](#recovery).
- Master key lost: all data is unreadable; there is no escrow.

## S3 API scope
- First: bucket create, delete, head, list; object put, get (with Range), head, delete, delete many, copy; `ListObjectsV2`.
- Then: multipart upload with all its calls; presigned URLs; `ListObjectsV1` for old clients.
- Later: versioning, tagging, CORS configuration, signed streaming payload verification, `UploadPartCopy`.
- One region name is configured and used for signing; clients are expected to use it.
- Unsupported operations answer the S3 `NotImplemented` error.

## Milestones
Each milestone ends with: the service in the table of `AGENTS.md`, compose and env entries, a `SERVICE.md` with its invariants and `// INV` comments, passing checks ([AGENTS.md](../AGENTS.md#checks-before-finishing-a-task)), and decision files for the [pending decisions](#pending-decisions) it implements. How to create a service: [AGENTS.md](../AGENTS.md#creating-a-service).

### Milestone 1: tgpool
- First, if the owner provides a bot token and a chat, a throwaway check against real Telegram that closes the [Open points](#open-points) about `Range`, the send limits and the pinned document; its results update [Telegram facts](#telegram-facts-the-design-relies-on) and the points are removed. Without a token, build on the fake Bot API and leave the points open.
- The `fs` driver and the `telegram` driver, rate limiting, retries, the chunk size limit, control documents, the cache, the sweep.
- Tests: the `telegram` driver against a fake Bot API (`429` with `retry_after`, transient errors, an endpoint with and without `Range`, an abandoned download), and a test that no bot token reaches a log line or an error text.
- Done when: put, get of a byte range and delete round-trip on both drivers, and the dev compose runs `tgpool` healthy on the `fs` driver.

### Milestone 2: blobstore
- Chunking, the frame format, key wrapping, locations, range reads, MD5 and SHA-256 while streaming.
- Tests: round trip over the `fs` driver; a changed byte, a swapped chunk and a truncated chunk are all detected; a range read touches only the frames it needs.
- Done when: a blob of several chunks is written and read back at arbitrary ranges, and deleting it drops the wrapped key.

### Milestone 3: s3
- Catalog, put, get, head, delete, list, upload intents, outbox, cleaners; `aws-chunked` decoding; tested directly, without authentication.
- Tests: key ordering, delimiter and continuation token of `ListObjectsV2`, overwrite and delete cleanup through the outbox, a crash between intent and commit.
- Done when: `aws s3api` and one more client (rclone or boto3) put, get, list and delete against `s3` directly.

### Milestone 4: gateway S3 entry point and iam
- SigV4 for header-signed requests, access keys, root key, master token, admin routes, `hdr_s3.conf`, XML errors from nginx.
- Done when: the same clients work through the gateway with a key, and a wrong signature, a read-only key and a key scoped to another bucket are refused.

### Milestone 5: recovery
- Snapshot, pin, restore, purge gate.
- Done when: a database wiped on a clean compose project is restored from the pinned snapshot and previously stored objects are readable.

### Milestone 6: multipart, copy, delete many, presigned URLs
- Multipart upload with all its calls, copy, delete many, presigned URLs, `ListObjectsV1`.
- Done when: `aws s3 cp` of a file larger than several chunks and `rclone copy` of a directory tree work through the gateway.

### Milestone 7: extras
- Replicas of chunks, a scrub job that verifies stored chunks, packing of small objects.

## Open points
- Verify that the bot download endpoint honours `Range` (a `206` answer); the design works without it, at the cost of reading and discarding a prefix.
- Measure the real send limits and sustained upload speed of one bot in a group, a supergroup and a channel, with one chat and with several; choose the chat type of data chats from the result.
- Verify the exact byte value of the 20 MB download limit; the 19 MiB cap is chosen to be safe under both readings.
- Verify that `getChat` of the chosen control chat type returns the pinned document and that the same bot can read it.
- Decide the response of `ListBuckets` for a key scoped to some buckets.
- Decide the packing format for small objects; every object currently costs at least one Telegram message.
- Using a messenger as bulk storage can conflict with its terms of service and the account can be limited; replicas in a second chat or account lower the impact but do not remove it.

## Pending decisions
Record each with `python3 tools/docscheck.py decisions new "<title>"` once the code they cover exists. A reason already stated in this document may be cited; where none is stated, ask the owner before writing the file.
- SigV4 is verified in `iam` through `auth_request` rather than in the S3 service. Reason not stated.
- The S3 endpoint answers XML errors instead of the shared JSON envelope. Reason: [gateway](#gateway).
- The catalog and the S3 protocol live in one service. Reason not stated.
- Blob liveness belongs to `s3`, with upload intents, rather than to `blobstore`. Reason: [s3](#s3), [Put object](#put-object).
- Physical deletion is gated by snapshots. Reason: [Dump order and the purge gate](#dump-order-and-the-purge-gate).
- Frame-based chunk encryption. Reason: [Chunking and encryption](#chunking-and-encryption).
- Dumps are taken with a read-only Postgres role instead of per-service export endpoints. Reason not stated.
