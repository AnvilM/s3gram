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
    gateway --> iam
    gateway --> s3
    s3 --> blobstore
    blobstore --> tgpool
    tgpool -->|Bot API| telegram[(Telegram)]
```

| Service     | Role                                                                     |
|-------------|--------------------------------------------------------------------------|
| `gateway`   | The only published service: nginx, S3 endpoint and management routes     |
| `iam`       | Access keys, SigV4 verification, master token                            |
| `s3`        | S3 protocol and the catalog of buckets and objects                       |
| `blobstore` | Chunking, encryption, placement, replication and packing                 |
| `tgpool`    | The only service that talks to Telegram; registry of bots and chats      |

The services are independent Go modules that communicate over HTTP and Redis streams. Each one that has a database has
its own database and role. The full design is described in [docs/project.md](docs/project.md).

### Chats and placement

- An **inbox** chat receives uploads.
- A **storage** chat receives forwarded copies. All storage chats of the placement hold the same data.
- The **placement** says which bots upload and copy, and which chats hold the data. A file in a chat outside the
  placement does not count.

## Requirements

- Docker with Docker Compose
- At least one Telegram bot, created with [@BotFather](https://t.me/BotFather)
- A private channel or group for the inbox, and at least one more for copies
- Outbound HTTPS access to `api.telegram.org`

## Quick Start

The steps below run the **development** stack. For a server, see [Production](#production).

### 1. Prepare Telegram

1. Create a bot and save its token.
2. Create two private chats: one for the inbox, one for storage.
3. Add the bot to both as an administrator with the rights to post and delete messages.
4. Find the ID of each chat.

### 2. Start the stack

```bash
cp -r env/dev.example env/dev
cp frontend/.env.example frontend/.env.dev

# Backend
docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml up -d --build

# Web UI (start it after the backend)
docker compose --env-file frontend/.env.dev -f frontend/docker-compose.dev.yml up -d --build
```

The web UI is at <http://localhost:3000>. Sign in with the master token (`dev-master-token` in development).

### 3. Register the bot and chats

This can be done in the web UI or with the management API:

```bash
API=http://localhost:8080/ctl/v1
AUTH="Authorization: Bearer dev-master-token"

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

### 4. Store a file

```bash
export AWS_ACCESS_KEY_ID=TGSDEVROOTKEY0000001
export AWS_SECRET_ACCESS_KEY=devRootSecretAccessKey0123456789abcdefgh
export AWS_DEFAULT_REGION=us-east-1

aws --endpoint-url http://localhost:8090 s3 mb s3://demo
aws --endpoint-url http://localhost:8090 s3 cp ./photo.jpg s3://demo/
aws --endpoint-url http://localhost:8090 s3 ls s3://demo
```

## Production

```bash
cp -r env/prod.example env/prod
cp frontend/.env.example frontend/.env.prod
```

Replace every `CHANGE_ME` in `env/prod/*.env`; a service refuses to start while a secret still contains it.

- `BLOBSTORE_MASTER_KEY`, `TGPOOL_MASTER_KEY` and `IAM_MASTER_KEY` must hold the **same** value. Generate it with
  `openssl rand -base64 32`.
- The password in each `*_DATABASE_URL` must match the matching `DB_PASSWORD_*` in `postgres.env`.
- Set `GATEWAY_CORS_ALLOWED_ORIGINS_REGEX` to your own origin.
- Use bots and chats that the development stack does not use.

Then start the stack and register the bots and chats as in the [Quick Start](#3-register-the-bot-and-chats), with your
own master token.

```bash
docker compose --env-file env/prod/compose.env -f docker-compose.prod.yml up -d --build
docker compose --env-file frontend/.env.prod -f frontend/docker-compose.prod.yml up -d --build
```

> [!CAUTION]
> **Back up the master key and the Postgres database.** Without the key no data can be decrypted. Without the database
> the files stay in Telegram but cannot be found. There is no recovery for either.

Stop the frontend before running `down` on the backend: it is attached to the backend's network.

## Configuration

Each service reads only its own file in `env/<env>/`. Every variable is described by a comment in the file itself.

| File            | Contents                                                             |
|-----------------|----------------------------------------------------------------------|
| `compose.env`   | Published host ports                                                 |
| `postgres.env`  | Superuser, service roles and their passwords                         |
| `gateway.env`   | Proxy timeout and CORS                                               |
| `iam.env`       | Region, master token, root access key                                |
| `s3.env`        | Maximum object size, lifetime of unfinished uploads                  |
| `blobstore.env` | Master key, chunk size, packing, replication                         |
| `tgpool.env`    | Send limits, retries, download cache                                 |

The web UI is configured in `frontend/.env.dev` or `frontend/.env.prod`.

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

- One replica of each service; no high availability.
- No multi-tenancy, billing or quotas.
- No versioning, lifecycle rules, object lock, events, website hosting, bucket policies or ACLs.
- `UploadPartCopy` and tagging are not implemented.
- S3 server-side encryption headers are accepted and ignored: the system always encrypts data itself.
- Addressing is path-style by default; virtual-host style needs `S3_BASE_DOMAIN` and `IAM_BASE_DOMAIN`.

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