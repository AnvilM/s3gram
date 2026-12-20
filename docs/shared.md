# Shared conventions

Conventions that hold for every service. A service document links here instead of repeating them.

## Error envelope

Every service answers errors with one JSON shape (`internal/platform/httpx/errors.go`).

- The text of internal errors goes to the log with method, path, code and `X-Request-Id`.
- The S3 endpoint is the one exception: `s3` and the S3 server of the `gateway` answer S3 XML errors ([gateway](../services/gateway/SERVICE.md)).
- Service-specific codes, statuses and `details` shapes are listed in the owning `SERVICE.md` only when they are not derivable from the code.

## Authentication and identity headers

Services do not verify tokens or signatures. The `gateway` authenticates the caller (`auth_request`) and overwrites the trusted header on every proxied route through `services/gateway/snippets/hdr_*.conf`; a value sent by a client is discarded.

| Caller kind | Snippet | Header set |
|---|---|---|
| anonymous | `hdr_anon.conf` | `X-Owner-Id` is empty |
| master token (admin routes) | `hdr_master.conf` | `X-Owner-Id: master` |
| S3 access key | `hdr_s3.conf` | `X-Owner-Id: account:<access key id>` |

- `X-Owner-Id` is the only trusted identity header.
- `X-Request-Id` is set by the gateway (`proxy_common.conf`) and propagated by services in logs and outbound calls.
- A missing or empty identity header on a route that needs it is `401 unauthorized` from the service; `s3` answers `403 AccessDenied` XML instead.
- Routes under `/internal/v1/*` are not published by the gateway and are reachable only inside the compose network.

## Secrets
- A secret is a bot token, a key, a password, an access key secret, or any URL or string that contains one.
- A secret is never written to a log, a metric, an error text or a response; this includes the URL inside a Go `*url.Error`, which carries a bot token for Telegram calls. A client that builds a URL with a secret redacts it before the error leaves the client.
- Secrets are compared in constant time (`crypto/subtle`).
- Secrets come only from the service's own env file; the placeholder rule is in [Service startup and health](#service-startup-and-health).

## Service startup and health

- Configuration is read from environment variables by `internal/config/config.go` through `internal/platform/envcfg`. Each service reads only its own env file.
- A service refuses to start when a secret contains `CHANGE_ME`, in every environment (`internal/config/config.go`: every secret variable is checked there). A service has no behavior that depends on the environment (BD-0007).
- Migrations (goose, embedded into the binary) run at startup when `<SERVICE>_RUN_MIGRATIONS=true`.
- `GET /healthz` returns `200 {"status":"ok"}` (`503 unhealthy` when the service's own dependencies fail); the binary accepts the argument `healthcheck` for container healthchecks.
- Postgres roles and databases are created by `services/postgres/init-databases.sh` (one role and one database per service) only on an empty `pg_data` volume. A changed set of databases needs `down -v` or manual creation of the role and database.

## Outbound HTTP calls

- Clients live in the caller: `internal/clients/<service>/client.go`. The interface a service uses is defined by that client, not by documentation.
- Timeouts come from the caller's config (`<SERVICE>_UPSTREAM_TIMEOUT` and similar).
- Idempotent reads are retried on connection errors and 502/503/504 (usually 2 retries, 200 ms backoff; exact values are in each client). Writes are not retried unless the client says so.
- Services that decide access fail closed: an upstream error becomes `503 upstream_unavailable`, never a partial or permissive answer.

## Outbox

- Cleanup that must follow a row deletion is written to an `outbox` table in the same transaction as the deletion, executed right after commit by the request and later by a background worker with exponential backoff.
- Cleanup payload types live in the service's `internal/outbox`.

## Copied code

Services are independent, so some code is copied, not shared. A change to a copied file is applied to every copy.

- `internal/platform/{envcfg,httpx,health}` is present in services with an HTTP server of their own. Copies may differ by service-specific files.
- `internal/clients/<service>` is copied into each caller of that service.
- `internal/clients/tgpool` is present in `blobstore` and `recovery`.
- `internal/clients/blobstore` is present in `s3`.
- `internal/clients/recovery` is present in `blobstore`.
- `internal/sealed` (the chunk file format) is present in `blobstore` and `recovery`.
- Find copies with `find services -path '*/internal/platform/httpx/errors.go'` and `find services -path '*/internal/clients/<service>/client.go'` (adjust the path), for example `find services -path '*/internal/sealed/sealed.go'`.
