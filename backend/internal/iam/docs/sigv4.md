---
covers: [backend/internal/iam/sigv4/**, backend/internal/iam/service/auth_s3.go, backend/internal/iam/api/auth.go]
---
# SigV4 verification

How `iam` verifies a signed S3 request, header-signed or presigned. Invariants: IAM-2, IAM-4, IAM-5, IAM-8 in [../MODULE.md](../MODULE.md#invariants).
The gateway side of the subrequest is in [../../../../gateway/docs/auth-flow.md](../../../../gateway/docs/auth-flow.md).

## Subrequest contract
- The gateway sends a body-less `GET /internal/v1/auth/s3` for every request of the S3 server of the gateway.
- The client's `Authorization` (absent for a presigned request) and all original signed headers arrive unchanged.
- `X-Original-Method` is the original method.
- `X-Original-URI` is the raw request URI with its query, as the client sent it.
- `X-Original-Content-Length` is the original `Content-Length`; it is the value of a signed `content-length` header.
- `Host` is the original `Host` including a port, because clients sign it with the port.
- The answer has no body.

## Status mapping
- `200` with `X-Account-Id: <access key id>`: the signature is valid and the key may do the operation.
- `401`: the caller could not be authenticated.
  - Missing or malformed credentials, or a scheme other than `AWS4-HMAC-SHA256`.
  - A region other than `S3_REGION`, or a service other than `s3`.
  - A scope date that is not the day of the request date.
  - A request date outside `S3_MAX_CLOCK_SKEW`.
  - A presigned request that is not yet valid or has expired.
  - A presigned request with a missing or malformed `X-Amz-*` parameter, or `X-Amz-Expires` outside 1 to 604800.
  - `host` or, for a header-signed request, the date header missing from the signed headers.
  - An unknown or disabled key, or a signature that does not match.
  - An `x-amz-copy-source` that is sent but not signed.
- `403`: authenticated, but the permission rule refuses the operation, or the request target cannot be read ([permissions.md](permissions.md#decision)).
- `500`: any internal failure, including a database error.

## Canonical request
- Method as sent.
- Canonical URI: the path is percent-decoded, then encoded once with the AWS rules.
  - Unreserved characters and `/` are kept, everything else is `%XX` in upper case.
  - An empty path is `/`; segments are never normalized.
- Canonical query: the pairs are decoded, re-encoded with the same rules and sorted by key, then by value.
- Canonical headers: the signed headers in the order the client listed them, each `name:value`.
  - Values are trimmed and runs of inner whitespace collapse to one space; repeated headers are joined with a comma.
  - `host` is the `Host` of the subrequest; `content-length` is `X-Original-Content-Length`.
  - A signed header that is absent from the request is `401`.
- Payload hash: the literal value of `x-amz-content-sha256`, whether a hex hash, `UNSIGNED-PAYLOAD` or a `STREAMING-...` marker; it is never recomputed.
- Chunk signatures of streaming payloads are not verified; only the seed signature in `Authorization` is.

## Signature
- The request time is `X-Amz-Date`, or `Date` when it is absent.
- The string to sign is the algorithm, the request time, the credential scope and the hex SHA-256 of the canonical request.
- The signing key is the HMAC chain over the scope date, the region, `s3` and `aws4_request`, starting from `AWS4` plus the secret.
- The secret is decrypted for the request only and never reaches a log or an error text ([../../../../docs/shared.md](../../../../docs/shared.md#secrets)).
- The received and the computed signatures are compared with `subtle.ConstantTimeCompare`.

## Presigned requests
- A request with `X-Amz-Signature` in the query and no `Authorization` header is verified as presigned; a request with an `Authorization` header is always header-signed.
- The signature parameters are `X-Amz-Algorithm`, `X-Amz-Credential`, `X-Amz-Date`, `X-Amz-Expires`, `X-Amz-SignedHeaders` and `X-Amz-Signature`; the algorithm is `AWS4-HMAC-SHA256`.
- `X-Amz-Expires` is a whole number of seconds from 1 to 604800.
- The canonical query is built as for a header-signed request but leaves out `X-Amz-Signature`; the other `X-Amz-*` parameters are signed.
- The payload hash is the literal `UNSIGNED-PAYLOAD`; `x-amz-content-sha256` is not read.
- The request time is `X-Amz-Date`; the scope date, the region and the service are checked as for a header-signed request.
- The request is valid from `X-Amz-Date` minus `S3_MAX_CLOCK_SKEW` until `X-Amz-Date` plus `X-Amz-Expires`.
- `host` must be among the signed headers.
- The key, the signature comparison and the permission rule are the same as for a header-signed request ([permissions.md](permissions.md#decision)).
- The gateway needs no change: it forwards the original URI with its query to the same subrequest.

## Order of checks
- The scheme, scope and signed headers are checked before the database is read.
- The clock skew, or for a presigned request the validity window, is checked before the key is read.
- The key is read on every request; nothing about a key or a verdict is cached between requests.
- The permission rule runs only after the signature was verified.
