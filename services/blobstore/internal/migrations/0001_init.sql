-- +goose Up
-- The one placement: the bots and chats that serve every blob.
-- registration is the value of the bot in the registry of tgpool when it was added.
CREATE TABLE placement_bots (
    role         text NOT NULL CHECK (role IN ('upload','copy')),
    bot_id       bigint NOT NULL,
    registration bigint NOT NULL,
    PRIMARY KEY (role, bot_id)
);

-- The role of a chat of the placement is its type in the registry of tgpool.
CREATE TABLE placement_chats (
    chat_id      bigint PRIMARY KEY,
    registration bigint NOT NULL
);

CREATE TABLE blobs (
    id             uuid PRIMARY KEY,
    state          text NOT NULL CHECK (state IN ('writing', 'stored', 'deleted')),
    plaintext_size bigint,
    md5            bytea,
    sha256         bytea,
    wrapped_key    bytea,
    -- availability is derived from the files of the chunks, the placement and the pool health for stored blobs.
    availability          text NOT NULL DEFAULT 'ok' CHECK (availability IN ('ok', 'unavailable', 'hidden')),
    availability_revision bigint NOT NULL DEFAULT 0,
    created_at     timestamptz NOT NULL DEFAULT now(),
    deleted_at     timestamptz
);
CREATE INDEX blobs_state_deleted_at_idx ON blobs (state, deleted_at);
CREATE INDEX blobs_created_at_idx ON blobs (created_at);
CREATE INDEX blobs_deleted_at_idx ON blobs (deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX blobs_not_ok_idx ON blobs (id) WHERE state = 'stored' AND availability <> 'ok';

-- A group is one stored file and its replicas: identical bytes.
CREATE TABLE file_groups (
    id            bigserial PRIMARY KEY,
    size          bigint NOT NULL,
    -- A pack is a stored file that the packer built of the chunks of small blobs.
    packed        boolean NOT NULL DEFAULT false,
    repair_due_at timestamptz,
    -- A group without chunks is purged when purge_retry_at is null or past; a failed purge postpones it.
    purge_attempts int NOT NULL DEFAULT 0,
    purge_retry_at timestamptz,
    -- Set when the files of the group change, until the availability of its blobs is derived again.
    availability_dirty boolean NOT NULL DEFAULT false,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX file_groups_repair_due_idx ON file_groups (repair_due_at) WHERE repair_due_at IS NOT NULL;
CREATE INDEX file_groups_dirty_idx ON file_groups (id) WHERE availability_dirty;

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

-- +goose Down
DROP TABLE event_outbox;
DROP TABLE availability_revision;
DROP TABLE chunks;
DROP TABLE stored_files;
DROP TABLE file_groups;
DROP TABLE blobs;
DROP TABLE placement_chats;
DROP TABLE placement_bots;
