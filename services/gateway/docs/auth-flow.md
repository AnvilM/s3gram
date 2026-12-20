---
covers: [services/gateway/default.conf.template, services/gateway/snippets/**]
---
# Authentication flow

How a protected request is authenticated and how identity reaches a service. Invariants: GWY-1, GWY-4, GWY-6 in [../SERVICE.md](../SERVICE.md#invariants). Caller kinds and the header: [../../../docs/shared.md](../../../docs/shared.md#authentication-and-identity-headers).

## Steps of a protected request
1. The route's `location` names an `auth_request`: an internal `/_auth_*` location, one per caller kind.
2. nginx sends a body-less subrequest to `iam`. It carries the client's `Authorization` and the common proxy headers (`X-Request-Id`, `X-Real-IP`). A kind that needs more of the original request adds it to its `/_auth_*` location: the S3 kind also sends the method, the raw URI, the original `Content-Length` and the signed headers, because SigV4 signs them.
3. `2xx` lets the request through. `401` and `403` are answered by the gateway: with its JSON errors on the main server, with S3 XML on the S3 server. Any other status, a timeout or a connection error is `500`; the request is never passed on (GWY-6).
4. `auth_request_set` copies the identity of the subrequest answer into an nginx variable, when the kind's identity is not a constant.
5. The `hdr_*.conf` snippet writes the identity into `X-Owner-Id` of the proxied request; the anonymous snippet sets it to the empty string, which removes what the client sent.

## Master subrequest
- `/_auth_master` is called by the admin routes of the main server; it proxies to the master check of `iam`.
- `iam` compares the bearer token of `Authorization` with its configured master token; `200` or `401`.
- The location after it uses `hdr_master.conf`, so `iam` sees `X-Owner-Id: master`.
- The service behind the route trusts only `X-Owner-Id`, never the token.

## S3 subrequest
- `/_auth_s3` is called by the only location of the S3 server; it proxies to the S3 check of `iam`.
- It adds `X-Original-Method`, `X-Original-URI` and `X-Original-Content-Length`; `Host` is the original one with its port (`$proxy_host_header`).
- The client's `Authorization` and signed headers pass through by default.
- The verdict contract and the signature rules are in [../../iam/docs/sigv4.md](../../iam/docs/sigv4.md#subrequest-contract).
- `200` carries `X-Account-Id`; `auth_request_set` copies it into `$s3_account`.
- `hdr_s3.conf` writes `X-Owner-Id: account:<access key id>` into the proxied request.
- `401` from `iam` is `403 SignatureDoesNotMatch`, `403` is `403 AccessDenied`, a failure of `iam` is `500 InternalError` ([routing-rules.md](routing-rules.md#s3-server)).

## Rules that keep the flow safe
- A snippet and the variable it uses go together: a snippet that reads a variable needs the matching `auth_request_set` in the same `location`. A missing one sends an empty `X-Owner-Id`, and the service answers `401` for it (shared rule: a missing identity header is `401`).
- A new route never reuses the header set of another kind: the snippet is chosen by the kind of the `auth_request` in the same `location`.
- Anonymous locations include `hdr_anon.conf` and have no `auth_request`.
- The `/_auth_*` locations set `client_max_body_size 0`: nginx checks the original `Content-Length` again in the subrequest's location, and the server-wide `1m` would turn every large upload into `413` inside the subrequest, which the gateway then reports as `500`.
- Verdicts are never cached in nginx; a revoked key fails on its next request.

## Adding a route
1. Pick the caller kind and copy a neighbouring `location` of the same kind: `auth_request`, `auth_request_set`, `proxy_common.conf`, the matching `hdr_*.conf`, `proxy_pass`. For a new kind, add its `/_auth_*` location and its `hdr_<kind>.conf`, and record the kind in `docs/shared.md`.
2. Decide the body limit and whether the body is streamed ([routing-rules.md](routing-rules.md#body-limits-and-streaming)).
3. Check the matching order against the neighbouring locations ([routing-rules.md](routing-rules.md#matching-order)).
4. Add `limit_except` when the gateway should refuse other methods itself.
