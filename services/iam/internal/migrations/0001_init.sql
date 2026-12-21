-- +goose Up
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

-- Counters of authentication decisions: one row per resolution, time bucket and combination of dimensions.
CREATE TABLE auth_stats (
    resolution text NOT NULL CHECK (resolution IN ('minute', 'hour', 'day')),
    ts         timestamptz NOT NULL,
    kind       text NOT NULL DEFAULT '',
    outcome    text NOT NULL DEFAULT '',
    reason     text NOT NULL DEFAULT '',
    key_id     text NOT NULL DEFAULT '',
    count      bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (resolution, ts, kind, outcome, reason, key_id)
);

-- +goose Down
DROP TABLE auth_stats;
DROP TABLE access_key_buckets;
DROP TABLE access_keys;
