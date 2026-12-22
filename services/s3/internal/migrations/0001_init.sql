-- +goose Up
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

-- The availability of a blob as blobstore published it, at its revision. A blob without a row is ok.
-- An erased blob has no row once nothing references it; a row stays while only an upload intent does.
CREATE TABLE blob_states (
    blob_id  uuid PRIMARY KEY,
    state    text NOT NULL CHECK (state IN ('ok', 'unavailable', 'hidden', 'erased')),
    revision bigint NOT NULL
);
CREATE INDEX blob_states_not_ok_idx ON blob_states (blob_id) WHERE state <> 'ok';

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

-- A trace of a blob that may exist in blobstore without being referenced yet.
CREATE TABLE upload_intents (
    blob_id    uuid PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX upload_intents_created_at_idx ON upload_intents (created_at);

-- Cleanup that must follow a committed change; payload of blob.delete is {"blob_id": "<uuid>"}.
CREATE TABLE outbox (
    id              bigserial PRIMARY KEY,
    kind            text NOT NULL CHECK (kind IN ('blob.delete')),
    payload         jsonb NOT NULL,
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX outbox_next_attempt_at_idx ON outbox (next_attempt_at);

-- +goose Down
DROP TABLE outbox;
DROP TABLE upload_intents;
DROP TABLE multipart_parts;
DROP TABLE multipart_uploads;
DROP TABLE blob_states;
DROP TABLE blob_refs;
DROP TABLE manifest_entries;
DROP TABLE objects;
DROP TABLE buckets;
