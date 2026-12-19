---
service: gateway
id: GWY
port: 8080
db: none
covers: [services/gateway/**]
---
# gateway

## Purpose
The only published service: an nginx reverse proxy in front of all others.
It authenticates the caller, sets the trusted identity header, routes to the owning service and shapes errors that nginx itself produces.

## Boundaries
- Owns: which paths are public, which caller kind each path needs, the trusted header sent to services, request body limits, CORS.
- Does not own: tokens, access keys or any business rule. It only reacts to the verdict of the verifying service; services decide what the identity may do.
- Does not parse request bodies or rewrite responses; service answers (including their errors) pass through unchanged.
- Has no database, no state between requests, no response cache and no verdict cache. The only runtime state is the keepalive pool to upstreams.
- Not a Go service: no `internal/` packages, no `/healthz` dependency check and no `docs/shared.md` error envelope (see Interfaces).

## Interfaces
- Routes: `default.conf.template`, one `location` per route group. Trusted header: `snippets/hdr_*.conf` (caller kinds: [../../docs/shared.md](../../docs/shared.md#authentication-and-identity-headers)).
- Errors made by nginx itself have no `details` field, unlike the shared envelope; errors of services pass through as they are ([docs/routing-rules.md](docs/routing-rules.md#error-mapping)).
- `/healthz` answers `200` only for requests from the container's loopback (container healthcheck) and `404` from outside; it checks no upstream.
- `/internal/*` is `404` from outside.
- Configuration: `GATEWAY_*` variables of `env/<env>/gateway.env`, substituted into the template at container start.
- No route to a service exists yet; the S3 entry point is planned in [../../docs/project.md](../../docs/project.md#gateway).

## Dependencies
- Calls: none.
- Routes to: none. Each upstream is one address; there is no balancing.
- Called by: external clients.

## Invariants
- GWY-1: every proxied location overwrites the trusted header `X-Owner-Id` through one `hdr_*.conf`; a client value never reaches a service.
- GWY-3: deny by default: `/internal/*` and every path without a `location` are `404`.
- GWY-4: the caller kinds are verified separately and are never accepted for each other; `X-Owner-Id` comes only from the location's kind, never from the client.

## Failure behavior
- A routed service unreachable or timing out (nginx-made `502`/`504`) -> `502 upstream_unavailable`. A `502`/`503`/`504` that a service sends itself passes through with the service's own body.
- Body over the location limit -> `413 payload_too_large`; the request never reaches the service.
- Method outside `limit_except` -> `403 forbidden`.
- An upstream host name that does not resolve at nginx start -> nginx does not start; compose starts the gateway after every upstream is healthy. A recreated service with a new address needs a gateway restart.
- Preflight `OPTIONS` with `Origin` and `Access-Control-Request-Method` -> `204` from the gateway, upstream is not called.

## Code map
- `default.conf.template`: CORS, error pages, healthcheck, internal and fallback locations.
- `snippets/proxy_common.conf`: headers common to every proxied request (`X-Request-Id`, `X-Real-IP`, keepalive).
- `snippets/hdr_anon.conf`: header set of a location without authentication.
- `snippets/hdr_master.conf`: header set of the `master` caller kind.
- `Dockerfile.dev`, `Dockerfile.prod`: `nginx:1.27-alpine` with the template and snippets copied in.
- `env/<env>/gateway.env`: proxy timeout, CORS values.

## Topics
- [docs/auth-flow.md](docs/auth-flow.md): the auth subrequest contract, variables, how to add a route.
- [docs/routing-rules.md](docs/routing-rules.md): nginx matching order, body limits and streaming, method limits, error mapping as used in this config.
