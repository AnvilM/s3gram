---
covers: [services/s3/internal/service/multipart.go, services/s3/internal/api/multipart.go, services/s3/internal/repo/multipart.go, services/s3/internal/service/expiry.go]
---
# Multipart uploads

Invariants: OBJ-19, OBJ-11 in [../SERVICE.md](../SERVICE.md#invariants). Blob liveness in general: [write-path.md](write-path.md).

## Upload
- An upload is a catalog row that holds the bucket, the key and the attributes the completed object will get: content type, headers and user metadata.
- The upload id is a random UUID chosen by `s3`.
- An upload belongs to one bucket and one key; any other pair with the same id is `NoSuchUpload`.
- Uploads are listed by key, then by creation time; the delimiter rolls keys up the way [listing.md](listing.md#delimiter) does.

## Parts
- A part is written like a put: its own intent, its own blob, the same digest checks ([aws-chunked.md](aws-chunked.md#declared-digests)).
- A part passes the [admission](write-path.md#admission) of a put after its upload was found; its blob is labelled with the bucket of the upload.
- Part numbers are 1 to 10000; no minimum part size is enforced; an empty part is refused.
- A part row holds the blob id, the size and the MD5 of its plaintext; the part ETag is that MD5 in hex.
- A part blob holds one reference as long as its part row exists.
- Uploading a number that exists replaces the row in the commit transaction.
  - The new blob gains its reference and the replaced blob loses its own.
  - A replaced blob that reaches zero gets an outbox row in the same transaction.
- A part that fails a digest check is never committed; its intent stays for the cleaner.
- A part blob recorded as `erased` fails the commit; an erased blob of a stored part removes the part ([erasure](write-path.md#erasure)).

## Complete
- The listed parts must ascend strictly (`InvalidPartOrder`), exist and match the ETag they list (`InvalidPart`); at least one part is listed.
- An ETag in the request is compared without quotes and without case.
- No data is copied: the manifest lists the part blobs in the listed order.
- The total size above `S3_MAX_OBJECT_BYTES` is `EntityTooLarge`.
- Everything happens in one transaction, in this order.
  - The object row at the key is locked, then inserted or replaced.
  - The manifest of a replaced object is dropped; each of its blobs loses a reference, and one that reaches zero gets an outbox row.
  - The new manifest is inserted and each of its blobs gains a reference.
  - The part rows are deleted and each part blob loses the reference it held as a part.
  - The upload row is deleted.
- A listed part ends with the one reference of the manifest: it gained one and lost one, so its count never touches zero.
- A part that was not listed loses its only reference and gets an outbox row.
- A failure rolls the whole transaction back; the upload and its parts stay and the client may retry.

## ETag
- The object ETag is the hex MD5 of the binary part MD5s concatenated in manifest order, a dash and the number of parts.
- It is computed from the part rows, never from the data.
- `CopyObject` keeps this ETag; it does not recompute it.

## Abort and expiry
- Abort deletes the part rows and the upload row; each part blob loses its reference and one that reaches zero gets an outbox row.
- Abort answers `204`; an unknown upload id is `NoSuchUpload`.
- The expirer aborts the uploads older than `S3_MULTIPART_TTL` the same way, one transaction per upload.
- It sleeps until the oldest upload expires, and one TTL when there is none; no signal is needed, since a new upload always expires later.
- An expired upload that vanished meanwhile is skipped; one that fails is logged and retried with a backoff from 5 s to 1 h.
- A part that is uploaded while its upload is aborted fails with `NoSuchUpload`; its intent stays and the cleaner removes its blob.
