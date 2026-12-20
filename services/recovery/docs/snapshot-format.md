---
covers: [services/recovery/internal/service/**, services/recovery/internal/manifest/**, services/recovery/internal/sealed/**]
---
# Snapshot format

What a snapshot is, where it is stored, how it is sealed and how long it is kept.

## What a snapshot is
- A logical dump of every database of `RECOVERY_DUMP_DATABASES`: `s3`, `blobstore`, `iam` and `recovery` by default.
- Each dump is `pg_dump -Fc --no-owner --no-privileges`, taken with the read-only dump role.
- The schema version of each database is the highest `version_id` of `goose_db_version`, read with the same role just before its dump.
- A snapshot is not taken at one instant: databases are dumped one after another, `s3` before `blobstore` (RCV-2).
- A blob is written before it is referenced, so a `blobstore` dump taken later contains every blob that an earlier `s3` dump references.
- The snapshot also holds the registry document of `tgpool`, exported after every database was dumped (RCV-14). It is not a database dump: a restore needs a running `tgpool` and empty databases (BD-0011).

## Control targets
- A control target is a control chat together with the bot that acts in it; `tgpool` lists them.
- A snapshot is stored independently in every control target: its own copy of every part and its own manifest, pinned in its own chat.
- The dump bytes are sealed once and the same sealed part is uploaded to each target in turn.
- A target whose upload or pin fails is dropped for the rest of the snapshot and its files are deleted best effort.
- A snapshot with no target left fails; one with at least one pinned manifest succeeds (RCV-3).

## Registry stream
- The registry document is JSON with a format version, bots (tombstones included, tokens only as sealed bytes), chats and links; its shape is the Go type in `services/tgpool/internal/registry/export.go`.
- It is sealed and cut into parts like a dump, under the stream name `registry`; its schema version is the format version of the document.
- The name `registry` is reserved: a configured database cannot have it.

## Parts
- A dump is cut into parts of at most `RECOVERY_PART_PLAINTEXT_BYTES` plaintext bytes, 19 MiB at most.
- Each part is a chunk file in the format of [the blobstore chunk format](../../blobstore/docs/chunk-format.md), with its own copy of the code in `internal/sealed`.
- The key is derived from the master key with HKDF-SHA256, no salt, info `tgs/snapshot`.
- The stream id of a dump is a random UUID per database; the part index is the chunk index of the header.
- A part is a stored file of a control chat, below 20,000,000 bytes (RCV-12).
- Parts are sent in dump order, then the registry parts, then the manifest of each target.

## Manifest
- A JSON document: format version, snapshot id, `started_at`, creation time, for each database in dump order its name, schema version, stream id and ordered parts, and the same entry for the registry stream.
- A part entry holds the index, the location given by `tgpool`, the stored size, the plaintext size and the SHA-256 of the stored bytes.
- Each target has its own manifest. Every location in it is in the chat of that target (RCV-13), so a manifest is usable when only its own chat survives.
- The manifest holds no bot token and no secret (RCV-5).
- It is sealed as a single part: the stream id is the snapshot id, the chunk index is 0.
- It is sent last and then pinned; `getChat` of a control chat returns the pinned message, which is how a restore finds it (RCV-3, RCV-4).
- The manifests of one snapshot have the same snapshot id and `started_at`; a restore chooses among them (RCV-15).
- `started_at` is taken from the clock of the recovery database before the first dump begins (RCV-6); it is the value of the purge gate.

## Rows
- A snapshot row records the databases with their schema versions, the part locations of every target and the manifest locations, one per target that holds a pinned manifest.
- At most one row is `running`; at start every `running` row becomes `failed`.
- Triggers are `schedule`, `manual`, `shutdown` and `restore`.

## Schedule
- The next scheduled run is the `started_at` of the newest succeeded snapshot plus `RECOVERY_SNAPSHOT_INTERVAL`, or immediately when none succeeded.
- This interval is the recovery point objective.
- One snapshot runs at a time.

## Retention
- After a snapshot succeeded, succeeded snapshots beyond `RECOVERY_KEEP_SNAPSHOTS` are removed, oldest first, and the newest is never touched (RCV-7).
- Removal unpins and deletes the manifest of every target first, then deletes all recorded parts, so a pinned manifest never refers to deleted parts.
- Unpin and delete are best effort in `tgpool`, so a target that died does not hold retention back.
- A removed snapshot is marked `purged`; a removal that failed is tried again at the next snapshot.

## Failed snapshots
- A failed snapshot deletes its already uploaded files in every target best effort; a file that stays is ciphertext without a pinned manifest.
- The error text of a failed row never holds a secret (RCV-9).
