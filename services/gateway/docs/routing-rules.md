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
- The admin prefixes are `^~` locations: each publishes every path below its prefix and nothing else, so a service route outside its admin prefix is never reachable from outside (GWY-3, GWY-4).

## Body limits and streaming
- The server default is `1m`; locations override it. The values are in the file.
- The S3 server sets `client_max_body_size 0`, `proxy_request_buffering off` and `proxy_buffering off` for the whole server; the body is streamed to the service, which enforces its own size limit, and downloads and `Range` requests stream. `Range`, `ETag` and `If-None-Match` are not touched.
- The `/_auth_*` locations set `client_max_body_size 0` too ([auth-flow.md](auth-flow.md#rules-that-keep-the-flow-safe)).
- `GATEWAY_PROXY_TIMEOUT` is both `proxy_read_timeout` and `proxy_send_timeout`; it is large because uploads and downloads of big files run through the gateway.

## Method limits
- `limit_except` answers `403 forbidden` for a method outside the list; `GET` in the list also allows `HEAD`.
- Where a route has no `limit_except`, the service decides which methods exist.
- A preflight (`OPTIONS` with `Origin` and `Access-Control-Request-Method`) is answered `204` by a server-level `if` before location matching, so it works for any path and never reaches authentication.
- `Access-Control-Allow-Origin` is the request's `Origin` only when it matches `GATEWAY_CORS_ALLOWED_ORIGINS_REGEX`, otherwise empty.

## S3 server
- It listens on its own port, so S3 paths never collide with the routes of the main server.
- It has one proxied location, `/`, plus the internal `/_auth_s3`; every path is passed to `s3` unchanged, with its query, after `iam` allowed it.
- It sends no CORS headers and has no body limit and no buffering.
- It uses the same proxy timeout as the main server.

## Error mapping
- `error_page` rewrites only what nginx itself produces: the result of an auth subrequest, body limit, method limit, rate limit, unknown path and upstream connection failure. Responses that a service sends are not intercepted: no `proxy_intercept_errors`.
- On the main server, `502`, `503` and `504` made by nginx all become `502 upstream_unavailable`, so a timeout is `502`, not `504`.
- On the main server, `limit_req_status 429` and `error_page 429` give `429 rate_limited`.
- Gateway error bodies on the main server have no `details`, unlike the shared envelope ([../../../docs/shared.md](../../../docs/shared.md#error-envelope)).
- The S3 server answers what nginx produces in S3 XML only, with `Code`, `Message` and `RequestId` (BD-0004, GWY-5).
- On the S3 server, `401` from `iam` is `403 SignatureDoesNotMatch` and `403` is `403 AccessDenied`.
- On the S3 server, `429` is `503 SlowDown`, `500` is `500 InternalError`, and `502`, `503`, `504` are `503 ServiceUnavailable`.
- The `RequestId` of an XML error is the `X-Request-Id` of the request.
- Answers of `s3` itself, including its `403`, `500` and `503`, pass through unchanged.

## Access log
- `/healthz` is not logged.
