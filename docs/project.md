# Project: S3 over Telegram

Product-level design of the system built in this repository.
Read it before adding or reshaping a service.
The facts about a service live in its `services/<name>/SERVICE.md`; this document keeps only the role.

## Purpose
- A self-hosted object storage with an Amazon S3 compatible API.
- Any S3 client or SDK works against it unchanged: `aws` CLI, boto3, AWS SDKs, rclone, restic, s3fs.
- The bytes of every object are stored as files in Telegram chats, written and read by Telegram bots through the regular (cloud) Bot API.
- Postgres holds the only index of what is stored where; Telegram holds the data.

## Status
- All services exist: `gateway`, `tgpool`, `blobstore`, `s3` and `iam`.
- The split into services is fixed; the internals of each service are in its `SERVICE.md`.

## Scope and non-goals
- One deployment serves one owner (or a small trusted group); there is no multi-tenancy, billing or quotas.
- One host, one replica of each service; no high availability.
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
- One docker compose project: `postgres`, `redis`, `gateway` and the Go services; nothing else.
- Each Go service follows the rules of `AGENTS.md`: own module, own database and role (if it has a database), own env file; services talk over HTTP and the Redis streams of [events](shared.md#events).
- `tgpool` has a database of its own: the registry of bots and chats, with the bots and sources of each chat and the health of their links, and the bot tokens sealed by the master key.
- Only `tgpool` needs the internet (outbound HTTPS to `api.telegram.org`); it accepts no inbound traffic from outside the compose network.
- No volume is shared between services. `tgpool` keeps a cache and temporary files in a directory of its own.
- Development and production run the same code on the same storage: Telegram. Development uses a test bot and test chats; there is no local storage mode (BD-0006).
- Tests never use real Telegram; they use a fake Bot API served by `httptest`.

## Services
The port, the database and the invariant ID prefix of each service are in the table of [AGENTS.md](../AGENTS.md#services).

| Service | Role |
|---|---|
| gateway | the only published service; S3 entry point, admin routes |
| iam | access keys, SigV4 verification, master token, coarse permissions |
| s3 | S3 protocol and the catalog of buckets and objects |
| blobstore | blobs: chunking, encryption, stored files and their copies, replicator, packing |
| tgpool | the only service that talks to Telegram; owns the registry of bots and chats |

### gateway
- The only published service: an nginx reverse proxy with the S3 entry point and the admin routes. Its facts are in [gateway](../services/gateway/SERVICE.md).

### iam
- Owns access keys, verifies SigV4 and the master token, and decides the coarse permission of a request. Its facts are in [iam](../services/iam/SERVICE.md).

### s3
- Terminates the S3 protocol and owns the catalog of buckets and objects, and the liveness of every blob. Its facts are in [s3](../services/s3/SERVICE.md).

### blobstore
- Stores blobs: opaque byte streams under an id chosen by the caller, as sealed chunks kept in `tgpool`, with forwarded copies, a replicator and packing of small blobs. Its facts are in [blobstore](../services/blobstore/SERVICE.md).

### tgpool
- The only service that talks to Telegram; everything else sees "put, get range, delete a file".
- Owns the registry of bots and chats, with their bots and sources, that the owner manages at runtime through `/admin/v1/pool`, and chooses the pair every send goes through (BD-0008). Its facts are in [tgpool](../services/tgpool/SERVICE.md); the registry is described in [pool registry](../services/tgpool/docs/pool-registry.md).

## Data model
Concepts only; columns are defined by migrations.
- bucket: name, creation time.
- object: bucket, key, current manifest, size, ETag, content type, user metadata.
- manifest entry: blob id, blob size, position.
- upload intent: blob id, creation time.
- multipart upload: id, bucket, key, metadata; part: number, blob id, size, MD5.
- blob reference: blob id, reference count.
- blob: id, plaintext size, MD5, SHA-256, wrapped data key, state (`writing`, `stored`, `deleted`), availability (`ok`, `unavailable`, `lost`), deletion time.
- chunk: blob id, index, plaintext size, stored size, file group, offset inside the group.
- file group: a stored file and its copies, which are identical bytes; the stored file holds one chunk, or several chunks of small blobs packed together; the group has a repair schedule (the time it is next brought to the required copies, empty when none is pending).
- stored file: file group, location in Telegram (bot, chat, message, file id), state (`ok`, `bad`).
- chat: Telegram chat id, type (`storage` or `forward`), its bots and, for a forward chat, its source chats.

## Data flows

### Put object
1. `gateway` authenticates through `iam` and streams the body to `s3`.
2. `s3` validates bucket and key, generates a blob id, records an upload intent.
3. `s3` streams the body to `blobstore` under that id and, when the client sent a payload hash, hashes the stream.
4. `blobstore` seals chunks ([chunk format](../services/blobstore/docs/chunk-format.md)), `tgpool` uploads each once into a storage chat, `blobstore` stores locations and returns size and MD5 (BD-0012).
5. `s3` checks the payload hash and `Content-MD5`; on mismatch it abandons the blob and answers an error.
6. `s3` commits in one transaction: new manifest, reference counts, intent removed, outbox rows for a replaced blob.
7. `s3` answers `200` with the ETag.
- A failure before the commit leaves the intent; the intent cleaner deletes the blob when the intent expires.

### Replication
1. A new stored file is committed as due for repair; the replicator picks it up in the background.
2. If no storage chat holds a counted copy, the replicator asks `tgpool` to forward a source file into a storage chat.
3. For every forward chat that misses the file of one of its sources, it asks `tgpool` to forward a source file into that chat (BD-0010).
4. A read that meets a bad file, the loss or draining of a bot or chat, and a change of chats or sources make groups due again; the replicator is the only code that adds a copy.
- Details: [placement](../services/blobstore/docs/placement.md).

### Get object
1. `gateway` authenticates through `iam` and forwards to `s3`.
2. `s3` reads the manifest, evaluates conditional headers, maps the requested range to blobs; a lost object is `NoSuchKey` and an unavailable one `503`.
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
- Copying a byte range of an object into a part (`UploadPartCopy`) is not supported.

### Delete object
1. `s3` drops the manifest, lowers reference counts, writes outbox rows for blobs that reach zero.
2. The outbox worker tells `blobstore` to delete the blob; `blobstore` marks it `deleted` and drops its wrapped key.
3. The purge of `blobstore` hands the files to `tgpool`, which records every deletion and carries it out until Telegram confirms it or refuses for good; the rows of `blobstore` stay until `tgpool` has accepted the deletion.

### Availability of data
1. `tgpool` announces a change of bots, chats or link health, and `blobstore` reads the pool health.
2. `blobstore` derives the availability of its blobs and announces the differences.
3. `s3` records them: an object with a lost blob is hidden, one with an unavailable blob is listed and cannot be downloaded.
- Overwriting a hidden object, or deleting its bucket, erases it for good.

## One-time Telegram setup
- Create the bots with BotFather.
- Create private channels or groups: storage chats and, optionally, forward chats.
- Add every bot as an administrator of the chats it will act in, the source chats of its forward chats included; every bot needs the rights to post and to delete messages.
- Set everything up through `/admin/v1/pool` with the master token, as described in [pool registry](../services/tgpool/docs/pool-registry.md):
  1. add the bots (`POST /bots`);
  2. add the chats with their type (`POST /chats`);
  3. set the bots of each chat (`PUT /chats/{id}/bots`);
  4. set the sources of each forward chat (`PUT /chats/{id}/sources`).
- Nothing else: no server, no `api_id`, no `logOut`.

## Failure behavior across services
- `tgpool` cannot reach Telegram: puts and gets fail with `503 upstream_unavailable` to the S3 client; the catalog is untouched.
- A send limit is reported upwards, never slept on in `tgpool` (BD-0015): `blobstore` waits, `s3` refuses a new upload that would wait long with `503 SlowDown`.
- A chunk download fails or a hash mismatches: the get request aborts; a repeated request retries from Telegram.
- `blobstore` unavailable: `s3` answers `503`; listing and head requests, which need only the catalog, keep working.
- A bot or chat is lost: reads use the copies that remain; after the grace period the replicator makes replacement copies by forwarding. While data may return, reads answer `503`; an object whose data is gone for good is hidden and answers `NoSuchKey`.
- Redis is down: uploads and downloads go on; background work, such as deletions, repairs and changes of availability, is delayed until it is back.
- `iam` unavailable: the gateway answers `500`; there is no unauthenticated fallback.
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
