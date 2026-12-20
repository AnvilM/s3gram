-- +goose Up
-- One row per snapshot attempt. started_at is read from the database clock before the first dump begins;
-- the purge gate of blobstore compares deletion times with the started_at of the newest succeeded row.
CREATE TABLE snapshots (
    id                 uuid PRIMARY KEY,
    started_at         timestamptz NOT NULL,
    finished_at        timestamptz,
    status             text NOT NULL CHECK (status IN ('running', 'succeeded', 'failed')),
    trigger            text NOT NULL CHECK (trigger IN ('schedule', 'manual', 'shutdown', 'restore')),
    -- Names and schema versions of the dumped databases.
    databases          jsonb NOT NULL DEFAULT '[]',
    -- Locations and sizes of the uploaded parts of every control target, for retention.
    parts              jsonb NOT NULL DEFAULT '[]',
    -- One location per control target that holds a pinned manifest of the snapshot.
    manifest_locations jsonb NOT NULL DEFAULT '[]',
    error              text NOT NULL DEFAULT '',
    -- Set when retention removed the snapshot from Telegram.
    purged             boolean NOT NULL DEFAULT false
);

-- At most one snapshot runs at a time.
CREATE UNIQUE INDEX snapshots_one_running ON snapshots ((true)) WHERE status = 'running';
CREATE INDEX snapshots_succeeded_started ON snapshots (started_at DESC) WHERE status = 'succeeded';

-- +goose Down
DROP INDEX snapshots_succeeded_started;
DROP INDEX snapshots_one_running;
DROP TABLE snapshots;
