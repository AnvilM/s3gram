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
    client[S3 client] -->|:8090| gateway
    ui[Web UI] -->|:8080| gateway
    gateway --> app[s3gram]
    app --> db[(PostgreSQL)]
    app -->|Bot API| telegram[(Telegram)]
```

`gateway` is nginx, the only published service. `s3gram` is one Go binary that runs as a single instance and keeps its
index in one PostgreSQL database that you provide. Inside it:

| Module      | Role                                                                     |
|-------------|--------------------------------------------------------------------------|
| `iam`       | Access keys, SigV4 verification, master token                            |
| `s3`        | S3 protocol and the catalog of buckets and objects                       |
| `blobstore` | Chunking, encryption, placement, replication and packing                 |
| `tgpool`    | The only module that talks to Telegram; registry of bots and chats       |

The full design is described in [docs/project.md](docs/project.md).

```
backend/    the Go application
gateway/    nginx
frontend/   web UI, deployed separately
env/        configuration examples
docs/       design, conventions, decisions
```

### Chats and placement

- An **inbox** chat receives uploads.
- A **storage** chat receives forwarded copies. All storage chats of the placement hold the same data.
- The **placement** says which bots upload and copy, and which chats hold the data. A file in a chat outside the
  placement does not count.

## Requirements

- Docker with Docker Compose
- A PostgreSQL server that the containers can reach (the project does not run one)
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
# Backend
docker compose --env-file env/compose.env up -d --build

# Web UI (start it after the backend)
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

Stop the frontend before running `down` on the backend: it is attached to the backend's network.

## Development

The development stack rebuilds the application on every change and serves the web UI with hot reload. Its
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

The files of `env/`, copied from `env/.example/`; every variable is described by a comment in the file itself.

| File          | Contents                                              |
|---------------|-------------------------------------------------------|
| `app.env`     | Everything of the application, see the table below    |
| `gateway.env` | Proxy timeout and CORS                                |
| `compose.env` | Published address and host ports                      |

| Variables in `app.env` | Configure |
|---|---|
| `LOG_LEVEL`, `LOG_FORMAT` | Logging |
| `HTTP_LISTEN_ADDR`, `S3_LISTEN_ADDR`, `READ_HEADER_TIMEOUT` | Listeners |
| `DATABASE_URL`, `DB_MAX_CONNS`, `RUN_MIGRATIONS` | Database |
| `MASTER_KEY`, `MASTER_TOKEN`, `ROOT_ACCESS_KEY_ID`, `ROOT_SECRET_ACCESS_KEY` | Keys and credentials |
| `S3_REGION`, `S3_BASE_DOMAIN`, `S3_MAX_CLOCK_SKEW`, `S3_MAX_OBJECT_BYTES` | S3 endpoint |
| `ADMISSION_MAX_WAIT`, `INTENT_TTL`, `MULTIPART_TTL` | Uploads |
| `CHUNK_SIZE`, `MAX_STORED_FILE_BYTES`, `PACK_MAX_BLOB_BYTES`, `MAX_CONCURRENT_WRITES` | Storage |
| `REPLICATE_CONCURRENCY`, `PURGE_BATCH`, `MAX_LIMIT_WAIT` | Background work and send limit waits |
| `DATA_DIR`, `CACHE_MAX_BYTES` | Download cache |
| `TELEGRAM_*` | Bot API address, send limits, retries, timeouts, link checks |

The web UI is configured in `frontend/.env`.

All ports are published on `127.0.0.1` only. To open them to the network, set `GATEWAY_BIND_ADDR` in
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