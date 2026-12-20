---
covers: [services/recovery/internal/restore/**]
---
# Restore

How a clean host gets its databases and its pool registry back from the pinned snapshots of the control targets.

## Procedure
- Start `postgres` and `tgpool` on the new host; the other Go services stay stopped.
- Put the offline secrets into the env files: the master key, and at least one control bot token and its control chat into the bootstrap variables of `tgpool`, which seed its empty registry. Tokens of data bots are not needed: they are in the registry document of the snapshot.
- Run `recovery restore` with a superuser URL of Postgres given at the invocation as `RECOVERY_RESTORE_ADMIN_URL`; invocations are in `README.md`.
- The command asks `tgpool` for the pinned manifest of every control target, opens each with the snapshot key and discards the ones that cannot be read or do not open.

## Candidates
- A candidate is a manifest that opened. Candidates are sorted by `started_at`, newest first, then by chat id.
- Each candidate is tried in turn: every target database must be empty, then every database part and every registry part is downloaded from that manifest's own locations, checked against its SHA-256, verified and decrypted into a spool file in `RECOVERY_WORK_DIR`.
- A candidate is chosen only when everything downloaded; any failure before that drops it and the next one is tried (RCV-15).
- No candidate that downloads completely fails the command with nothing loaded.

## Loading
- The registry document is imported into `tgpool` first; the import is an upsert, resets health to `pending` and never revives a tombstone, and a probe round follows it.
- `pg_restore --no-owner --role=<database>` then loads each dump as one transaction, so a failed load leaves that database empty. The registry is not passed to `pg_restore`.
- Entities that died or appeared after the snapshot need no handling: dead ones are found by the first probe, new ones are registered again through the admin API.
- Start all services afterwards; the intent cleaners and the outbox reconcile leftovers.

## Empty-database rule
- A database is empty when schema `public` holds no table.
- Every target is checked before a candidate is downloaded or anything is loaded (RCV-8).
- The roles and databases are created by `services/postgres/init-databases.sh`, never by the restore.
- A manifest without a `recovery` database is refused, because the purge gate could not start from it.

## Purge gate after a restore
- The restore records the chosen manifest's snapshot in the restored `recovery` database as `succeeded` with trigger `restore`, with the location of the chosen manifest.
- Its `started_at` and `finished_at` come from the manifest, so the gate starts from the restored snapshot.
- Blobs marked deleted after that instant stay in Telegram until a newer snapshot succeeds.
- Objects committed after the restored snapshot are not in the index; their chunks remain in Telegram as unreferenced ciphertext.

## Credentials
- The restore command reads only `RECOVERY_TGPOOL_URL`, `RECOVERY_MASTER_KEY`, the timeouts, `RECOVERY_WORK_DIR` and `RECOVERY_RESTORE_ADMIN_URL`.
- The admin URL reaches the child programs only through their environment and is never stored or logged (RCV-1, RCV-9).
