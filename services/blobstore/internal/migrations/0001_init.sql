-- +goose Up
CREATE TABLE blobs (
    id             uuid PRIMARY KEY,
    state          text NOT NULL CHECK (state IN ('writing', 'stored', 'deleted')),
    plaintext_size bigint,
    md5            bytea,
    sha256         bytea,
    wrapped_key    bytea,
    created_at     timestamptz NOT NULL DEFAULT now(),
    deleted_at     timestamptz
);
CREATE INDEX blobs_state_deleted_at_idx ON blobs (state, deleted_at);

-- A group is one stored file and its replicas: identical bytes.
CREATE TABLE file_groups (
    id            bigserial PRIMARY KEY,
    size          bigint NOT NULL,
    repair_due_at timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX file_groups_repair_due_idx ON file_groups (repair_due_at) WHERE repair_due_at IS NOT NULL;

CREATE TABLE stored_files (
    id             bigserial PRIMARY KEY,
    group_id       bigint NOT NULL REFERENCES file_groups (id),
    bot_id         bigint NOT NULL,
    chat_id        bigint NOT NULL,
    message_id     bigint NOT NULL,
    file_id        text NOT NULL,
    file_unique_id text NOT NULL,
    pool           text NOT NULL,
    state          text NOT NULL CHECK (state IN ('ok', 'bad')),
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX stored_files_group_id_idx ON stored_files (group_id);
CREATE INDEX stored_files_bot_id_idx ON stored_files (bot_id);
CREATE INDEX stored_files_chat_id_idx ON stored_files (chat_id);

-- A chunk is the byte range [group_offset, group_offset + stored_size) of every file of its group.
CREATE TABLE chunks (
    blob_id           uuid NOT NULL REFERENCES blobs (id),
    idx               integer NOT NULL,
    plaintext_size    integer NOT NULL,
    stored_size       integer NOT NULL,
    ciphertext_sha256 bytea NOT NULL,
    group_id          bigint NOT NULL REFERENCES file_groups (id),
    group_offset      bigint NOT NULL,
    PRIMARY KEY (blob_id, idx)
);
CREATE INDEX chunks_group_id_idx ON chunks (group_id);

-- The scrub walks the file groups by id; this single row is where it stands.
CREATE TABLE scrub_state (
    id              boolean PRIMARY KEY DEFAULT true CHECK (id),
    last_group_id   bigint NOT NULL DEFAULT 0,
    pass_started_at timestamptz
);
INSERT INTO scrub_state (id) VALUES (true);

-- +goose Down
DROP TABLE scrub_state;
DROP TABLE chunks;
DROP TABLE stored_files;
DROP TABLE file_groups;
DROP TABLE blobs;
