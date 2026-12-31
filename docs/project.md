# Project: s3gram

Product-level design of the system built in this repository.
Read it before adding or reshaping a module.
The facts about a module live in its `MODULE.md`; this document keeps only the role.

## Purpose
- A self-hosted object storage with an Amazon S3 compatible API.
- Any S3 client or SDK works against it unchanged: `aws` CLI, boto3, AWS SDKs, rclone, restic, s3fs.
- The bytes of every object are stored as files in Telegram chats, written and read by Telegram bots through the regular (cloud) Bot API.
- Postgres holds the only index of what is stored where; Telegram holds the data.

## Status
- All modules exist: `gateway`, `tgpool`, `blobstore`, `s3` and `iam`.
- The split into modules is fixed; the internals of each one are in its `MODULE.md`.

## Scope and non-goals
- One deployment serves one owner (or a small trusted group); there is no multi-tenancy, billing or quotas.
- One host, a single instance; no high availability.
- No bucket versioning, lifecycle rules, object lock, events, website hosting or SSE-KMS.
- Bucket policies and ACLs are not implemented; access is scoped per access key (see `iam`).
- Data is always encrypted by the system before it leaves the host; S3 server-side-encryption headers are accepted and ignored.
- Throughput is bounded by Telegram; the target is correctness and durability, not speed.

## Telegram facts the design relies on
The system talks to the cloud Bot API at `https://api.telegram.org`; there is no local Bot API server and no `api_id` or `api_hash` (BD-0001).
- A bot is identified by its token, which is part of every request URL; a URL that contains a token is a secret.
- Upload: `sendDocument` with a multipart body; a file of up to 50 MB.
- Download: `getFile` returns a `file_path`; the bytes are fetched from `https://api.telegram.org/file/bot<token>/<file_path>`; a bot can download files of up to 20 MB only.
- A `file_path` stays valid for at least one hour; it is not stored, `getFile` is called for each download.
- The download limit decides the size of everything the system stores: a stored file (a chunk or a pack) is kept below 19 MiB, under both readings of "20 MB".
- Whether the download endpoint honours `Range` is not verified (see [Open points](#open-points)); the design works either way.
- A `file_id` belongs to the bot that received it; another bot cannot use it.
- A bot cannot list or read the history of a chat; it only learns a message's `file_id` at upload time.
- Sending is rate limited: about 1 message per second per chat, at most 20 messages per minute per (bot, chat) pair (measured by the owner), about 30 messages per second per bot; an exceeded limit is `429` with `retry_after`. The limits of the chosen chat type are measured, not assumed.
- `forwardMessage` returns the new message; its `document` is assumed to carry a `file_id` that belongs to the forwarding bot, which makes a forward a copy that moves no bytes through the host (BD-0010).
- `chat not found` is returned both for a chat that was deleted and for a bot that is not a member of the chat, so one answer cannot tell the two apart.
- `deleteMessage` has age restrictions, so Telegram may refuse a deletion for good; such a deletion is kept as a failed row and counted for the owner.
- Telegram does not guarantee retention; the design treats it as a cheap, large, not fully trusted disk.

## Deployment model
- One image with two processes: the nginx of the `gateway` and the binary `s3gram`, a single application process (BD-0024).
- The web UI is a separate, optional image.
- PostgreSQL is external: the project does not run it. One database holds the whole index, the registry of bots and chats with its sealed tokens, and the access keys.
- One env file configures the container; one master key protects everything.
- Only the application needs the internet (outbound HTTPS to `api.telegram.org`); it listens on loopback only, so only the nginx of the same container reaches it.
- The application keeps a download cache and temporary files in a data directory of its own.
- Development and production run the same code on the same storage: Telegram. Development uses a test bot and test chats; there is no local storage mode (BD-0006).
- Tests never use real Telegram; they use a fake Bot API served by `httptest`.

## Modules
The invariant ID prefix and the allowed imports of each module are in the table of [AGENTS.md](../AGENTS.md#modules).

| Module | Role |
|---|---|
| gateway | the only listener reachable from outside; S3 entry point, management routes |
| iam | access keys, SigV4 verification, master token, coarse permissions |
| s3 | S3 protocol and the catalog of buckets and objects |
| blobstore | blobs: chunking, encryption, stored files and their copies, placement, replicator, packing |
| tgpool | the only module that talks to Telegram; owns the registry of bots and chats |

### gateway
- The only listener reachable from outside the container: an nginx reverse proxy with the S3 entry point and the management routes. Its facts are in [gateway](../gateway/MODULE.md).

### iam
- Owns access keys, verifies SigV4 and the master token, and decides the coarse permission of a request. Its facts are in [iam](../backend/internal/iam/MODULE.md).

### s3
- Terminates the S3 protocol and owns the catalog of buckets and objects, and the liveness of every blob. Its facts are in [s3](../backend/internal/s3/MODULE.md).

### blobstore
- Stores blobs: opaque byte streams under an id chosen by the caller, as sealed chunks kept in `tgpool`, with forwarded copies, a replicator and packing of small blobs.
- Owns the placement and tells `tgpool` which bots and chats each send may use. Its facts are in [blobstore](../backend/internal/blobstore/MODULE.md).

### tgpool
- The only module that talks to Telegram; everything else sees "put, get range, delete a file".
- Owns the registry of bots and chats that mirrors Telegram and that the owner manages at runtime through `/ctl/v1/pool`.
- Knows no placement and no buckets: every send names the bots and chats it may use, and `tgpool` picks the pair among them (BD-0023). Its facts are in [tgpool](../backend/internal/tgpool/MODULE.md); the registry is described in [pool registry](../backend/internal/tgpool/docs/pool-registry.md).

## Chats and placement
- A bot and a chat mirror a real Telegram bot and chat. They have no role and no operational state; one is registered or not, and its health is observed from Telegram.
- A chat has a type that never changes while it is registered.
  - An `inbox` chat receives uploads. Nothing is forwarded into it, and it can be the source of a forward.
  - A `storage` chat receives forwarded copies. All storage chats of the placement hold the same data, and nothing is uploaded into one.
- The placement is global: the upload bots and inbox chats that take every upload, and the copy bots and storage chats that hold the copies.
- A file in a chat that is not in the placement does not count, even if the chat is reachable.
- Rows of stored files never go away because a chat or bot left the placement or the registry; putting the chat back makes its files visible again.
- Ownership: `tgpool` knows bots, chats and links; `blobstore` knows the placement and stored files; `s3` knows buckets and objects.
- Details: [placement](../backend/internal/blobstore/docs/placement.md).

## Data model
Concepts only; columns are defined by migrations.
- bucket: name, creation time.
- object: bucket, key, current manifest, size, ETag, content type, user metadata.
- manifest entry: blob id, blob size, position.
- upload intent: blob id, creation time.
- multipart upload: id, bucket, key, metadata; part: number, blob id, size, MD5.
- blob reference: blob id, reference count.
- blob: id, plaintext size, MD5, SHA-256, wrapped data key, state (`writing`, `stored`, `deleted`), availability (`ok`, `unavailable`, `hidden`), deletion time.
- chunk: blob id, index, plaintext size, stored size, file group, offset inside the group.
- file group: a stored file and its copies, which are identical bytes; the stored file holds one chunk, or several chunks of small blobs packed together; the group has a repair schedule (the time it is next brought to the required copies, empty when none is pending).
- stored file: file group, location in Telegram (bot, chat, message, file id), state (`ok`, `bad`).
- bot: Telegram bot id, sealed token, label, health.
- chat: Telegram chat id, type (`inbox` or `storage`), label, health.
- link: a bot and a chat, with health and rights; there is one for every pair.
- placement: one, with its upload bots, inbox chats, copy bots and storage chats.

## Data flows

### Put object
1. `gateway` authenticates through `iam` and streams the body to the S3 listener.
2. `s3` validates bucket and key, generates a blob id, records an upload intent.
3. `s3` streams the body to `blobstore` under that id.
4. `blobstore` takes the upload bots and inbox chats of the placement; either list empty refuses the write.
5. `blobstore` seals chunks ([chunk format](../backend/internal/blobstore/docs/chunk-format.md)), `tgpool` uploads each once into an inbox chat through one of the named bots, `blobstore` stores locations and returns size, MD5 and SHA-256 (BD-0012).
6. `s3` checks the payload hash and `Content-MD5`; on mismatch it abandons the blob and answers an error.
7. `s3` commits in one transaction: new manifest, reference counts, intent removed, replaced blobs deleted.
8. `s3` answers `200` with the ETag.
- A failure before the commit leaves the intent; the intent cleaner deletes the blob when the intent expires.

### Replication
1. A new stored file is committed as due for repair; the replicator picks it up in the background.
2. For every storage chat of the placement, in order of chat id, that holds no readable file of the group, the replicator asks `tgpool` to forward a source file into that chat with the copy bots of the placement (BD-0010).
3. The sources are the present files in chats that are not dead: files with a usable bot first, inbox chats before storage chats. A file whose bot is gone is forwarded by another copy bot.
4. A read that meets a bad file, a change of the pool, the registry or the placement makes groups due again; the replicator is the only code that adds a copy.
- A group that cannot be repaired (no copy bot, no target or no source) waits until the next change.
- Details: [placement](../backend/internal/blobstore/docs/placement.md).

### Get object
1. `gateway` authenticates through `iam` and forwards to the S3 listener.
2. `s3` reads the manifest, evaluates conditional headers, maps the requested range to blobs; a hidden object is `NoSuchKey` and an unavailable one `503`.
3. For each blob in order, `s3` reads the plaintext range from `blobstore` and streams it to the client.
4. `blobstore` picks a readable file of the group, inbox chats first, and asks `tgpool` for the frame range of each chunk; `tgpool` streams it from Telegram, or from its cache. No readable file answers `503`.
- A tag mismatch while decrypting aborts the response; the client sees a broken stream, never wrong bytes.

### Multipart upload
- Each part is its own blob, written like a put with its own intent.
- Completing the upload builds the manifest from the part blobs in order; no data is copied or re-uploaded.
- Aborting or expiring an upload deletes its part blobs.
- Part size is not constrained by the chunk size; `blobstore` chunks each part independently.

### Copy object
- A copy between any two buckets creates a new manifest that references the same blobs and raises their reference counts; no data moves.
- A blob may be referenced from several buckets.
- Copying a byte range of an object into a part (`UploadPartCopy`) is not supported.

### Delete object
1. `s3` drops the manifest and lowers reference counts; in the same transaction `blobstore` marks the blobs that reach zero `deleted` and drops their wrapped keys.
2. The purge of `blobstore` hands the files to `tgpool`, which records every deletion and carries it out until Telegram confirms it or refuses for good; the rows of `blobstore` stay until `tgpool` has accepted the deletion.

### Availability of data
1. After a change of bots, chats or link health `blobstore` reads the pool health; a change of the placement has the same effect.
2. `blobstore` derives the availability of its blobs from the files, the placement and the pool health, and saves the differences.
3. `s3` reads them.
- A group is `ok` when some file of it is readable (present in a chat of the placement, in a healthy chat, through a registered healthy bot).
- A group with files present but none readable is `unavailable`: the object is listed and a download answers `503`.
- A group with no file in a chat of the placement is `hidden`: the object is not listed and answers `NoSuchKey`. This is reversible: it is visible again when a chat holding its files is back in the placement.
- A blob takes the worst state of its groups. Overwriting a hidden object, or deleting its bucket, removes it for good.

## One-time Telegram setup
1. Create the bots with BotFather and private channels or groups: inbox chats and storage chats.
2. Make every upload bot an administrator of its inbox chats, and every copy bot an administrator of its storage chats and of the inbox chats it forwards from; every bot needs the rights to post and to delete messages.
3. Register the bots and chats through `/ctl/v1/pool` with the master token, as described in [pool registry](../backend/internal/tgpool/docs/pool-registry.md), the links are checked on registration.
4. Fill the placement through `/ctl/v1/storage/placement`, as described in [placement](../backend/internal/blobstore/docs/placement.md). It is empty at first, and uploads answer `503` until it names an upload bot and an inbox chat.
- Nothing else: no server, no `api_id`, no `logOut`.

## Failure behavior of the system
- Telegram cannot be reached: puts and gets fail with `503` to the S3 client; the catalog is untouched, and listing and head requests keep working.
- A send limit is reported upwards, never slept on in `tgpool` (BD-0015): `blobstore` waits, `s3` refuses a new upload that would wait long with `503 SlowDown`.
- A chunk download fails or a hash mismatches: the get request aborts; a repeated request retries from Telegram.
- A bot or chat is dead: reads use the files that remain readable and the replicator makes missing copies by forwarding. While files are present but none readable, reads answer `503`; an object with no file in a chat of the placement is hidden and answers `NoSuchKey`.
- A bot or chat is removed from the registry: it leaves the placement and its stored files stay; registering it again does not put it back into the placement, and adding it back makes its files visible again.
- The placement has no upload bot or no inbox chat: uploads answer `503` with `Retry-After`.
- nginx or the application process dies: the container stops, and its restart policy starts it again.
- The application does not answer: the gateway answers `502` on the management routes and `503` on the S3 endpoint; a failed auth subrequest is `500`, never an unauthenticated pass.
- Postgres lost: the index of what is stored where is lost and the data in Telegram cannot be found.
- Master key lost: all data is unreadable; there is no escrow.

## S3 API scope
- Buckets: create, delete, head, list, location.
- Objects: put, get (with `Range` and conditional headers), head, delete, delete many, copy.
- Listing: `ListObjectsV2` and `ListObjectsV1`.
- Multipart upload with all its calls: create, upload part, complete, abort, list parts, list uploads.
- Presigned URLs, verified by `iam` like header-signed requests.
- `aws-chunked` bodies are decoded; their chunk signatures are not verified.
- One region name is configured and used for signing; clients are expected to use it.
- Answered with the S3 `NotImplemented` error: versioning, tagging, CORS configuration, ACLs, policies, `UploadPartCopy` and every other sub-resource.

## Open points
- Verify that the bot download endpoint honours `Range` (a `206` answer); the design works without it, at the cost of reading and discarding a prefix.
- Measure the real send limits and sustained upload speed of one bot in a group, a supergroup and a channel, per (bot, chat) pair, with one chat and with several; choose the Telegram kind of storage chats from the result.
- Verify the exact byte value of the 20 MB download limit; the 19 MiB cap is chosen to be safe under both readings.
- Verify that `forwardMessage` keeps `file_unique_id` and the size of the document; when it does not, no copy can be made.
- Verify which rights fields `getChatMember` returns for a bot that is an administrator of a channel, and of a group or supergroup.
- Verify the `403` and `400` description strings that the health classification matches against real answers.
- Using a messenger as bulk storage can conflict with its terms of service and the account can be limited; copies in a second chat or account lower the impact but do not remove it.
