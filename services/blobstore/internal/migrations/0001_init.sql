-- +goose Up
-- A namespace is a placement configuration: the default one and at most one per bucket.
CREATE TABLE namespaces (
    id         bigserial PRIMARY KEY,
    bucket     text UNIQUE,              -- NULL is the default namespace
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX namespaces_default_idx ON namespaces ((true)) WHERE bucket IS NULL;
INSERT INTO namespaces (bucket) VALUES (NULL);

-- registration is the value of the bot in the registry of tgpool when it was added.
CREATE TABLE namespace_bots (
    namespace_id bigint NOT NULL REFERENCES namespaces (id) ON DELETE CASCADE,
    role         text NOT NULL CHECK (role IN ('upload','copy')),
    bot_id       bigint NOT NULL,
    registration bigint NOT NULL,
    PRIMARY KEY (namespace_id, role, bot_id)
);

-- The role of a chat of a namespace is its type in the registry of tgpool.
CREATE TABLE namespace_chats (
    namespace_id bigint NOT NULL REFERENCES namespaces (id) ON DELETE CASCADE,
    chat_id      bigint NOT NULL,
    registration bigint NOT NULL,
    PRIMARY KEY (namespace_id, chat_id)
);

CREATE TABLE blobs (
    id             uuid PRIMARY KEY,
    state          text NOT NULL CHECK (state IN ('writing', 'stored', 'deleted')),
    bucket         text NOT NULL,
    plaintext_size bigint,
    md5            bytea,
    sha256         bytea,
    wrapped_key    bytea,
    -- availability is derived from the files of the chunks, the namespace of the bucket and the pool health for
    -- stored blobs; erased marks a blob deleted with its namespace until the deletion is acknowledged.
    availability          text NOT NULL DEFAULT 'ok' CHECK (availability IN ('ok', 'unavailable', 'hidden', 'erased')),
    availability_revision bigint NOT NULL DEFAULT 0,
    created_at     timestamptz NOT NULL DEFAULT now(),
    deleted_at     timestamptz
);
CREATE INDEX blobs_state_deleted_at_idx ON blobs (state, deleted_at);
CREATE INDEX blobs_created_at_idx ON blobs (created_at);
CREATE INDEX blobs_deleted_at_idx ON blobs (deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX blobs_not_ok_idx ON blobs (id)
    WHERE (state = 'stored' AND availability <> 'ok') OR (state = 'deleted' AND availability = 'erased');
CREATE INDEX blobs_bucket_idx ON blobs (bucket);

-- A group is one stored file and its replicas: identical bytes.
CREATE TABLE file_groups (
    id            bigserial PRIMARY KEY,
    bucket        text NOT NULL,
    size          bigint NOT NULL,
    -- A pack is a stored file that the packer built of the chunks of small blobs.
    packed        boolean NOT NULL DEFAULT false,
    repair_due_at timestamptz,
    -- A group without chunks is purged when purge_retry_at is null or past; a failed purge postpones it.
    purge_attempts int NOT NULL DEFAULT 0,
    purge_retry_at timestamptz,
    -- Set when the files of the group change, until the availability of its blobs is derived again.
    availability_dirty boolean NOT NULL DEFAULT false,
    -- When the group got its first copy besides the file it was created with.
    first_copy_at timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX file_groups_repair_due_idx ON file_groups (repair_due_at) WHERE repair_due_at IS NOT NULL;
CREATE INDEX file_groups_dirty_idx ON file_groups (id) WHERE availability_dirty;
CREATE INDEX file_groups_bucket_idx ON file_groups (bucket);

CREATE TABLE stored_files (
    id             bigserial PRIMARY KEY,
    group_id       bigint NOT NULL REFERENCES file_groups (id),
    bot_id         bigint NOT NULL,
    chat_id        bigint NOT NULL,
    message_id     bigint NOT NULL,
    file_id        text NOT NULL,
    file_unique_id text NOT NULL,
    state          text NOT NULL CHECK (state IN ('ok', 'bad')),
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX stored_files_group_id_idx ON stored_files (group_id);
CREATE INDEX stored_files_bot_id_idx ON stored_files (bot_id);
CREATE INDEX stored_files_chat_id_idx ON stored_files (chat_id);

-- A chunk is the byte range [group_offset, group_offset + stored_size) of every file of its group.
CREATE TABLE chunks (
    blob_id        uuid NOT NULL REFERENCES blobs (id),
    idx            integer NOT NULL,
    plaintext_size integer NOT NULL,
    stored_size    integer NOT NULL,
    group_id       bigint NOT NULL REFERENCES file_groups (id),
    group_offset   bigint NOT NULL,
    PRIMARY KEY (blob_id, idx)
);
CREATE INDEX chunks_group_id_idx ON chunks (group_id);

-- The single row counts the changes of availability.
CREATE TABLE availability_revision (
    single boolean PRIMARY KEY DEFAULT true CHECK (single),
    value  bigint NOT NULL
);
INSERT INTO availability_revision (value) VALUES (0);

-- Events that are committed and not yet in their stream.
CREATE TABLE event_outbox (
    id         bigserial PRIMARY KEY,
    stream     text NOT NULL,
    payload    jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Counters of traffic: one row per resolution, time bucket and combination of dimensions.
-- The le_ columns count durations in milliseconds; they are not cumulative.
CREATE TABLE blob_stats (
    resolution      text NOT NULL CHECK (resolution IN ('minute', 'hour', 'day')),
    ts              timestamptz NOT NULL,
    op              text NOT NULL DEFAULT '',
    outcome         text NOT NULL DEFAULT '',
    count           bigint NOT NULL DEFAULT 0,
    bytes           bigint NOT NULL DEFAULT 0,
    duration_ms_sum bigint NOT NULL DEFAULT 0,
    le_50           bigint NOT NULL DEFAULT 0,
    le_100          bigint NOT NULL DEFAULT 0,
    le_250          bigint NOT NULL DEFAULT 0,
    le_500          bigint NOT NULL DEFAULT 0,
    le_1000         bigint NOT NULL DEFAULT 0,
    le_2500         bigint NOT NULL DEFAULT 0,
    le_5000         bigint NOT NULL DEFAULT 0,
    le_10000        bigint NOT NULL DEFAULT 0,
    le_30000        bigint NOT NULL DEFAULT 0,
    le_inf          bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (resolution, ts, op, outcome)
);

CREATE TABLE blob_events_stats (
    resolution      text NOT NULL CHECK (resolution IN ('minute', 'hour', 'day')),
    ts              timestamptz NOT NULL,
    event           text NOT NULL DEFAULT '',
    count           bigint NOT NULL DEFAULT 0,
    duration_ms_sum bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (resolution, ts, event)
);

-- Hourly samples of gauges; the sample of a day is its latest one. A metric without a dimension has ''.
CREATE TABLE stats_snapshots (
    resolution text NOT NULL CHECK (resolution IN ('hour', 'day')),
    ts         timestamptz NOT NULL,
    metric     text NOT NULL,
    dimension  text NOT NULL DEFAULT '',
    value      bigint NOT NULL,
    PRIMARY KEY (resolution, ts, metric, dimension)
);

-- +goose Down
DROP TABLE stats_snapshots;
DROP TABLE blob_events_stats;
DROP TABLE blob_stats;
DROP TABLE event_outbox;
DROP TABLE availability_revision;
DROP TABLE chunks;
DROP TABLE stored_files;
DROP TABLE file_groups;
DROP TABLE blobs;
DROP TABLE namespace_chats;
DROP TABLE namespace_bots;
DROP TABLE namespaces;
