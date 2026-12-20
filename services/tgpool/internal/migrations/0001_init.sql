-- +goose Up
CREATE TABLE bots (
    id            bigint PRIMARY KEY,
    label         text NOT NULL DEFAULT '',
    domain        text NOT NULL DEFAULT '',
    username      text NOT NULL DEFAULT '',
    token_sealed  bytea,
    admin_state   text NOT NULL DEFAULT 'active' CHECK (admin_state IN ('active', 'disabled', 'draining')),
    health        text NOT NULL DEFAULT 'pending' CHECK (health IN ('pending', 'ok', 'dead')),
    health_reason text NOT NULL DEFAULT '',
    health_since  timestamptz NOT NULL DEFAULT now(),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    deleted_at    timestamptz,
    CHECK ((deleted_at IS NULL) = (token_sealed IS NOT NULL))
);

CREATE TABLE chats (
    id            bigint PRIMARY KEY,
    label         text NOT NULL DEFAULT '',
    domain        text NOT NULL DEFAULT '',
    role          text NOT NULL CHECK (role ~ '^[a-z][a-z0-9_]{0,31}$'),
    admin_state   text NOT NULL DEFAULT 'active' CHECK (admin_state IN ('active', 'disabled', 'draining')),
    health        text NOT NULL DEFAULT 'pending' CHECK (health IN ('pending', 'ok', 'dead')),
    health_reason text NOT NULL DEFAULT '',
    health_since  timestamptz NOT NULL DEFAULT now(),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    deleted_at    timestamptz
);

CREATE TABLE links (
    bot_id        bigint NOT NULL REFERENCES bots (id),
    chat_id       bigint NOT NULL REFERENCES chats (id),
    duties        text[] NOT NULL CHECK (cardinality(duties) > 0 AND duties <@ ARRAY['ingest', 'replicate', 'control']),
    admin_state   text NOT NULL DEFAULT 'active' CHECK (admin_state IN ('active', 'disabled')),
    health        text NOT NULL DEFAULT 'pending' CHECK (health IN ('pending', 'ok', 'dead')),
    health_reason text NOT NULL DEFAULT '',
    health_since  timestamptz NOT NULL DEFAULT now(),
    can_post      boolean NOT NULL DEFAULT false,
    can_delete    boolean NOT NULL DEFAULT false,
    can_pin       boolean NOT NULL DEFAULT false,
    checked_at    timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_id, chat_id)
);
CREATE INDEX links_chat_id_idx ON links (chat_id);

-- +goose Down
DROP TABLE links;
DROP TABLE chats;
DROP TABLE bots;
