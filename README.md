# Backend

Independent Go services (including the `nginx` `gateway`) `postgres` and `redis`.

Each service is a separate Go module with its own database and database role, its own env file, and its own Dockerfiles. There is no shared code. Services communicate over HTTP and Redis streams ([docs/shared.md](docs/shared.md#events)).

Only the `gateway` is exposed externally: `:8080` for the management routes and `:8090` for the S3 endpoint (`GATEWAY_HOST_PORT`, `GATEWAY_S3_HOST_PORT`).

Project: a self-hosted S3-compatible storage system that physically stores data in Telegram (via the standard cloud Bot API, without a local server). Its purpose, service architecture and data flows are described in [docs/project.md](docs/project.md).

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
# dev: first copy env/dev.example to env/dev; after the stack is up register a test bot and a test chat through the management API (below)
cp -r env/dev.example env/dev
cp frontend/.env.example frontend/.env.dev
docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml up --build
# then the frontend (for dev without -d, run it in a second terminal)
docker compose --env-file frontend/.env.dev -f frontend/docker-compose.dev.yml up --build

# prod: first copy env/prod.example to env/prod and replace all CHANGE_ME placeholders in env/prod/*.env
cp -r env/prod.example env/prod
cp frontend/.env.example frontend/.env.prod
docker compose --env-file env/prod/compose.env -f docker-compose.prod.yml up -d --build
# then the frontend
docker compose --env-file frontend/.env.prod -f frontend/docker-compose.prod.yml up -d --build
```

- Only `tgpool` has internet access: outbound HTTPS requests to `api.telegram.org`. No incoming ports are exposed except for the `gateway`.
- Dev and prod run the same code on the same storage: Telegram. There is no local storage mode, so dev needs a test bot and two private test chats, an inbox chat and a storage chat, that the bot is an administrator of; never point dev at the chats of prod.
- Registration goes through the management API, in this order: add bots (`POST /ctl/v1/pool/bots`), add chats with a type, `inbox` or `storage` (`POST /ctl/v1/pool/chats`), the links are checked on registration and can be checked again at any time (`POST /ctl/v1/pool/check`), fill the default namespace (`PUT /ctl/v1/storage/namespaces/default`). Until the default namespace names an upload bot and an inbox chat, uploads answer `503`. The admin frontend does the same in its Pool and Namespaces pages.
- Every upload bot is an administrator of its inbox chats; every copy bot is an administrator of its storage chats and of the inbox chats it forwards from.
- Each service keeps one migration, `0001_init.sql`, which is edited in place, so a database is never migrated: after a change of the schema recreate the database volumes with `docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml down -v` (use the prod files and env for prod) and register the bots, chats and namespaces again.
- Named volumes: `pg_data` (Postgres), `redis_data` (Redis) and `tgpool_data`.
- `tgpool` keeps its cache and temporary files in the named volume `tgpool_data`, mounted at `/data` (`cache/`, `tmp/`); no other service uses it.
- `tgpool` keeps the bots, chats and links in its own database `tgpool`, and the owner manages them through the management routes under `/ctl/v1/pool` on the main gateway port with the master token. There are no bot token variables: bot tokens are stored sealed with `TGPOOL_MASTER_KEY`, the same value as `BLOBSTORE_MASTER_KEY`. Details: [services/tgpool/SERVICE.md](services/tgpool/SERVICE.md).
- `blobstore` encrypts every chunk with keys wrapped by a master key: `BLOBSTORE_MASTER_KEY` is 32 random bytes in standard base64 (`openssl rand -base64 32`). Keep a copy outside the system; without it no blob can be read. `env/dev.example` carries a fixed key for local use only. `blobstore` also keeps the namespaces, keeps copies of stored files and packs small blobs into shared stored files; the settings are in `env/<env>/blobstore.env`, the behavior in [services/blobstore/SERVICE.md](services/blobstore/SERVICE.md).
- `s3` serves the S3 protocol on port 8084 inside the compose network; S3 clients reach it through the gateway on port 8090 with an access key. Its management routes are served on a separate port, 8086 (`S3_CTL_LISTEN_ADDR`), reached through the main gateway port. Details: [services/s3/SERVICE.md](services/s3/SERVICE.md).
- `iam` verifies the signatures of S3 requests and keeps the access keys; the secrets of the keys are encrypted with `IAM_MASTER_KEY`, the same value as `BLOBSTORE_MASTER_KEY`. A root access key and the master token of the management routes are set in `env/<env>/iam.env`; further keys are created through the management route, see [services/iam/SERVICE.md](services/iam/SERVICE.md).
- Each service reads only its own env file (`env_file:` in Compose). `compose.env` contains only host ports used for Compose variable interpolation.
- `env/dev.example` and `env/prod.example` hold the same variables with the same comments; only values differ (log level and format, secrets, CORS origins, the Postgres host port).
- A service refuses to start if a secret contains `CHANGE_ME`, in every environment. The password in each `*_DATABASE_URL` must match the corresponding `DB_PASSWORD_*` in `postgres.env`.
- `POSTGRES_SERVICES` in `postgres.env` lists the services that get a role and a database; `tgpool` is one of them. The Postgres initialization script runs only when the `pg_data` volume is empty. When changing the set of databases, recreate the volume (`docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml down -v`) or create the role and database manually.

Management API entry points on the main gateway port, all with the master token:
- `/ctl/v1/pool`: bots, chats and links of `tgpool`, and statistics of the pool.
- `/ctl/v1/storage`: namespaces, usage of the stored files and statistics of the storage in `blobstore`.
- `/ctl/v1/s3`: statistics of the buckets, objects, downloads and requests in `s3`.
- `/ctl/v1/access-keys`: S3 access keys.
- `/ctl/v1/auth`: statistics of the access keys and auth decisions in `iam`.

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
## Frontend

Vue admin UI in `frontend/`, started by its own `frontend/docker-compose.dev.yml` or `frontend/docker-compose.prod.yml`, which joins the network of the backend stack: start the backend first, and stop the frontend before `down` of the backend. It is served on `FRONTEND_HOST_PORT` (default 3000) and proxies `/ctl` to `FRONTEND_API_UPSTREAM` (both in `frontend/.env.dev` or `frontend/.env.prod`, copied from `frontend/.env.example`). Sign in with `IAM_MASTER_TOKEN`.
