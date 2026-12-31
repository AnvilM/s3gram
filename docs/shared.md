# Shared conventions

Conventions that hold for every module. A module document links here instead of repeating them.

## Error envelope

The HTTP listener answers errors with one JSON shape (`backend/internal/platform/httpx/errors.go`).

- The text of internal errors goes to the log with method, path, code and `X-Request-Id`.
- The S3 protocol is the one exception: the S3 listener and the S3 server of the `gateway` answer S3 XML errors ([gateway](../gateway/MODULE.md)).
- Codes, statuses and `details` shapes of one module are listed in its `MODULE.md` only when they are not derivable from the code.

## Authentication and identity headers

Management and S3 handlers do not verify tokens or signatures. The `gateway` authenticates the caller (`auth_request`) and overwrites the trusted header on every proxied route through `gateway/snippets/hdr_*.conf`; a value sent by a client is discarded.

| Caller kind | Snippet | Header set |
|---|---|---|
| master token (management routes) | `hdr_master.conf` | `X-Owner-Id: master` |
| S3 access key | `hdr_s3.conf` | `X-Owner-Id: account:<access key id>` |

- `X-Owner-Id` is the only trusted identity header.
- `X-Request-Id` is set by the gateway (`proxy_common.conf`) and written to the logs.
- A missing or empty identity header on a route that needs it is `401 unauthorized`; the S3 protocol answers `403 AccessDenied` XML instead.
- The routes under `/internal/v1/auth/` are not published by the gateway; the application serves them on loopback, inside the container only.

## Secrets
- A secret is a bot token, a key, a password, an access key secret, or any URL or string that contains one.
- A secret is never written to a log, a metric, an error text or a response; this includes the URL inside a Go `*url.Error`, which carries a bot token for Telegram calls. Code that builds a URL with a secret redacts it before the error leaves the package.
- Secrets are compared in constant time (`crypto/subtle`).
- Secrets come only from the env file of the application; the placeholder rule is in [Startup and health](#startup-and-health).
- There is one master key, `MASTER_KEY`; every module derives its own key from it.

## Startup and health

- Configuration is read from environment variables by `backend/internal/config` through `backend/internal/platform/envcfg`; it reports every error at once.
- The application refuses to start when a secret contains `CHANGE_ME`, in every environment. It has no behavior that depends on the environment (BD-0007).
- Migrations (goose, embedded into the binary) run at startup when `RUN_MIGRATIONS=true`.
- `GET /healthz` on the HTTP listener returns `200 {"status":"ok"}`, and `503` when the database does not answer; Telegram is not asked. The binary accepts the argument `healthcheck` for container healthchecks.
- The S3 listener has no health route.
- The database is external and must exist before the start.

## Module calls

- A module calls another one through an interface that the caller declares in its `service` package.
- Allowed imports between modules are in [AGENTS.md](../AGENTS.md#modules).
- Errors that cross a module boundary are the typed errors of the called module, not HTTP errors.
- A stream that is shorter or longer than asked for is an error, never a clean end.
- A send limit is returned to the caller as an error with its wait; the caller decides whether to wait (BD-0015).

## Wake-up signals
- Background workers look for work only when told or when it is due (`backend/internal/platform/wake`).
- The database is the source of truth: a signal only means "there is work" and carries no data.
- A worker runs a round at start, on a signal and at the time its last round named.
- A signal is sent after the commit and never blocks.
- A signal that arrives during a round causes exactly one more round.
- Between rounds a worker sleeps until a signal or the next due time; with no due time it waits for the signal.
- A round that fails or makes no progress is followed by a backoff from 5 s doubling to 1 h.
- A worker whose work only becomes due by age sleeps until that time and needs no signal.
- Workers stop after the HTTP servers, because a running request may wait for one.

## Management routes
- No statistics are stored; management reads are computed from working data (BD-0022).
- One response holds one list, one entity, or the figures of one thing; never unrelated groups or two lists.
- The first segment after `/ctl/v1` is the module: `pool` (`tgpool`), `storage` (`blobstore`), `s3`, `iam`.
- Collections are plural nouns; filters are query parameters.
- A list is `{"items": [...]}`; a paginated list adds `next_cursor`.
- An entity or figures are a bare object.
- An answer built from the 30 s cache of `s3` adds `generated_at`.
- Every management route requires `master`.
