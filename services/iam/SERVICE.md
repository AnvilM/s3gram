---
service: iam
id: IAM
port: 8085
db: yes
covers: [services/iam/**]
---
# iam

## Purpose
Keeps the S3 access keys and decides who may call the S3 endpoint.
It verifies the SigV4 signature of a request, header-signed or presigned, and the coarse permission of the key, and verifies the master token of the management routes.
It answers statistics about its access keys and its decisions.
Only the `gateway` calls it, through `auth_request`.

## Boundaries
- Owns: access keys (id, encrypted secret, name, status, mode, scope), the root key, the master token check, the permission verdict.
- Owns the statistics of its own data, computed and served here; no other service reads them (BD-0017).
- Does not own: buckets or objects; the bucket names in a key's scope are not checked against the catalog of `s3`.
- Does not proxy or store request bodies: the verdict is made from the request head alone.
- Does not issue presigned URLs: clients build them with their own secret; `iam` only verifies them.
- Does not know chunks, blobs or Telegram.
- The master key and the master token come from this service's environment only.

## Interfaces
- Published through the gateway: the access key management routes in `internal/api/ctl.go`, for the `master` caller kind (see [../../docs/shared.md](../../docs/shared.md#authentication-and-identity-headers)).
- Published through the gateway: `GET /ctl/v1/auth/stats`, the current counts of keys by status, mode and bucket scope, for the `master` caller kind.
- Published through the gateway for the same caller kind: `GET /ctl/v1/auth/stats/series`, the history of the metric `decisions`.
- Every auth subrequest is counted with its caller kind, outcome and reason of refusal; the key id only for an existing key.
- Internal (`/internal/v1/auth/*`, never published): the auth subrequests of the gateway, in `internal/api/auth.go`; contract in [docs/sigv4.md](docs/sigv4.md#subrequest-contract).
- Bodies of the subrequest answers are empty; the management routes answer the shared JSON envelope.
- `GET /healthz` pings the database.
- Keys are managed on the main port of the gateway with the master token as a bearer token.
- Creating a key is the only moment its secret is shown; ids and secrets are generated here.
- Shared conventions: [../../docs/shared.md](../../docs/shared.md).

## Dependencies
- Calls: none.
- Called by: `gateway`, for every S3 request and every management request.

## Invariants
- IAM-1: access key secrets are stored encrypted, never hashed, and returned only when the key is created; SigV4 needs the secret itself.
- IAM-2: signatures and the master token are compared in constant time (the master token through digests of equal length).
- IAM-3: the permission verdict derives only from the signed method, path, query, host and `x-amz-copy-source`.
- IAM-4: a verdict is never cached; a disabled or deleted key fails on its next request.
- IAM-5: a request dated outside the allowed clock skew, or a presigned request outside its validity window, is refused.
- IAM-6: management routes require `X-Owner-Id: master`.
- IAM-7: the master token and the master key come only from the environment of this service.
- IAM-8: a presigned request is verified with the same key, clock and permission rules as a header-signed one.
- IAM-9: statistics never fail or delay a request ([../../docs/shared.md](../../docs/shared.md#statistics)).

## Failure behavior
- Missing or malformed credentials, unknown or disabled key, bad signature, clock skew, an expired or not yet valid presigned URL, a region or service other than the configured one -> `401` to the gateway, which answers the S3 client `403 SignatureDoesNotMatch`.
- Authenticated key that may not do the operation -> `403`, answered `403 AccessDenied`.
- Database unavailable or a stored secret that cannot be decrypted -> `500`; the gateway never lets the request through.
- Database unavailable -> `503` on `/healthz`; at start the service does not start.
- A root key id that already exists keeps its stored secret even when the configured secret differs.
- `CHANGE_ME` in a secret variable -> the service does not start.
- A master key that is not 32 bytes in standard base64 -> the service does not start.
- A management request without `X-Owner-Id` -> `401 unauthorized`; with another value -> `403 forbidden`.
- Database unavailable while statistics are read -> `500 internal`.

## Code map
- `cmd/iam/main.go`: wiring, migrations at startup, the root key, the `healthcheck` argument.
- `internal/config/config.go`: configuration and start-up validation.
- `internal/api/api.go`: routes and health.
- `internal/api/auth.go`: the auth subrequests and their status mapping.
- `internal/api/ctl.go`: the access key management routes and the master identity check.
- `internal/api/stats.go`, `internal/service/stats.go`, `internal/repo/stats.go`: the statistics of the access keys.
- `internal/service/auth_s3.go`: verification of a signed request and the verdict.
- `internal/service/auth_master.go`: the master token check.
- `internal/service/reason.go`: the typed reasons of a refusal.
- `internal/service/traffic.go`: the counters of decisions and their metric.
- `internal/service/keys.go`: key lifecycle, generated ids and secrets, the root key.
- `internal/sigv4/sigv4.go`: parsing, canonicalization and signing of SigV4.
- `internal/perm/perm.go`: classification of a request and the permission rule.
- `internal/secrets/secrets.go`: encryption of key secrets.
- `internal/repo/*.go`: queries, pool, migrations.
- `internal/migrations/0001_init.sql`: the schema.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- `docs/sigv4.md`: canonicalization rules, presigned requests, the subrequest contract, status mapping.
- `docs/permissions.md`: operation classification and key scope.
