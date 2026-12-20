---
covers: [services/recovery/internal/restore/**]
---
# Restore

How a clean host gets its databases back from the pinned snapshot.

## Procedure
- Start `postgres` and `tgpool` on the new host; the other Go services stay stopped.
- Put the offline secrets into the env files: the master key, the bot tokens and the control chat id.
- Run `recovery restore` with a superuser URL of Postgres given at the invocation as `RECOVERY_RESTORE_ADMIN_URL`; invocations are in `README.md`.
- The command reads the pinned manifest and the files through `tgpool`, opens the manifest with the snapshot key and checks it.
- For every database of the manifest the target must exist and be empty.
- Each part is checked against its SHA-256 in the manifest, then every frame is verified and decrypted into a spool file in `RECOVERY_WORK_DIR`.
- `pg_restore --no-owner --role=<database>` loads each dump as one transaction, so a failed load leaves that database empty.
- Start all services afterwards; the intent cleaners and the outbox reconcile leftovers.

## Empty-database rule
- A database is empty when schema `public` holds no table.
- Every target is checked before anything is downloaded or loaded (RCV-8).
- The roles and databases are created by `services/postgres/init-databases.sh`, never by the restore.
- A manifest without a `recovery` database is refused, because the purge gate could not start from it.

## Purge gate after a restore
- The restore records the manifest's snapshot in the restored `recovery` database as `succeeded` with trigger `restore`.
- Its `started_at` and `finished_at` come from the manifest, so the gate starts from the restored snapshot.
- Blobs marked deleted after that instant stay in Telegram until a newer snapshot succeeds.
- Objects committed after the restored snapshot are not in the index; their chunks remain in Telegram as unreferenced ciphertext.

## Credentials
- The restore command reads only `RECOVERY_TGPOOL_URL`, `RECOVERY_MASTER_KEY`, the timeouts, `RECOVERY_WORK_DIR` and `RECOVERY_RESTORE_ADMIN_URL`.
- The admin URL reaches the child programs only through their environment and is never stored or logged (RCV-1, RCV-9).
