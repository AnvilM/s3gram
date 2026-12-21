---
covers: [services/blobstore/internal/service/packer.go, services/blobstore/internal/service/service.go]
---
# Packing of small blobs

A stored file costs one Telegram message; packing gives many small blobs one message.

## Which blobs are packed
- A blob of at most `BLOBSTORE_PACK_MAX_BLOB_BYTES` bytes of plaintext; `0` turns packing off.
- The setting is at most the chunk size, so a small blob has exactly one chunk, with index 0.
- A write reads that many bytes plus one before it decides.
- A stream that ends inside the buffer is small: its chunk is sealed as usual with the data key of the blob and handed to the packer.
- Any other stream continues on the normal path with the buffered bytes in front of the rest.
- An empty stream is never small; it is refused.

## Pack layout
- A pack is sealed chunk files of different blobs of one bucket, one after another, with no padding, separator or extra header (BLB-25).
- Each chunk keeps its own header, frames and tags, so nothing in a pack is shared between blobs (BLB-12).
- A pack is below the stored file limit (BLB-1); the first file of a pack always fits.
- A pack of one chunk file is byte-identical to that chunk file; a chunk of a large blob is a group with offset 0.

## Group commit
- One packer goroutine owns a queue of sealed chunk files.
- While no upload is in flight a queued file is uploaded at once; there is no delay when the packer is idle.
- While an upload is in flight new files accumulate; the next pack takes the bucket of the oldest queued file and the oldest files of that bucket that fit under the limit.
- A pack that meets a send limit waits; before it is sent again, cancelled writes leave it, queued files of its bucket that fit join it, and its offsets are rebuilt.
- Packing helps parallel uploads only: sequential uploads never meet in one pack.
- The upload goes through the same path as any stored file, copies included ([blob lifecycle](blob-lifecycle.md#copies)).
- One transaction then records the group, its stored files and every chunk with its `group_offset`.
- Every write in a batch waits for that transaction and receives its result, then marks its blob `stored`.
- A blob that was deleted meanwhile gets no chunk row and its write fails `409`; a pack without any remaining chunk is not recorded and its file is deleted.
- A failed upload or recording is the result of every write in the batch; files uploaded but not recorded are deleted through `tgpool`, or left to the purge when `tgpool` does not accept the deletion.
- A write cancelled before its file is taken leaves the queue; one cancelled after that has its blob abandoned and its chunk purged like any deleted blob's.
- The packer stops after the HTTP server; writes still waiting when it stops fail.
- A small blob gives its write slot back before it waits for the packer, because it holds no chunk buffer.

## Offsets
- A chunk occupies the bytes `[group_offset, group_offset + stored_size)` of every file of its group.
- A read adds `group_offset` to the stored offsets of the frames it needs ([chunk format](chunk-format.md#offsets)).
- The header of the chunk is read at `group_offset`.
- Copies of a pack are byte-identical, so the offsets hold in every copy.

## Removal
- A pack is deleted when no chunk refers to its group (BLB-11).
- The chunks of the blobs in one pack are purged separately, each when its own blob is purged.
- Until a blob is purged its bytes stay in the pack; the dropped wrapped key makes them unreadable.
