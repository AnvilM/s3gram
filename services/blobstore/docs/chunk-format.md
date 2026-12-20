---
covers: [services/blobstore/internal/sealed/**, services/blobstore/internal/keys/**, services/blobstore/internal/service/service.go]
---
# Chunk format

How a blob is cut, sealed and addressed.

## Chunks
- A blob is cut into chunks of `BLOBSTORE_CHUNK_SIZE` bytes of plaintext; the last chunk holds the rest.
- The chunk size is from 1 MiB to 19 MiB, default 16 MiB.
- A smaller chunk lowers the cost of a range read; a larger chunk means fewer Telegram messages and fewer rate-limit hits.
- The plaintext size of every chunk is recorded, so changing the setting never affects stored data (BD-0001).
- The chunk of a large blob is uploaded as one stored file of its own; the chunks of small blobs share a stored file ([packing](packing.md)).
- A stored file is below 20,000,000 bytes; start-up refuses a chunk size whose header and tags would not fit the limit (BD-0001).
- The file sent to Telegram has a random name and no caption, so nothing about the blob is visible there.

## File layout
- Header, 33 bytes: magic `TGS1` (4), version `1` (1), stream id (16), chunk index (4, big endian), nonce prefix (8, random).
- The stream id is the blob id.
- Body: frames, each holding up to 65,536 bytes of plaintext sealed with AES-256-GCM, so a frame is the plaintext plus a 16-byte tag.
- Every frame except the last holds exactly 65,536 bytes of plaintext; the last holds 1 to 65,536 bytes; there is no empty frame.
- Chunk file size is 33 + plaintext + 16 per frame.

## Nonce and additional data
- The nonce of a frame is the 8-byte nonce prefix followed by the 4-byte big-endian frame counter, counted from 0 in each chunk.
- The additional data of a frame is the 33 header bytes followed by one byte: `1` for the last frame of the chunk, `0` for the others.
- Whether a frame is the last one is known from the recorded plaintext size of the chunk, never from the stored bytes.
- A swapped chunk fails because the header names another blob or index; a truncated chunk fails because its last frame was not sealed as last (BD-0002).

## Offsets
- Frame `i` starts at stored offset `33 + i * (65536 + 16)` of the chunk file.
- A chunk inside a pack is addressed by adding its group offset to these offsets ([packing](packing.md#offsets)).
- A plaintext range maps to the frames that hold it; only those stored bytes are fetched, plus the header.
- When the range starts in frame 0 the header and frames come in one read; otherwise the header is a separate 33-byte read.
- A read verifies each frame before it writes the plaintext of that frame; the first frame is verified before the answer starts.
- A tag mismatch, a short read, a bad header or a length mismatch is corruption; no plaintext of a failed frame reaches the caller.

## Keys
- The master key is 32 bytes in standard base64, in `BLOBSTORE_MASTER_KEY`.
- The wrapping key is HKDF-SHA256 of the master key with no salt and the info string `tgs/blob-key-wrap`.
- The data key of a blob is 32 random bytes, made when the write starts.
- The data key is wrapped with AES-256-GCM, a random 12-byte nonce and the 16 blob id bytes as additional data; it is stored as nonce followed by ciphertext.
- Deleting a blob drops the wrapped key, so its chunks cannot be opened even if their messages survive.

## Hashes
- MD5 and SHA-256 of the plaintext are computed while the stream is read and returned with the size.
- The SHA-256 of every chunk file is recorded with the chunk.
