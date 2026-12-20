---
covers: [services/s3/internal/api/awschunked.go, services/s3/internal/api/checksums.go, services/s3/internal/api/put.go]
---
# aws-chunked bodies and integrity

## Decoder
- The body is decoded when `x-amz-content-sha256` is `STREAMING-UNSIGNED-PAYLOAD-TRAILER`, `STREAMING-AWS4-HMAC-SHA256-PAYLOAD` or `STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER`.
- The framing is `<hex size>[;chunk-signature=...]` CRLF data CRLF, ended by a chunk of size 0, optional trailer lines and an empty line.
- Chunk signatures are not verified.
- A framing line is bounded to 4 KiB and the trailer to a few lines; data is streamed and never buffered.
- `x-amz-decoded-content-length` is the plaintext size; a body that decodes to another size is `IncompleteBody`.
- The `aws-chunked` token is removed from the stored `Content-Encoding`.
- The ECDSA variants of the streaming payload are `NotImplemented`.

## Declared digests
- `Content-MD5` is compared with the MD5 that `blobstore` computed.
- A hex `x-amz-content-sha256` is compared with the SHA-256 that `blobstore` computed; `UNSIGNED-PAYLOAD` and the streaming markers declare nothing.
- `x-amz-checksum-sha256` is compared the same way.
- `x-amz-checksum-crc32`, `-crc32c`, `-crc64nvme` and `-sha1` are hashed in `s3` while the body flows, and only when declared.
- A checksum may come in a header or in the trailer announced by `x-amz-trailer`.
- A mismatch is `BadDigest`, or `XAmzContentSHA256Mismatch` for the payload hash; a malformed declared value is `InvalidDigest`.

## When the check runs
- The check runs after the upload and before the commit.
- A failed check leaves the upload intent, so the intent cleaner deletes the blob.
- An empty body stores no blob; its digests are those of the empty string.
