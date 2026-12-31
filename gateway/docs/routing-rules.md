---
covers: [gateway/default.conf.template]
---
# Routing rules

How `default.conf.template` behaves where nginx rules are not obvious. The route list itself is the file; it is not repeated here.

## Matching order
- nginx picks an exact `location =` first. Otherwise it takes the longest prefix location; if that prefix is `^~`, it stops there. If it is a plain prefix, regex locations are tried in file order and the first match wins; with no regex match the longest prefix is used.
- Longer prefixes win over shorter ones.
- An exact location matches only that path; a deeper path falls through to the next matching location, or to `404`.
- A location proxies the path unchanged, including the query string, unless it has an explicit `rewrite`.
- The management prefixes are `^~` locations: each publishes every path below its prefix and nothing else, so a route of the application outside the management prefixes is never reachable from outside (GWY-3, GWY-4).

## Body limits and streaming
- The server default is `1m`; locations override it. The values are in the file.
- The S3 server sets `client_max_body_size 0`, `proxy_request_buffering off` and `proxy_buffering off` for the whole server; the body is streamed to the application, which enforces its own size limit, and downloads and `Range` requests stream. `Range`, `ETag` and `If-None-Match` are not touched.
- The `/_auth_*` locations set `client_max_body_size 0` too ([auth-flow.md](auth-flow.md#rules-that-keep-the-flow-safe)).
- `GATEWAY_PROXY_TIMEOUT` is both `proxy_read_timeout` and `proxy_send_timeout`; it is large because uploads and downloads of big files run through the gateway.

## CORS
- Each server has its own list of origins: `GATEWAY_CORS_ALLOWED_ORIGINS_REGEX` for the main one, `GATEWAY_S3_CORS_ALLOWED_ORIGINS_REGEX` for the S3 one. An empty list turns CORS off.
- CORS headers are sent only for an allowed origin, on errors too.
- A preflight (`OPTIONS` with `Origin` and `Access-Control-Request-Method`) from an allowed origin is answered `204` by a server-level `if` before location matching, so it never reaches authentication.
- A preflight from any other origin is handled like every other request.
- The S3 server always exposes `ETag`, which browser multipart uploads read.

## S3 server
- It listens on its own port, so S3 paths never collide with the routes of the main server.
- It has one proxied location, `/`, plus the internal `/_auth_s3`; every path is passed to the S3 listener unchanged, with its query, after `iam` allowed it.
- It has no body limit and no buffering.
- It uses the same proxy timeout as the main server.

## Error mapping
- `error_page` rewrites only what nginx itself produces: the result of an auth subrequest, body limit, unknown path and upstream connection failure. Responses that the application sends are not intercepted: no `proxy_intercept_errors`.
- On the main server, `502`, `503` and `504` made by nginx all become `502 upstream_unavailable`, so a timeout is `502`, not `504`.
- Gateway error bodies on the main server have no `details`, unlike the shared envelope ([../../docs/shared.md](../../docs/shared.md#error-envelope)).
- The S3 server answers what nginx produces in S3 XML only, with `Code`, `Message` and `RequestId` (BD-0004, GWY-5).
- On the S3 server, `401` from `iam` is `403 SignatureDoesNotMatch` and `403` is `403 AccessDenied`.
- On the S3 server, `500` is `500 InternalError`, and `502`, `503`, `504` are `503 ServiceUnavailable`.
- The `RequestId` of an XML error is the `X-Request-Id` of the request.
- Answers of the application itself, including its `403`, `500` and `503`, pass through unchanged.

## Access log
- `/healthz` is not logged.
