---
covers: [services/blobstore/internal/service/service.go, services/blobstore/internal/service/store.go, services/blobstore/internal/service/read.go, services/blobstore/internal/service/purge.go, services/blobstore/internal/service/scrub.go, services/blobstore/internal/repo/repo.go, services/blobstore/internal/repo/scrub.go]
---
# Blob lifecycle

How a blob and its stored files are created, replicated, checked and removed.

## States
- A blob row is `writing`, `stored` or `deleted`.
- `writing` lasts from the claim of the id until the last chunk is recorded; a blob in this state is never readable.
- `stored` is set together with the size, the MD5 and the SHA-256; only a `stored` blob is readable.
- `deleted` records the time and drops the wrapped key in the same transaction (BLB-4); the row stays as a tombstone.
- A write that fails marks its blob `deleted`; the id is spent and is not reused (BLB-6).
- A blob left `writing` by a stopped service is removed by deleting its id.
- Chunks recorded for a blob that was deleted are removed by the purge like those of any deleted blob.

## Write
- The data key is random; its wrapped form is stored with the blob row before the first byte is uploaded.
- Large blobs are cut into chunks; each chunk is sealed and uploaded as a stored file of its own, then recorded.
- Recording a chunk is one transaction: the file group, its stored files and the chunk row.
- A chunk whose recording fails has its uploaded files deleted through `tgpool`, best effort.
- The blob is marked `stored` after its last chunk is recorded.
- A write slot is held while chunk buffers are in use, so `BLOBSTORE_MAX_CONCURRENT_WRITES` bounds the memory of writes.
- A stream that ends inside the first `BLOBSTORE_PACK_MAX_BLOB_BYTES` bytes takes the path of [packing](packing.md).

## Replicas
- Every stored file has `BLOBSTORE_REPLICAS` copies; the default is 1.
- A stored file and its copies form a file group; every copy is a `stored_files` row.
- The first upload must succeed. Each further upload asks `tgpool` to avoid the (bot, chat) pairs already used.
- A failed extra upload is logged and the group keeps fewer files; the scrub adds the copy.
- All copies are uploaded from the same bytes (BLB-9); a copy whose stored size differs from the bytes sent is deleted and counts as a failed upload.
- Raising `BLOBSTORE_REPLICAS` makes the scrub add the missing copies to existing groups.

## Read
- Only the `ok` files of a group are candidates; the start rotates between reads, so copies share the load.
- A file that is missing, has the wrong length or fails verification is marked `bad`, and the next file is tried.
- A failed call to `tgpool` moves to the next file and marks nothing: it says nothing about the file.
- The first frame of a chunk is verified before the answer starts, so a bad file is replaced before a byte is delivered.
- After the first byte of a chunk was delivered another copy cannot take over: the file is marked `bad` and the connection aborts.
- Every copy of a chunk missing or failing verification is `502 data_corrupted`; every copy unreachable is `503 upstream_unavailable`.
- A `bad` file is not read again; the scrub deletes it.

## Purge
- The purge runs every `BLOBSTORE_PURGE_INTERVAL`, handles up to `BLOBSTORE_PURGE_BATCH` blobs per round and asks `recovery` when the last successful snapshot started.
- Only the chunks of blobs deleted before that instant are removed (BLB-8) (BD-0005); with no known snapshot nothing is removed.
- A file group is deleted, with all its stored files, only when no chunk refers to it (BLB-11).
- A group shared by packed blobs therefore lives until the chunk of its last blob is purged.
- A file that `tgpool` fails to delete is logged and its rows are removed anyway.
- A round cut short is finished by the next one, which finds every group without chunks.

## Scrub
- The scrub is off when `BLOBSTORE_SCRUB_BYTES_PER_SECOND` is 0; otherwise it reads at most that many bytes per second.
- One pass visits every group that holds a chunk of a blob that is not deleted, in id order.
- A pass starts `BLOBSTORE_SCRUB_PASS_INTERVAL` after the previous one started, or at once when the last pass took longer.
- The cursor and the start time of the pass are in `scrub_state`, so a restart continues the pass.
- For each `ok` file the scrub streams the whole stored file through `tgpool` and hashes every chunk range against `ciphertext_sha256`, without buffering the file (BLB-10).
- A file that is missing, has the wrong length or holds a chunk that does not match is marked `bad`.
- A check cut short by a failure of `tgpool` marks nothing; the group is retried after a minute and the cursor stays.
- A group with at least one `ok` file and fewer than `BLOBSTORE_REPLICAS` of them is repaired: a verified file is streamed to `tgpool` with the used pairs excluded, hashed again while it is sent (BLB-9), and recorded.
- A copy that does not match its source is deleted and the repair fails; the next pass tries again.
- After the repair the `bad` files are deleted through `tgpool`, best effort, and their rows removed.
- A group with no `ok` file is logged as data loss at error level once per pass and left as it is.
- The scrub holds no key and sees only ciphertext.
