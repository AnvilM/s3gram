---
covers: [services/gateway/default.conf.template]
---
# Routing rules

How `default.conf.template` behaves where nginx rules are not obvious. The route list itself is the file; it is not repeated here.

## Matching order
- nginx picks an exact `location =` first. Otherwise it takes the longest prefix location; if that prefix is `^~`, it stops there. If it is a plain prefix, regex locations are tried in file order and the first match wins; with no regex match the longest prefix is used.
- Longer prefixes win over shorter ones.
- An exact location matches only that path; a deeper path falls through to the next matching location, or to `404`.
- A location proxies the path unchanged, including the query string, unless it has an explicit `rewrite`.

## Body limits and streaming
- The server default is `1m`; locations override it. The values are in the file.
- Upload locations (the S3 entry point) use `client_max_body_size 0` and `proxy_request_buffering off`; the body is streamed to the service, which enforces its own size limit.
- Locations that serve large files use `proxy_buffering off`, so downloads and `Range` requests stream. `Range`, `ETag` and `If-None-Match` are not touched.
- `GATEWAY_PROXY_TIMEOUT` is both `proxy_read_timeout` and `proxy_send_timeout`; it is large because uploads and downloads of big files run through the gateway.

## Method limits
- `limit_except` answers `403 forbidden` for a method outside the list; `GET` in the list also allows `HEAD`.
- Where a route has no `limit_except`, the service decides which methods exist.
- A preflight (`OPTIONS` with `Origin` and `Access-Control-Request-Method`) is answered `204` by a server-level `if` before location matching, so it works for any path and never reaches authentication.
- `Access-Control-Allow-Origin` is the request's `Origin` only when it matches `GATEWAY_CORS_ALLOWED_ORIGINS_REGEX`, otherwise empty.

## Error mapping
- `error_page` rewrites only what nginx itself produces: the result of an auth subrequest, body limit, method limit, rate limit, unknown path and upstream connection failure. Responses that a service sends are not intercepted: no `proxy_intercept_errors`.
- `502`, `503` and `504` made by nginx all become `502 upstream_unavailable`, so a timeout is `502`, not `504`.
- `limit_req_status 429` and `error_page 429` give `429 rate_limited`.
- Gateway error bodies have no `details`, unlike the shared envelope ([../../../docs/shared.md](../../../docs/shared.md#error-envelope)).

## Access log
- `/healthz` is not logged.
