-- +goose Up
-- Pool registry and message deletions.
CREATE TABLE bots (
    id            bigint PRIMARY KEY,
    label         text NOT NULL DEFAULT '',
    username      text NOT NULL DEFAULT '',
    token_sealed  bytea NOT NULL,
    health        text NOT NULL DEFAULT 'pending' CHECK (health IN ('pending', 'ok', 'dead')),
    health_reason text NOT NULL DEFAULT '',
    health_since  timestamptz NOT NULL DEFAULT now(),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    -- Differs for every registration of the same id.
    registration  bigint GENERATED ALWAYS AS IDENTITY
);

CREATE TABLE chats (
    id            bigint PRIMARY KEY,
    label         text NOT NULL DEFAULT '',
    type          text NOT NULL CHECK (type IN ('inbox', 'storage')),
    health        text NOT NULL DEFAULT 'pending' CHECK (health IN ('pending', 'ok', 'dead')),
    health_reason text NOT NULL DEFAULT '',
    health_since  timestamptz NOT NULL DEFAULT now(),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    registration  bigint GENERATED ALWAYS AS IDENTITY
);

-- The observed state of one (bot, chat) pair. The rows are exactly all pairs of the registered bots and chats.
CREATE TABLE links (
    bot_id        bigint NOT NULL REFERENCES bots (id) ON DELETE CASCADE,
    chat_id       bigint NOT NULL REFERENCES chats (id) ON DELETE CASCADE,
    health        text NOT NULL DEFAULT 'pending' CHECK (health IN ('pending', 'ok', 'dead')),
    health_reason text NOT NULL DEFAULT '',
    health_since  timestamptz NOT NULL DEFAULT now(),
    can_post      boolean NOT NULL DEFAULT false,
    can_delete    boolean NOT NULL DEFAULT false,
    checked_at    timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_id, chat_id)
);
CREATE INDEX links_chat_id_idx ON links (chat_id);

-- Messages whose deletion was accepted and that Telegram has not confirmed yet.
CREATE TABLE pending_deletes (
    id              bigserial PRIMARY KEY,
    bot_id          bigint NOT NULL,
    chat_id         bigint NOT NULL,
    message_id      bigint NOT NULL,
    state           text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'parked', 'failed')),
    attempts        int NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error      text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (chat_id, message_id)
);
CREATE INDEX pending_deletes_due_idx ON pending_deletes (next_attempt_at) WHERE state = 'pending';
CREATE INDEX pending_deletes_state_idx ON pending_deletes (state, id);

-- Blobs and stored files.
-- The one placement: the bots and chats that serve every blob.
-- registration is the value of the bot in the pool registry when it was added.
CREATE TABLE placement_bots (
    role         text NOT NULL CHECK (role IN ('upload','copy')),
    bot_id       bigint NOT NULL,
    registration bigint NOT NULL,
    PRIMARY KEY (role, bot_id)
);

-- The role of a chat of the placement is its type in the pool registry.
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
    availability   text NOT NULL DEFAULT 'ok' CHECK (availability IN ('ok', 'unavailable', 'hidden')),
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

-- Access keys.
-- secret_enc is nonce || AES-256-GCM ciphertext of the secret; SigV4 needs the secret itself, so it is never hashed.
CREATE TABLE access_keys (
    id          text PRIMARY KEY CHECK (length(id) = 20),
    name        text NOT NULL,
    secret_enc  bytea NOT NULL,
    status      text NOT NULL CHECK (status IN ('active', 'disabled')),
    mode        text NOT NULL CHECK (mode IN ('read-only', 'read-write')),
    all_buckets boolean NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- The buckets of a key whose all_buckets is false.
CREATE TABLE access_key_buckets (
    key_id text NOT NULL REFERENCES access_keys (id) ON DELETE CASCADE,
    bucket text NOT NULL,
    PRIMARY KEY (key_id, bucket)
);

-- Buckets and objects.
CREATE TABLE buckets (
    id         bigserial PRIMARY KEY,
    name       text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- key is bytea so that ordering is byte-wise and the successor of a prefix can be any byte string.
-- headers holds cache-control, content-disposition, content-encoding, content-language and expires.
-- metadata holds the user metadata (x-amz-meta-*) with lower-case names.
CREATE TABLE objects (
    id            bigserial PRIMARY KEY,
    bucket_id     bigint NOT NULL REFERENCES buckets (id),
    key           bytea NOT NULL,
    size          bigint NOT NULL,
    etag          text NOT NULL,
    content_type  text NOT NULL,
    headers       jsonb NOT NULL DEFAULT '{}',
    metadata      jsonb NOT NULL DEFAULT '{}',
    last_modified timestamptz NOT NULL,
    UNIQUE (bucket_id, key)
);

-- The manifest of an object: its blobs in order. An empty object has no entries.
CREATE TABLE manifest_entries (
    object_id bigint NOT NULL REFERENCES objects (id),
    position  integer NOT NULL,
    blob_id   uuid NOT NULL,
    size      bigint NOT NULL,
    PRIMARY KEY (object_id, position)
);
CREATE INDEX manifest_entries_blob_id_idx ON manifest_entries (blob_id);

-- One row per referenced blob; the row is removed in the transaction in which the count reaches zero.
CREATE TABLE blob_refs (
    blob_id   uuid PRIMARY KEY,
    ref_count integer NOT NULL CHECK (ref_count >= 0)
);

-- An unfinished multipart upload; it holds the attributes the completed object will get.
CREATE TABLE multipart_uploads (
    id           uuid PRIMARY KEY,
    bucket_id    bigint NOT NULL REFERENCES buckets (id),
    key          bytea NOT NULL,
    content_type text NOT NULL,
    headers      jsonb NOT NULL DEFAULT '{}',
    metadata     jsonb NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX multipart_uploads_bucket_key_created_idx ON multipart_uploads (bucket_id, key, created_at);
CREATE INDEX multipart_uploads_created_at_idx ON multipart_uploads (created_at);

-- One blob per uploaded part; the blob holds one reference in blob_refs while the part row exists.
CREATE TABLE multipart_parts (
    upload_id   uuid NOT NULL REFERENCES multipart_uploads (id),
    part_number integer NOT NULL CHECK (part_number BETWEEN 1 AND 10000),
    blob_id     uuid NOT NULL,
    size        bigint NOT NULL,
    md5         bytea NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (upload_id, part_number)
);

-- A trace of a blob that may be stored without being referenced yet.
CREATE TABLE upload_intents (
    blob_id    uuid PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX upload_intents_created_at_idx ON upload_intents (created_at);

-- +goose Down
DROP TABLE upload_intents;
DROP TABLE multipart_parts;
DROP TABLE multipart_uploads;
DROP TABLE blob_refs;
DROP TABLE manifest_entries;
DROP TABLE objects;
DROP TABLE buckets;
DROP TABLE access_key_buckets;
DROP TABLE access_keys;
DROP TABLE chunks;
DROP TABLE stored_files;
DROP TABLE file_groups;
DROP TABLE blobs;
DROP TABLE placement_chats;
DROP TABLE placement_bots;
DROP TABLE pending_deletes;
DROP TABLE links;
DROP TABLE chats;
DROP TABLE bots;
