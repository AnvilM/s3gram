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

-- +goose Down
DROP TABLE access_key_buckets;
DROP TABLE access_keys;
