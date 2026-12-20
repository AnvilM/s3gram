---
service: recovery
id: RCV
port: 8086
db: yes
covers: [services/recovery/**]
---
# recovery

## Purpose
Takes recovery snapshots of the service databases and of the `tgpool` registry, keeps them sealed in every control chat of Telegram, and restores them on a clean host.
It tells `blobstore` when the last successful snapshot started, which is the purge gate.
Admin routes are used by the owner through the gateway.

## Boundaries
- Owns: the snapshot procedure, the snapshot format, the history of snapshots, retention of snapshots in Telegram, the `restore` command, the handling of the registry document in a snapshot and in a restore.
- Does not own: the content of the dumped databases; it reads them through a read-only role and never writes to them.
- Does not know Telegram: parts and manifests are handed to and read from `tgpool` through its control routes, one control target at a time.
- Does not know the content of the registry document: `tgpool` exports and imports it, recovery only seals, stores and unseals it (BD-0011).
- Does not decide when a blob may be deleted; it only reports the start of the last successful snapshot, `blobstore` applies the gate.
- Has no secret of its own beyond the master key and the dump password; bot tokens stay in `tgpool`, and the registry document holds them only sealed by `tgpool`.
- The only service image that is not distroless: it runs `pg_dump` and `pg_restore`, which need the PostgreSQL client programs.

## Interfaces
- Published through the gateway: the admin routes under `/admin/v1/recovery` (master caller kind, see [../../docs/shared.md](../../docs/shared.md#authentication-and-identity-headers)), routes in `internal/api/snapshots.go`.
- Internal (`/internal/v1/*`): the start time of the last successful snapshot, called by `blobstore`.
- `GET /healthz`: pings the database only; `tgpool` and the dump role are not probed.
- Command `recovery restore`: no HTTP server and no migrations; see [docs/restore.md](docs/restore.md).
- Shared conventions: [../../docs/shared.md](../../docs/shared.md).

## Dependencies
- Calls: `tgpool`, to list the control targets, put parts into a control chat, pin and unpin manifests, list the pinned manifests, read and delete files, and export and import the registry document.
- Calls: Postgres, through the dump role `recovery_dump` (`pg_read_all_data`, created by `services/postgres/init-databases.sh`).
- Called by: `blobstore`, for the purge gate; the owner, for the admin routes.
- `RECOVERY_MASTER_KEY` has the same value as `BLOBSTORE_MASTER_KEY` and `IAM_MASTER_KEY`; the snapshot key is derived from it.
- Snapshot parts and the manifest are below `TGPOOL_MAX_FILE_BYTES`, because `tgpool` refuses a larger file.

## Invariants
- RCV-1: dumps use a read-only role; the restore credentials are never stored or logged.
- RCV-2: databases are dumped one after another with `s3` before `blobstore`.
- RCV-3: a snapshot is `succeeded` only after at least one manifest was uploaded and pinned.
- RCV-4: the manifest of a target is sent last.
- RCV-5: the manifest and snapshot parts hold no bot tokens and no secrets; everything sent to Telegram is sealed.
- RCV-6: `started_at` is read from the database clock before the first dump begins.
- RCV-7: retention never touches the newest succeeded snapshot and never fails a snapshot.
- RCV-8: restore loads only into empty databases.
- RCV-9: the master key and the dump password never reach a log or error text.
- RCV-10: the additional data of a frame covers the header and the last-frame flag, so a part cannot be swapped into another dump and a truncated part is detected.
- RCV-11: a frame is verified before any of its plaintext is handed out.
- RCV-12: a snapshot part stays below the 20,000,000 bytes a bot can download (BD-0001).
- RCV-13: the manifest of a control target refers only to parts stored in that target's chat.
- RCV-14: the registry document is exported after every database was dumped (BD-0011).
- RCV-15: a restore uses the newest manifest that downloads completely and falls back to older or other candidates before loading anything.

## Failure behavior
- A dump, the registry export or a seal fails, or no control target is left -> the snapshot is `failed` with an error text free of secrets, spooled files are removed, uploaded parts are deleted best effort; the next attempt follows after a delay of at most five minutes.
- An upload or the pin fails in one control target -> that target is dropped for the rest of the snapshot and its files are deleted best effort; the snapshot continues with the other targets.
- No control target exists -> the snapshot fails; the overview of the pool in `tgpool` lists the warning.
- `tgpool` unavailable -> snapshots fail; `blobstore` keeps the last known start time, so physical deletion pauses and storage in Telegram only grows.
- Retention fails -> logged and retried at the next snapshot; the snapshot that triggered it stays `succeeded`.
- A control target that died -> unpin and delete of its files succeed silently in `tgpool`, so retention is not held back by it.
- A snapshot is running when another is requested -> `409 conflict` for a manual one, the scheduled one is skipped.
- The service stops during a snapshot -> the row stays `running` until the next start, which marks it `failed` and removes its spool directory.
- Stop signal -> the HTTP server stops, then one `shutdown` snapshot runs, bounded by `RECOVERY_SHUTDOWN_SNAPSHOT_TIMEOUT`; the compose `stop_grace_period` is longer.
- No successful snapshot yet -> `404 not_found` on the internal route; `blobstore` deletes nothing.
- Restore into a database that has tables -> the command fails before anything is downloaded or loaded.
- A target without a pinned manifest, a manifest that does not open, or a part that is missing or does not verify -> that candidate is dropped and the next one is tried; no candidate that downloads completely -> the command fails before the registry is imported and before any database is loaded.
- A failure after the registry was imported -> the command ends with the error; a database whose load failed stays empty.
- Database unavailable at start -> the service does not start; while it runs, `/healthz` answers `503` when the database fails.
- `CHANGE_ME` in a secret variable, a part size outside 1 MiB..19 MiB or a relative work directory -> the service does not start.

## Code map
- `cmd/recovery/main.go`: wiring, migrations at startup, the `healthcheck` and `restore` arguments, the snapshot at shutdown.
- `internal/config/config.go`: configuration and start-up validation for the service and for the restore command.
- `internal/api/api.go`, `internal/api/snapshots.go`: routes, the master check, JSON shapes.
- `internal/service/snapshot.go`: the snapshot procedure, the registry export, upload to every target, one manifest per target, cleanup of a failed snapshot and of a dropped target.
- `internal/service/manual.go`: manual snapshots, listing and status.
- `internal/service/scheduler.go`: next run time, the scheduler loop, the snapshot at shutdown.
- `internal/service/retention.go`: removal of snapshots beyond the kept count, in every target.
- `internal/service/service.go`: settings, start-up cleanup, background tracking.
- `internal/dump/dump.go`: `pg_dump` as a subprocess and the schema version.
- `internal/manifest/manifest.go`: the manifest document with its databases and registry stream, sealing and opening it.
- `internal/sealed/sealed.go`: the chunk file format; depends on the standard library only.
- `internal/unseal/unseal.go`: opening whole sealed files held in memory.
- `internal/keys/keys.go`: derivation of the snapshot key.
- `internal/restore/restore.go`: the candidate loop, the restore of one candidate, the registry import and the record of the restored snapshot.
- `internal/restore/fetch.go`: reading the pinned manifests and the parts through `tgpool`, with verification.
- `internal/restore/admin.go`, `internal/restore/pgrestore.go`: the superuser connection and `pg_restore`.
- `internal/repo/repo.go`, `internal/repo/db.go`: queries, pool, migrations.
- `internal/migrations/0001_init.sql`: the schema.
- `internal/clients/tgpool/client.go`: client of `tgpool`: control targets, control files, pins, registry export and import, retries, error mapping.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- `docs/snapshot-format.md`: control targets, parts, per-target manifests, the registry stream, sealing, retention.
- `docs/restore.md`: restore procedure, candidates, the empty-database rule, the purge gate after a restore.
