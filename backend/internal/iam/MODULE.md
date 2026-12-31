---
module: iam
id: IAM
covers: [backend/internal/iam/**]
---
# iam

## Purpose
Keeps the S3 access keys and decides who may call the S3 endpoint.
It verifies the SigV4 signature of a request, header-signed or presigned, and the coarse permission of the key, and verifies the master token of the management routes.
The `gateway` asks it about every request, through `auth_request`.

## Boundaries
- Owns: access keys (id, encrypted secret, name, status, mode, scope), the root key, the master token check, the permission verdict.
- Does not own: buckets or objects; the bucket names in a key's scope are not checked against the catalog of `s3`.
- Does not proxy or store request bodies: the verdict is made from the request head alone.
- Does not issue presigned URLs: clients build them with their own secret; `iam` only verifies them.
- Does not know chunks, blobs or Telegram.

## Interfaces
- Management routes: the access key routes under `/ctl/v1/iam/access-keys`, in `api/ctl.go`, for the `master` caller kind (see [../../../docs/shared.md](../../../docs/shared.md#authentication-and-identity-headers)).
- Internal (`/internal/v1/auth/*`, never published): the auth subrequests of the gateway, in `api/auth.go`; contract in [docs/sigv4.md](docs/sigv4.md#subrequest-contract).
- Bodies of the subrequest answers are empty; the management routes answer the shared JSON envelope.
- Keys are managed on the main port of the gateway with the master token as a bearer token.
- Creating a key is the only moment its secret is shown; ids and secrets are generated here.
- For `app`: `EnsureRootKey` at start.
- Shared conventions: [../../../docs/shared.md](../../../docs/shared.md).

## Dependencies
- Calls: none.
- Called by: `gateway`, for every S3 request and every management request; `app` (wiring).

## Invariants
- IAM-1: access key secrets are stored encrypted, never hashed, and returned only when the key is created; SigV4 needs the secret itself.
- IAM-2: signatures and the master token are compared in constant time (the master token through digests of equal length).
- IAM-3: the permission verdict derives only from the signed method, path, query, host and `x-amz-copy-source`.
- IAM-4: a verdict is never cached; a disabled or deleted key fails on its next request.
- IAM-5: a request dated outside the allowed clock skew, or a presigned request outside its validity window, is refused.
- IAM-6: management routes require `X-Owner-Id: master`.
- IAM-7: the master token and the master key come only from the environment.
- IAM-8: a presigned request is verified with the same key, clock and permission rules as a header-signed one.

## Failure behavior
- Missing or malformed credentials, unknown or disabled key, bad signature, clock skew, an expired or not yet valid presigned URL, a region or service other than the configured one -> `401` to the gateway, which answers the S3 client `403 SignatureDoesNotMatch`.
- Authenticated key that may not do the operation -> `403`, answered `403 AccessDenied`.
- Database unavailable or a stored secret that cannot be decrypted -> `500`; the gateway never lets the request through.
- A root key id that already exists keeps its stored secret even when the configured secret differs.
- A management request without `X-Owner-Id` -> `401 unauthorized`; with another value -> `403 forbidden`.

## Code map
- `api/api.go`: registration of the routes.
- `api/auth.go`: the auth subrequests and their status mapping.
- `api/ctl.go`: the access key management routes and the master identity check.
- `service/auth_s3.go`: verification of a signed request and the verdict.
- `service/auth_master.go`: the master token check.
- `service/reason.go`: the typed reasons of a refusal.
- `service/keys.go`: key lifecycle, generated ids and secrets, the root key.
- `sigv4/sigv4.go`: parsing, canonicalization and signing of SigV4.
- `perm/perm.go`: classification of a request and the permission rule.
- `secrets/secrets.go`: encryption of key secrets.
- `repo/repo.go`: queries.

## Topics
- `docs/sigv4.md`: canonicalization rules, presigned requests, the subrequest contract, status mapping.
- `docs/permissions.md`: operation classification and key scope.
