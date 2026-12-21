# Shared conventions

Conventions that hold for every service. A service document links here instead of repeating them.

## Error envelope

Every service answers errors with one JSON shape (`internal/platform/httpx/errors.go`).

- The text of internal errors goes to the log with method, path, code and `X-Request-Id`.
- `rate_limited` (`429` from `tgpool`, `503` from `blobstore`) means that a send limit stands in the way; `no_target` (`503`) that nothing can take a send. Both carry `Retry-After` in seconds.
- The S3 endpoint is the one exception: `s3` and the S3 server of the `gateway` answer S3 XML errors ([gateway](../services/gateway/SERVICE.md)).
- Service-specific codes, statuses and `details` shapes are listed in the owning `SERVICE.md` only when they are not derivable from the code.

## Authentication and identity headers

Services do not verify tokens or signatures. The `gateway` authenticates the caller (`auth_request`) and overwrites the trusted header on every proxied route through `services/gateway/snippets/hdr_*.conf`; a value sent by a client is discarded.

| Caller kind | Snippet | Header set |
|---|---|---|
| master token (management routes) | `hdr_master.conf` | `X-Owner-Id: master` |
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
- A transfer of a large body has an idle timeout and no limit on its total time.
- Idempotent reads are retried on connection errors and 502/503/504 (usually 2 retries, 200 ms backoff; exact values are in each client). Writes are not retried unless the client says so.
- Services that decide access fail closed: an upstream error becomes `503 upstream_unavailable`, never a partial or permissive answer.

## Outbox

- Cleanup that must follow a row deletion is written to an `outbox` table in the same transaction as the deletion, executed right after commit by the request and later by a background worker with exponential backoff.
- The worker is told about new rows by a [wake-up signal](#wake-up-signals).
- Cleanup payload types live in the service's `internal/outbox`.

## Events
- Services announce changes to each other over Redis Streams (BD-0016): `pool.events` from `tgpool` to `blobstore`, `blob.events` from `blobstore` to `s3`.
- Redis is never the source of truth: an entry only tells what to read or apply, and a consumer can rebuild its state over HTTP.
- A service starts and serves uploads and downloads while Redis is down, and `/healthz` ignores it.
- A publisher writes the entry to its `event_outbox` table in the transaction of the change.
- The relay is woken when a row is committed, sends the rows in id order, trims the stream to about 100000 entries, deletes what it sent, stops at the first failure and retries with a backoff.
- A consumer reads through a consumer group under a stable name and takes its own unacknowledged entries first.
- An entry is acknowledged only after its change is committed; a duplicate is harmless.
- A consumer session creates the group, then reconciles over HTTP; a new session follows a start, a failure of Redis, a lost group or a stream trimmed past the last entry read.
- `blob.events` carry the availability of a blob: `ok`, `unavailable`, `hidden` or `erased`.
- There is no periodic reconciliation.

## Wake-up signals
- Background workers look for work only when told or when it is due (`internal/platform/wake`).
- Postgres is the source of truth: a Redis Pub/Sub message only means "there is work" and carries no data.
- Each worker of a service has one channel, `<service>:wake:<worker>`.
- A worker subscribes before it reads the database, and runs a round at start and on every new subscription.
- A signal is published after the commit; a failed publish is retried with a backoff until it succeeds, without blocking the request.
- A signal that arrives during a round causes exactly one more round.
- Between rounds a worker sleeps until a signal or the next due time; with no due time it waits for the signal.
- A round that fails or makes no progress is followed by a backoff from 5 s doubling to 1 h.
- While Redis is down background work is delayed and nothing else: requests are served, and the work committed meanwhile is done after Redis returns, without a restart.
- A worker whose work only becomes due by age sleeps until that time and needs no signal.

## Statistics
- Every service except `gateway` counts its own traffic and serves it itself (BD-0017).
- A count only adds to a bounded map in memory; the database of the service is written in the background, and Redis is not used.
- The map is written every `<SERVICE>_STATS_FLUSH_INTERVAL` and at shutdown, in one transaction.
- A count goes into the `minute`, `hour` and `day` rows at once; old rows are pruned after `<SERVICE>_STATS_RETENTION_*`.
- A failed write keeps the counts for the next one; a process that is killed loses the counts not yet written.
- A count that would grow the map above its bound is dropped; the current state answers the number as `dropped_records`.
- `GET <prefix>/stats/series` answers the history of one metric, grouped by the dimensions of the metric.
- An unknown metric, step or dimension, or too many points or series, is `422 validation_failed`.
- `tgpool`, `blobstore` and `s3` also sample gauges of their current state once per hour into their own database (`internal/platform/snapshot`).
- A sample is idempotent for its hour; the latest sample of a day is kept as the `day` row too; both follow the retention of their resolution.
- A sampled metric has the `step` `hour` or `day` and the one dimension `dimension`; without `group_by` the dimensions are summed up.
- A sample that fails or misses a metric is taken again a minute later within its hour; an hour without a sample has no point.

## Copied code

Services are independent, so some code is copied, not shared. A change to a copied file is applied to every copy.

- `internal/platform/{envcfg,httpx,health}` is present in services with an HTTP server of their own. Copies may differ by service-specific files.
- `internal/platform/stats` is present in `tgpool`, `blobstore`, `s3` and `iam`; the copies are identical.
- `internal/platform/snapshot` is present in `tgpool`, `blobstore` and `s3`; the copies differ only in the module path.
- `internal/platform/events` and `internal/platform/wake` are present in `tgpool`, `blobstore` and `s3`.
- `internal/clients/<service>` is copied into each caller of that service.
- `internal/clients/tgpool` is present in `blobstore`.
- `internal/clients/blobstore` is present in `s3`.
- Find copies with `find services -path '*/internal/platform/httpx/errors.go'` and `find services -path '*/internal/clients/<service>/client.go'` (adjust the path).
