<div align="center">
    <h1 align="center">
        <br>
        <img src="frontend/public/favicon.svg" width=128 alt="logo">
        <br>
        S3Gram
    </h1>
    <p>Self-hosted <b>S3-compatible</b> object storage that keeps your data in <b>Telegram</b></p>

![go-shield]
[![][github-release-shield]][github-release-link]

![s3-shield]
[![license-shield]][license-link]
[![ai-written-shield]][ai-written-link]

</div>

> [!IMPORTANT]
> **This project was written by an AI.** A human has reviewed parts of it, but **not all of it**. Review the code
> carefully before relying on it, and please open an issue if you spot a bug or a design flaw.

> [!WARNING]
> Telegram does not guarantee that files are kept, and using a messenger as bulk storage can conflict with its terms of
> service. Treat it as a large, cheap, **not fully trusted** disk, and do not keep the only copy of important data here.

## Overview

**S3Gram** speaks the Amazon S3 API, so `aws` CLI, boto3, AWS SDKs, rclone, restic and s3fs work with it. Objects are
split into encrypted chunks and stored as files in Telegram chats by your own bots, through the regular cloud
[Bot API](https://core.telegram.org/bots/api). No local Bot API server, `api_id` or `api_hash` is needed.

Postgres keeps the index of what is stored where; Telegram keeps the bytes.

It is designed for one owner or a small trusted group, on a single host. The priority is correctness and durability,
not speed: throughput is bounded by Telegram's rate limits.

## Features

- **S3 API**: buckets, objects, `Range` and conditional requests, multipart uploads, server-side copy, batch delete,
  presigned URLs and SigV4 authentication.
- **Encryption before upload**: data is always encrypted on your host, with a random key per blob wrapped by a master
  key. Only ciphertext reaches Telegram.
- **Replication**: copies are kept in as many storage chats as you choose. They are made by forwarding, so no bytes
  pass through your host a second time, and missing copies are restored in the background.
- **Several bots and chats**: uploads rotate between them, within the send limits of each.
- **Packing**: small objects share a stored file, which saves messages.
- **Cheap copies**: `CopyObject` and multipart completion move no data.
- **Access keys**: each S3 key has its own mode and bucket scope.
- **Web UI**: overview, settings, access keys, pool of bots and chats, and storage figures. Available in English and
  Russian, with light and dark themes.

## How It Works

```mermaid
flowchart LR
    client[S3 client] -->|:8090| nginx
    ui[Web UI container, optional] -->|:8080| nginx
    subgraph s3gram[s3gram container]
        nginx[nginx] -->|loopback| app[s3gram binary]
    end
    app --> db[(External PostgreSQL)]
    app -->|Bot API| telegram[(Telegram)]
```

The `s3gram` container runs two processes: nginx, which serves the published ports, and one Go binary, which listens
on loopback only. The binary runs as a single instance and keeps its index in one PostgreSQL database that you
provide. The web UI is a separate, optional container. Inside the binary:

| Module      | Role                                                                     |
|-------------|--------------------------------------------------------------------------|
| `iam`       | Access keys, SigV4 verification, master token                            |
| `s3`        | S3 protocol and the catalog of buckets and objects                       |
| `blobstore` | Chunking, encryption, placement, replication and packing                 |
| `tgpool`    | The only module that talks to Telegram; registry of bots and chats       |

The full design is described in [docs/project.md](docs/project.md).

```
Dockerfile               image "s3gram": nginx and the Go binary under s6-overlay
Dockerfile.dev           the same with hot reload
docker-compose.yml       one service: s3gram
docker-compose.dev.yml   development stack
docker/rootfs/           s6 service definitions
docker/rootfs-dev/       development override of the s3gram service
env/.example/            app.env, compose.env
backend/                 the Go application
gateway/                 nginx template and snippets
frontend/                web UI, image "s3gram-frontend"
.github/workflows/       checks and image publishing
docs/                    design, conventions, decisions
```

### Chats and placement

- An **inbox** chat receives uploads.
- A **storage** chat receives forwarded copies. All storage chats of the placement hold the same data.
- The **placement** says which bots upload and copy, and which chats hold the data. A file in a chat outside the
  placement does not count.

## Requirements

- Docker with Docker Compose
- A PostgreSQL server that the container can reach (the project does not run one)
- At least one Telegram bot, created with [@BotFather](https://t.me/BotFather)
- A private channel or group for the inbox, and at least one more for copies
- Outbound HTTPS access to `api.telegram.org`

## Database

Create a role and a database that it owns; the application creates the tables at start.

```sql
CREATE ROLE s3gram LOGIN PASSWORD '<password>';
CREATE DATABASE s3gram OWNER s3gram;
```

Put the password into `DATABASE_URL` in `env/app.env`. `host.docker.internal` in that URL means the Docker host.
A server on the host must listen on the Docker bridge address and allow the connection in `pg_hba.conf`.

## Use in your own Compose project

Add the `s3gram` service to your Compose file and point it at your [database](#database). Replace every `CHANGE_ME`.

```yaml
services:
  s3gram:
    image: ghcr.io/anvilm/s3gram:latest
    restart: unless-stopped
    stop_grace_period: 60s
    environment:
      DATABASE_URL: postgres://s3gram:CHANGE_ME@host.docker.internal:5432/s3gram?sslmode=disable
      MASTER_KEY: CHANGE_ME # openssl rand -base64 32
      MASTER_TOKEN: CHANGE_ME
      ROOT_ACCESS_KEY_ID: TGSROOTKEY0000000001
      ROOT_SECRET_ACCESS_KEY: CHANGE_ME # 40 characters without whitespace
    extra_hosts: ["host.docker.internal:host-gateway"]
    ports:
      - "127.0.0.1:8080:8080"
      - "127.0.0.1:8090:8090"
    volumes:
      - s3gram_data:/data

  # Optional web UI.
  s3gram-frontend:
    image: ghcr.io/anvilm/s3gram-frontend:latest
    restart: unless-stopped
    depends_on: [s3gram]
    ports:
      - "127.0.0.1:3000:3000"

volumes:
  s3gram_data:
```

The web UI reaches the management API at `http://s3gram:8080`; set `FRONTEND_API_UPSTREAM` if the service has another
name. Then [register the bot and chats](#register-the-bot-and-chats).

## Quick Start

### Prepare Telegram

1. Create a bot and save its token.
2. Create two private chats: one for the inbox, one for storage.
3. Add the bot to both as an administrator with the rights to post and delete messages.
4. Find the ID of each chat.

### Configure

```bash
cp env/.example/*.env env/
cp frontend/.env.example frontend/.env
```

Replace every `CHANGE_ME` in `env/*.env`; the application refuses to start while a secret still contains it.

- `MASTER_KEY` protects everything. Generate it with `openssl rand -base64 32`.
- `MASTER_TOKEN` signs you in to the web UI and the management API.
- `ROOT_SECRET_ACCESS_KEY` is the secret of the first S3 key: 40 characters without spaces.
- `DATABASE_URL` points to your [database](#database).
- CORS is off. To let a web page use presigned S3 URLs, set `GATEWAY_S3_CORS_ALLOWED_ORIGINS_REGEX` to its origin.

### Start the stack

```bash
# s3gram
docker compose --env-file env/compose.env up -d --build

# Web UI (start it after s3gram)
docker compose --env-file frontend/.env -f frontend/docker-compose.yml up -d --build
```

The web UI is at <http://localhost:3000>. Sign in with the master token.

### Register the bot and chats

This can be done in the web UI or with the management API:

```bash
API=http://localhost:8080/ctl/v1
AUTH="Authorization: Bearer <MASTER_TOKEN>"

# Add the bot
curl -X POST "$API/pool/bots" -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"token": "<BOT_TOKEN>", "label": "main"}'

# Add the chats
curl -X POST "$API/pool/chats" -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"id": <INBOX_CHAT_ID>, "type": "inbox", "label": "inbox"}'
curl -X POST "$API/pool/chats" -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"id": <STORAGE_CHAT_ID>, "type": "storage", "label": "storage"}'

# Fill the placement (the bot ID is the number before ":" in its token)
curl -X PUT "$API/storage/placement" -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{
    "upload_bot_ids": [<BOT_ID>],
    "inbox_chat_ids": [<INBOX_CHAT_ID>],
    "copy_bot_ids": [<BOT_ID>],
    "storage_chat_ids": [<STORAGE_CHAT_ID>]
  }'
```

> [!NOTE]
> Uploads answer `503` until the placement names an upload bot and an inbox chat.

### Store a file

```bash
export AWS_ACCESS_KEY_ID=<ROOT_ACCESS_KEY_ID>
export AWS_SECRET_ACCESS_KEY=<ROOT_SECRET_ACCESS_KEY>
export AWS_DEFAULT_REGION=us-east-1

aws --endpoint-url http://localhost:8090 s3 mb s3://demo
aws --endpoint-url http://localhost:8090 s3 cp ./photo.jpg s3://demo/
aws --endpoint-url http://localhost:8090 s3 ls s3://demo
```

> [!CAUTION]
> **Back up the master key and the PostgreSQL database.** Without the key no data can be decrypted. Without the database
> the files stay in Telegram but cannot be found. There is no recovery for either.

The database is yours to back up, for example with `pg_dump -Fc "$DATABASE_URL" > s3gram.dump`. Keep the master key
apart from the dumps. The volume `app_data` holds only a cache and temporary files and needs no backup.

Stop the web UI before running `down` on the `s3gram` project: it is attached to the network of that project.

## Development

The development stack builds `Dockerfile.dev`, rebuilds the application on every change and serves the web UI with hot
reload. Restart the `s3gram` service after a change of the nginx template or snippets. Its
configuration lives in `.local` files, which Git ignores.

```bash
cp -r env/.example env/.local
cp frontend/.env.example frontend/.env.local
# Fill env/.local/*.env as described in Configure

docker compose --env-file env/.local/compose.env -f docker-compose.dev.yml up -d --build
docker compose --env-file frontend/.env.local -f frontend/docker-compose.dev.yml up -d --build
```

- Use bots, chats and a database that your main deployment does not use.
- The two stacks publish the same default ports, so run one at a time or change the ports.

## Configuration

Two files of `env/`, copied from `env/.example/`; every variable is described by a comment in the file itself.

| File          | Contents                                     |
|---------------|----------------------------------------------|
| `app.env`     | Environment of the `s3gram` container        |
| `compose.env` | Published address and host ports             |

`compose.env` holds `S3GRAM_BIND_ADDR` (`127.0.0.1`), `S3GRAM_HOST_PORT` (`8080`) and `S3GRAM_S3_HOST_PORT` (`8090`).

The required variables of `app.env` are `DATABASE_URL`, `MASTER_KEY`, `MASTER_TOKEN`, `ROOT_ACCESS_KEY_ID` and
`ROOT_SECRET_ACCESS_KEY`. All others are optional.

### Application variables

| Variable | Default | Configures |
|---|---|---|
| `LOG_LEVEL` | `info` | Log level: `debug`, `info`, `warn`, `error` |
| `LOG_FORMAT` | `json` | Log format: `text` or `json` |
| `READ_HEADER_TIMEOUT` | `10s` | Longest time to read the headers of a request |
| `DB_MAX_CONNS` | `30` | Size of the database connection pool |
| `RUN_MIGRATIONS` | `true` | Apply the embedded migrations at start |
| `S3_REGION` | `us-east-1` | The one region name |
| `S3_BASE_DOMAIN` | empty | Domain for virtual-host addressing |
| `S3_MAX_CLOCK_SKEW` | `15m` | Allowed clock difference of signed requests |
| `S3_MAX_OBJECT_BYTES` | `5368709120` | Largest object of a single put |
| `ADMISSION_MAX_WAIT` | `10s` | Longest send limit wait before an upload is refused |
| `INTENT_TTL` | `24h` | Age at which an upload that never committed is removed |
| `MULTIPART_TTL` | `168h` | Age at which an unfinished multipart upload is aborted |
| `CHUNK_SIZE` | `16777216` | Plaintext size of a chunk |
| `MAX_STORED_FILE_BYTES` | `19990000` | Largest stored file |
| `MAX_CONCURRENT_WRITES` | `4` | Blobs written at the same time |
| `PACK_MAX_BLOB_BYTES` | `262144` | Largest blob that is packed; `0` disables packing |
| `REPLICATE_CONCURRENCY` | `2` | File groups repaired at the same time |
| `PURGE_BATCH` | `100` | Deleted blobs per purge round |
| `MAX_LIMIT_WAIT` | `5m` | Longest total wait for send limits |
| `DATA_DIR` | `/data` | Directory of the cache and temporary files |
| `CACHE_MAX_BYTES` | `536870912` | Download cache size; `0` disables it |
| `TELEGRAM_API_BASE` | `https://api.telegram.org` | Base URL of the Bot API |
| `TELEGRAM_BOT_MESSAGES_PER_SECOND` | `20` | Send limit of one bot |
| `TELEGRAM_CHAT_MIN_INTERVAL` | `1s` | Spacing of sends into one chat |
| `TELEGRAM_PAIR_MIN_INTERVAL` | `3s` | Spacing of sends of one (bot, chat) pair; `0` turns it off |
| `TELEGRAM_PAIR_MESSAGES_PER_MINUTE` | `20` | Messages per minute of one (bot, chat) pair |
| `TELEGRAM_FORWARD_BOT_SHARE_PERCENT` | `50` | Share of the rate of a bot for forwards |
| `TELEGRAM_MAX_ATTEMPTS` | `5` | Attempts per Bot API call |
| `TELEGRAM_RETRY_BASE_DELAY` | `500ms` | Base delay between attempts |
| `TELEGRAM_API_TIMEOUT` | `30s` | Longest Bot API call |
| `TELEGRAM_TRANSFER_TIMEOUT` | `10m` | Longest file transfer |
| `TELEGRAM_RECHECK_MIN_INTERVAL` | `1m` | First delay of the check of a broken link |
| `TELEGRAM_RECHECK_MAX_INTERVAL` | `6h` | Longest delay of that check |

### nginx variables

| Variable | Default | Configures |
|---|---|---|
| `GATEWAY_PROXY_TIMEOUT` | `3600s` | Upstream read and send timeout |
| `GATEWAY_CORS_ALLOWED_ORIGINS_REGEX` | empty (off) | Origins allowed on port 8080 |
| `GATEWAY_S3_CORS_ALLOWED_ORIGINS_REGEX` | empty (off) | Origins allowed on port 8090 |
| `GATEWAY_CORS_ALLOWED_METHODS` | `GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS` | Methods allowed by CORS |
| `GATEWAY_CORS_ALLOWED_HEADERS` | `*, Authorization` | Request headers allowed by CORS |
| `GATEWAY_CORS_EXPOSE_HEADERS` | `Content-Length, Content-Range, Accept-Ranges, ETag` | Response headers a browser script may read |
| `GATEWAY_CORS_MAX_AGE` | `600` | Seconds a preflight answer is cached |

The web UI is configured in `frontend/.env`.

All ports are published on `127.0.0.1` only. To open them to the network, set `S3GRAM_BIND_ADDR` in
`env/compose.env` and `FRONTEND_BIND_ADDR` in `frontend/.env`.

| Port | What is served        |
|------|-----------------------|
| 8090 | S3 endpoint           |
| 8080 | Management API        |
| 3000 | Web UI                |

## Management API

All routes are on port `8080` and require the master token.

| Prefix            | Manages                                                  |
|-------------------|----------------------------------------------------------|
| `/ctl/v1/pool`    | Bots, chats, links, send limits, deletion queue, cache   |
| `/ctl/v1/storage` | Placement, stored files, replication, packing, history   |
| `/ctl/v1/s3`      | Buckets, objects, queues                                 |
| `/ctl/v1/iam`     | S3 access keys                                           |

## Limitations

- A single instance; no high availability.
- No multi-tenancy, billing or quotas.
- No versioning, lifecycle rules, object lock, events, website hosting, bucket policies or ACLs.
- `UploadPartCopy` and tagging are not implemented.
- S3 server-side encryption headers are accepted and ignored: the system always encrypts data itself.
- Addressing is path-style by default; virtual-host style needs `S3_BASE_DOMAIN`.

## License

The project is distributed under the MIT License. For details, refer to the [LICENSE][license-link] file.

<!-- LINKS -->

[go-shield]: https://img.shields.io/badge/Go-1.25-blue?logo=go&logoColor=white&labelColor=black&style=flat-square

[s3-shield]: https://img.shields.io/badge/API-S3%20compatible-brightgreen?labelColor=black&style=flat-square

[github-release-link]: https://github.com/anvilm/s3gram/releases

[github-release-shield]: https://img.shields.io/github/v/release/anvilm/s3gram?style=flat-square&sort=semver&logo=github&labelColor=black&color=brightgreen

[license-link]: LICENSE

[license-shield]: https://img.shields.io/badge/license-MIT-white?labelColor=black&style=flat-square

[ai-written-link]: #overview

[ai-written-shield]: https://img.shields.io/badge/written%20by-AI-9146FF?labelColor=black&style=flat-square