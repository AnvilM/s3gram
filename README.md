# Backend

Independent Go services (including the `nginx` `gateway`) and `postgres`.

Each service is a separate Go module with its own database and database role, its own env file, and its own Dockerfiles. There is no shared code. Services communicate exclusively over HTTP.

Only the `gateway` is exposed externally: `:8080` for the admin routes and `:8090` for the S3 endpoint (`GATEWAY_HOST_PORT`, `GATEWAY_S3_HOST_PORT`).

Project: a self-hosted S3-compatible storage system that physically stores data in Telegram (via the standard cloud Bot API, without a local server). Its purpose, service architecture, data flows, and recovery procedures are described in [docs/project.md](docs/project.md).

Status: all services exist; the list is in [AGENTS.md](AGENTS.md#services).

The list of services, ports and dependencies, documentation structure, and coding guidelines are defined in [AGENTS.md](AGENTS.md).

```text
env/dev.example/                 compose.env, postgres.env, <service>.env for dev; the working env/dev/ directory is not committed
env/prod.example/                the same files for prod, with CHANGE_ME placeholders; the working env/prod/ directory is not committed
services/<name>/                 service source code, Dockerfile.dev / Dockerfile.prod, .air.toml
services/postgres/               init-databases.sh: creates a role and database for each service
docker-compose.dev.yml           dev: hot reload via air, source code mounted at /app
docker-compose.prod.yml          prod: distroless, nonroot
docs/                            shared conventions, document templates, decisions
tools/docscheck.py               documentation validation
```

Documentation validation (rules are defined in AGENTS.md):

```sh
python3 tools/docscheck.py
```

List of documents affected by a change:

```sh
python3 tools/docscheck.py affected
```

## Running

```sh
# dev: first copy env/dev.example to env/dev and set the bootstrap variables in env/dev/tgpool.env
# (the token of a test bot, ids of a test data chat and a test control chat)
cp -r env/dev.example env/dev
docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml up --build

# prod: first copy env/prod.example to env/prod and replace all CHANGE_ME placeholders in env/prod/*.env
cp -r env/prod.example env/prod
docker compose --env-file env/prod/compose.env -f docker-compose.prod.yml up -d --build
```

- Only `tgpool` has internet access: outbound HTTPS requests to `api.telegram.org`. No incoming ports are exposed except for the `gateway`.
- Dev and prod run the same code on the same storage: Telegram. There is no local storage mode, so dev needs a test bot and two private test chats (data and control) that the bot is an administrator of; never point dev at the chats of prod.
- Named volumes: `pg_data` (Postgres), `tgpool_data` and `recovery_data`.
- `tgpool` keeps its cache and temporary files in the named volume `tgpool_data`, mounted at `/data` (`cache/`, `tmp/`); no other service uses it.
- `tgpool` keeps the bots, chats and links in its own database `tgpool`, and the owner manages them through the admin routes under `/admin/v1/pool` on the main gateway port with the master token. There are no bot token variables: bot tokens are stored sealed with `TGPOOL_MASTER_KEY`, the same value as `BLOBSTORE_MASTER_KEY`. `TGPOOL_BOOTSTRAP_BOT_TOKENS` and `TGPOOL_BOOTSTRAP_CHATS` seed an empty registry only (the first start and a restore) and must name at least one control bot and its control chat. Details: [services/tgpool/SERVICE.md](services/tgpool/SERVICE.md).
- `blobstore` encrypts every chunk with keys wrapped by a master key: `BLOBSTORE_MASTER_KEY` is 32 random bytes in standard base64 (`openssl rand -base64 32`). Keep a copy outside the system; without it no blob can be read. `env/dev.example` carries a fixed key for local use only. `blobstore` also keeps replicas of every stored file, packs small blobs into shared stored files and can scrub the stored files in the background; the settings are in `env/<env>/blobstore.env`, the behavior in [services/blobstore/SERVICE.md](services/blobstore/SERVICE.md).
- `s3` serves the S3 protocol on port 8084 inside the compose network; S3 clients reach it through the gateway on port 8090 with an access key. Details: [services/s3/SERVICE.md](services/s3/SERVICE.md).
- `iam` verifies the signatures of S3 requests and keeps the access keys; the secrets of the keys are encrypted with `IAM_MASTER_KEY`, the same value as `BLOBSTORE_MASTER_KEY`. A root access key and the master token of the admin routes are set in `env/<env>/iam.env`; further keys are created through the admin route, see [services/iam/SERVICE.md](services/iam/SERVICE.md).
- `recovery` snapshots the databases and the pool registry into every control chat of Telegram and restores them; its spool directory is the named volume `recovery_data`, mounted at `/data`. It dumps with the read-only role `recovery_dump` (password `DB_PASSWORD_RECOVERY_DUMP` in `postgres.env`, equal to `RECOVERY_DUMP_PASSWORD`), created by the Postgres initialization script. `RECOVERY_MASTER_KEY` is the same value as `BLOBSTORE_MASTER_KEY`. Snapshot routes are under `/admin/v1/recovery` on the main gateway port with the master token. Details: [services/recovery/SERVICE.md](services/recovery/SERVICE.md).
- Each service reads only its own env file (`env_file:` in Compose). `compose.env` contains only host ports used for Compose variable interpolation.
- `env/dev.example` and `env/prod.example` hold the same variables with the same comments; only values differ (log level and format, secrets, CORS origins, the Postgres host port).
- A service refuses to start if a secret contains `CHANGE_ME`, in every environment. The password in each `*_DATABASE_URL` must match the corresponding `DB_PASSWORD_*` in `postgres.env`.
- `POSTGRES_SERVICES` in `postgres.env` lists the services that get a role and a database; `tgpool` is one of them. The Postgres initialization script runs only when the `pg_data` volume is empty. When changing the set of databases, recreate the volume (`docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml down -v`) or create the role and database manually.

Admin API entry points on the main gateway port, all with the master token:
- `/admin/v1/pool`: bots, chats and links of `tgpool`.
- `/admin/v1/storage`: usage of the stored files in `blobstore`.
- `/admin/v1/recovery`: snapshots.
- `/admin/v1/access-keys`: S3 access keys.

## Restore

Restoring the databases of a clean host from the pinned snapshot. Start `postgres` and `tgpool` first. Set `TGPOOL_MASTER_KEY` (and the other master key variables) to the master key, set `TGPOOL_BOOTSTRAP_BOT_TOKENS` to the token of at least one control bot and `TGPOOL_BOOTSTRAP_CHATS` to its control chat (`<chat id>:control`) in `tgpool.env`, then run the command with a superuser URL of Postgres. The tokens of data bots are not needed: the registry of the snapshot brings them back. The target databases must be empty. Details: [services/recovery/docs/restore.md](services/recovery/docs/restore.md).

```sh
# prod
docker compose --env-file env/prod/compose.env -f docker-compose.prod.yml up -d postgres tgpool
docker compose --env-file env/prod/compose.env -f docker-compose.prod.yml run --rm --no-deps \
  -e RECOVERY_RESTORE_ADMIN_URL='postgres://postgres:<password>@postgres:5432/postgres?sslmode=disable' recovery restore

# dev
docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml up -d postgres tgpool
docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml run --rm --no-deps \
  -e RECOVERY_RESTORE_ADMIN_URL='postgres://postgres:postgres@postgres:5432/postgres?sslmode=disable' recovery go run ./cmd/recovery restore
```

## Checks

From `backend/`:

```sh
python3 tools/docscheck.py
```

Documentation validation.

Go checks for a service, if Go is not installed locally:

```sh
docker run --rm -v "$PWD/services/<name>":/app -w /app -e GOTOOLCHAIN=local -e CGO_ENABLED=0 golang:1.25-alpine \
  sh -c 'test -z "$(gofmt -l .)" && go vet ./... && go test ./...'
```

## Building a Single Service

```sh
docker build -f services/<name>/Dockerfile.prod -t <project>-<name> services/<name>
```

`go.sum` is committed to the repository. Images are built as-is.

## Updating Dependencies

From the directory of the relevant service:

```sh
go get <module>@<version> && go mod tidy
```

Commit both `go.mod` and `go.sum` afterwards.