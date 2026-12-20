---
covers: [services/recovery/internal/service/**, services/recovery/internal/manifest/**, services/recovery/internal/sealed/**]
---
# Snapshot format

What a snapshot is, how it is sealed and how long it is kept.

## What a snapshot is
- A logical dump of every database of `RECOVERY_DUMP_DATABASES`: `s3`, `blobstore`, `iam` and `recovery` by default.
- Each dump is `pg_dump -Fc --no-owner --no-privileges`, taken with the read-only dump role.
- The schema version of each database is the highest `version_id` of `goose_db_version`, read with the same role just before its dump.
- A snapshot is not taken at one instant: databases are dumped one after another, `s3` before `blobstore` (RCV-2).
- A blob is written before it is referenced, so a `blobstore` dump taken later contains every blob that an earlier `s3` dump references.

## Parts
- A dump is cut into parts of at most `RECOVERY_PART_PLAINTEXT_BYTES` plaintext bytes, 19 MiB at most.
- Each part is a chunk file in the format of [the blobstore chunk format](../../blobstore/docs/chunk-format.md), with its own copy of the code in `internal/sealed`.
- The key is derived from the master key with HKDF-SHA256, no salt, info `tgs/snapshot`.
- The stream id of a dump is a random UUID per database; the part index is the chunk index of the header.
- A part is a stored file of the control chat, below 20,000,000 bytes (RCV-12).
- Parts are sent in dump order, then the manifest.

## Manifest
- A JSON document: format version, snapshot id, `started_at`, creation time, and for each database in dump order its name, schema version, stream id and ordered parts.
- A part entry holds the index, the location given by `tgpool`, the stored size, the plaintext size and the SHA-256 of the stored bytes.
- The manifest holds no bot token and no secret (RCV-5).
- It is sealed as a single part: the stream id is the snapshot id, the chunk index is 0.
- It is sent last and then pinned; `getChat` of the control chat returns the pinned message, which is how a restore finds it (RCV-3, RCV-4).
- `started_at` is taken from the clock of the recovery database before the first dump begins (RCV-6); it is the value of the purge gate.

## Rows
- A snapshot row records the databases with their schema versions, the part locations and the manifest location.
- At most one row is `running`; at start every `running` row becomes `failed`.
- Triggers are `schedule`, `manual`, `shutdown` and `restore`.

## Schedule
- The next scheduled run is the `started_at` of the newest succeeded snapshot plus `RECOVERY_SNAPSHOT_INTERVAL`, or immediately when none succeeded.
- This interval is the recovery point objective.
- One snapshot runs at a time.

## Retention
- After a snapshot succeeded, succeeded snapshots beyond `RECOVERY_KEEP_SNAPSHOTS` are removed, oldest first, and the newest is never touched (RCV-7).
- Removal unpins and deletes the manifest first, then deletes the parts, so a pinned manifest never refers to deleted parts.
- A removed snapshot is marked `purged`; a removal that failed is tried again at the next snapshot.

## Failed snapshots
- A failed snapshot deletes its already uploaded files best effort; a file that stays is ciphertext without a pinned manifest.
- The error text of a failed row never holds a secret (RCV-9).
