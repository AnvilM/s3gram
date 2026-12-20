---
service: recovery
id: RCV
port: 8086
db: yes
covers: [services/recovery/**]
---
# recovery

## Purpose
Takes recovery snapshots of the service databases, keeps them sealed in the control chat of Telegram, and restores them on a clean host.
It tells `blobstore` when the last successful snapshot started, which is the purge gate.
Admin routes are used by the owner through the gateway.

## Boundaries
- Owns: the snapshot procedure, the snapshot format, the history of snapshots, retention of snapshots in Telegram, the `restore` command.
- Does not own: the content of the dumped databases; it reads them through a read-only role and never writes to them.
- Does not know Telegram: parts and manifests are handed to and read from `tgpool` through its control routes.
- Does not decide when a blob may be deleted; it only reports the start of the last successful snapshot, `blobstore` applies the gate.
- Has no secret of its own beyond the master key and the dump password; bot tokens stay in `tgpool`.
- The only service image that is not distroless: it runs `pg_dump` and `pg_restore`, which need the PostgreSQL client programs.

## Interfaces
- Published through the gateway: the admin routes under `/admin/v1/recovery` (master caller kind, see [../../docs/shared.md](../../docs/shared.md#authentication-and-identity-headers)), routes in `internal/api/snapshots.go`.
- Internal (`/internal/v1/*`): the start time of the last successful snapshot, called by `blobstore`.
- `GET /healthz`: pings the database only; `tgpool` and the dump role are not probed.
- Command `recovery restore`: no HTTP server and no migrations; see [docs/restore.md](docs/restore.md).
- Shared conventions: [../../docs/shared.md](../../docs/shared.md).

## Dependencies
- Calls: `tgpool`, to put parts into the control chat, pin the manifest, read the pinned manifest and files, and delete files.
- Calls: Postgres, through the dump role `recovery_dump` (`pg_read_all_data`, created by `services/postgres/init-databases.sh`).
- Called by: `blobstore`, for the purge gate; the owner, for the admin routes.
- `RECOVERY_MASTER_KEY` has the same value as `BLOBSTORE_MASTER_KEY` and `IAM_MASTER_KEY`; the snapshot key is derived from it.
- Snapshot parts and the manifest are below `TGPOOL_MAX_FILE_BYTES`, because `tgpool` refuses a larger file.

## Invariants
- RCV-1: dumps use a read-only role; the restore credentials are never stored or logged.
- RCV-2: databases are dumped one after another with `s3` before `blobstore`.
- RCV-3: a snapshot is `succeeded` only after its manifest was uploaded and pinned.
- RCV-4: the manifest is sent last.
- RCV-5: the manifest and snapshot parts hold no bot tokens and no secrets; everything sent to Telegram is sealed.
- RCV-6: `started_at` is read from the database clock before the first dump begins.
- RCV-7: retention never touches the newest succeeded snapshot and never fails a snapshot.
- RCV-8: restore loads only into empty databases.
- RCV-9: the master key and the dump password never reach a log or error text.
- RCV-10: the additional data of a frame covers the header and the last-frame flag, so a part cannot be swapped into another dump and a truncated part is detected.
- RCV-11: a frame is verified before any of its plaintext is handed out.
- RCV-12: a snapshot part stays below the 20,000,000 bytes a bot can download (BD-0001).

## Failure behavior
- A dump, a seal, an upload or the pin fails -> the snapshot is `failed` with an error text free of secrets, spooled files are removed, uploaded parts are deleted best effort; the next attempt follows after a delay of at most five minutes.
- `tgpool` unavailable -> snapshots fail; `blobstore` keeps the last known start time, so physical deletion pauses and storage in Telegram only grows.
- Retention fails -> logged and retried at the next snapshot; the snapshot that triggered it stays `succeeded`.
- A snapshot is running when another is requested -> `409 conflict` for a manual one, the scheduled one is skipped.
- The service stops during a snapshot -> the row stays `running` until the next start, which marks it `failed` and removes its spool directory.
- Stop signal -> the HTTP server stops, then one `shutdown` snapshot runs, bounded by `RECOVERY_SHUTDOWN_SNAPSHOT_TIMEOUT`; the compose `stop_grace_period` is longer.
- No successful snapshot yet -> `404 not_found` on the internal route; `blobstore` deletes nothing.
- Restore into a database that has tables, a missing or foreign pinned manifest, a hash or tag mismatch -> the command fails before any database is loaded or with that database left empty.
- Database unavailable at start -> the service does not start; while it runs, `/healthz` answers `503` when the database fails.
- `CHANGE_ME` in a secret variable, a part size outside 1 MiB..19 MiB or a relative work directory -> the service does not start.

## Code map
- `cmd/recovery/main.go`: wiring, migrations at startup, the `healthcheck` and `restore` arguments, the snapshot at shutdown.
- `internal/config/config.go`: configuration and start-up validation for the service and for the restore command.
- `internal/api/api.go`, `internal/api/snapshots.go`: routes, the master check, JSON shapes.
- `internal/service/snapshot.go`: the snapshot procedure, upload, manifest, cleanup of a failed snapshot.
- `internal/service/manual.go`: manual snapshots, listing and status.
- `internal/service/scheduler.go`: next run time, the scheduler loop, the snapshot at shutdown.
- `internal/service/retention.go`: removal of snapshots beyond the kept count.
- `internal/service/service.go`: settings, start-up cleanup, background tracking.
- `internal/dump/dump.go`: `pg_dump` as a subprocess and the schema version.
- `internal/manifest/manifest.go`: the manifest document, sealing and opening it.
- `internal/sealed/sealed.go`: the chunk file format; depends on the standard library only.
- `internal/unseal/unseal.go`: opening whole sealed files held in memory.
- `internal/keys/keys.go`: derivation of the snapshot key.
- `internal/restore/restore.go`: the restore procedure and the record of the restored snapshot.
- `internal/restore/fetch.go`: reading the pinned manifest and the parts through `tgpool`, with verification.
- `internal/restore/admin.go`, `internal/restore/pgrestore.go`: the superuser connection and `pg_restore`.
- `internal/repo/repo.go`, `internal/repo/db.go`: queries, pool, migrations.
- `internal/migrations/0001_init.sql`: the schema.
- `internal/clients/tgpool/client.go`: client of `tgpool`, retries, error mapping.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- `docs/snapshot-format.md`: parts, manifest fields, sealing, retention.
- `docs/restore.md`: restore procedure, the empty-database rule, the purge gate after a restore.
