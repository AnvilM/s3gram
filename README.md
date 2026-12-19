# Backend

Independent Go services (including the `nginx` `gateway`) and `postgres`.

Each service is a separate Go module with its own database and database role, its own env file, and its own Dockerfiles. There is no shared code. Services communicate exclusively over HTTP.

Only the `gateway` (`:8080`) is exposed externally.

Project: a self-hosted S3-compatible storage system that physically stores data in Telegram (via the standard cloud Bot API, without a local server). Its purpose, service architecture, data flows, and recovery procedures are described in [docs/project.md](docs/project.md).

Status: only the `gateway` and the service template have been implemented. The implementation order for the remaining services is described in [Milestones](docs/project.md#milestones).

The list of services, ports and dependencies, documentation structure, and coding guidelines are defined in [AGENTS.md](AGENTS.md).

```text
env/dev/                         compose.env, postgres.env, <service>.env
env/prod.example/                same files for prod, with CHANGE_ME placeholders; the working env/prod/ directory is not committed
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
# dev
docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml up --build

# prod: first copy env/prod.example to env/prod and replace all CHANGE_ME placeholders in env/prod/*.env
cp -r env/prod.example env/prod
docker compose --env-file env/prod/compose.env -f docker-compose.prod.yml up -d --build
```

- Only `tgpool` (once implemented) has internet access: outbound HTTPS requests to `api.telegram.org`. No incoming ports are exposed except for the `gateway`.
- Each service reads only its own env file (`env_file:` in Compose). `compose.env` contains only host ports used for Compose variable interpolation.
- In prod, services refuse to start if secrets contain `CHANGE_ME`. The password in each `*_DATABASE_URL` must match the corresponding `DB_PASSWORD_*` in `postgres.env`.
- The Postgres initialization script runs only when the `pg_data` volume is empty. When changing the set of databases, recreate the volume (`docker compose --env-file env/dev/compose.env -f docker-compose.dev.yml down -v`) or create the role and database manually.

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