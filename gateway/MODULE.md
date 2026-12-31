---
module: gateway
id: GWY
covers: [gateway/**]
---
# gateway

## Purpose
The only published service: an nginx reverse proxy in front of the application.
It authenticates the caller, sets the trusted identity header, routes to the application and shapes errors that nginx itself produces.
It has two servers: the main one (management routes, JSON errors) and the S3 endpoint on its own port (S3 XML errors).

## Boundaries
- Owns: which paths are public, which caller kind each path needs, the trusted header sent to the application, request body limits, CORS.
- Does not own: tokens, access keys or any business rule. It only reacts to the verdict of the application, which decides what the identity may do.
- Does not parse request bodies or rewrite responses; answers of the application (including its errors) pass through unchanged.
- Has no database, no state between requests, no response cache and no verdict cache. The only runtime state is the keepalive pool to upstreams.
- Not Go code: its `/healthz` checks nothing else and its errors differ from the shared envelope (see Interfaces).

## Interfaces
- Routes: `default.conf.template`, one `location` per route group. Trusted header: `snippets/hdr_*.conf` (caller kinds: [../docs/shared.md](../docs/shared.md#authentication-and-identity-headers)).
- The main server publishes the management routes of `iam` (access keys), `tgpool` (pool registry), `blobstore` (storage) and `s3` (catalog) for the `master` caller kind.
- The S3 endpoint is a second `server` block on its own port: every request is verified by `iam` and proxied to the S3 listener ([docs/auth-flow.md](docs/auth-flow.md#s3-subrequest), [docs/routing-rules.md](docs/routing-rules.md#s3-server)).
- Errors made by nginx on the main server have no `details` field, unlike the shared envelope; on the S3 endpoint they are S3 XML (GWY-5); errors of the application pass through as they are ([docs/routing-rules.md](docs/routing-rules.md#error-mapping)).
- `/healthz` answers `200` only for requests from the container's loopback (container healthcheck) and `404` from outside; it does not check the application.
- `/internal/*` is `404` from outside.
- Configuration: `GATEWAY_*` variables of `env/gateway.env`, substituted into the template at container start.
- Path-style addressing works as is; virtual-host style needs `S3_BASE_DOMAIN`.
- `Host` reaches the application as the client sent it, with its port, because SigV4 signs it.

## Dependencies
- Calls: `app:8080` for the auth subrequests and the management routes, `app:8081` for the S3 protocol. Each is one address; there is no balancing.
- Called by: external clients.

## Invariants
- GWY-1: every proxied location overwrites the trusted header `X-Owner-Id` through one `hdr_*.conf`; a client value never reaches the application.
- GWY-3: deny by default: `/internal/*` and every path without a `location` are `404`.
- GWY-4: every management prefix (`/ctl/v1/iam`, `/ctl/v1/pool`, `/ctl/v1/storage`, `/ctl/v1/s3`) passes only after `iam` verified the master token; the caller kinds are never accepted for each other, and `X-Owner-Id` comes only from the location's kind, never from the client.
- GWY-5: the S3 server answers nginx-made errors in S3 XML only (BD-0004).
- GWY-6: the S3 location passes only after `auth_request` to `iam` succeeded; a failure of the subrequest is `500`, never a pass.

## Failure behavior
- The auth subrequest unreachable, timing out or failing -> `500 internal` on the main server and `500 InternalError` XML on the S3 endpoint; the request is not passed on.
- The application unreachable or timing out (nginx-made `502`/`504`) -> `502 upstream_unavailable` on the main server and `503 ServiceUnavailable` XML on the S3 endpoint. A `502`/`503`/`504` that the application sends itself passes through with its own body.
- With `proxy_request_buffering off` nginx may accept some body bytes before the application rejects an upload.
- `GATEWAY_PROXY_TIMEOUT` must exceed `MAX_LIMIT_WAIT`, the longest pause of a running transfer.
- Body over the location limit -> `413 payload_too_large`; the request never reaches the application. The S3 endpoint has no limit.
- Verdict `401` from `iam` on the S3 endpoint -> `403 SignatureDoesNotMatch`; verdict `403` -> `403 AccessDenied`.
- The host name of the application does not resolve at nginx start -> nginx does not start; compose starts the gateway after the application is healthy. A recreated application with a new address needs a gateway restart.
- Preflight `OPTIONS` with `Origin` and `Access-Control-Request-Method` from an allowed origin -> `204` from the gateway, the application is not called.

## Code map
- `default.conf.template`: CORS, error pages, healthcheck, internal and fallback locations, the management routes, the S3 server.
- `snippets/proxy_common.conf`: headers common to every proxied request (`X-Request-Id`, `X-Real-IP`, keepalive).
- `snippets/hdr_master.conf`: header set of the `master` caller kind.
- `snippets/hdr_s3.conf`: header set of the S3 access key caller kind.
- `Dockerfile`, `Dockerfile.dev`: `nginx:1.27-alpine` with the template and snippets copied in.
- `env/gateway.env`: proxy timeout, CORS values; the published host ports are in `env/compose.env`.

## Topics
- [docs/auth-flow.md](docs/auth-flow.md): the auth subrequest contract, variables, how to add a route.
- [docs/routing-rules.md](docs/routing-rules.md): nginx matching order, body limits and streaming, error mapping as used in this config.
