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
    duties        text[] NOT NULL CHECK (cardinality(duties) > 0 AND duties <@ ARRAY['ingest', 'replicate']),
    admin_state   text NOT NULL DEFAULT 'active' CHECK (admin_state IN ('active', 'disabled')),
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

-- Events that are committed with their change and not yet in their Redis stream. Rows are removed once sent.
CREATE TABLE event_outbox (
    id         bigserial PRIMARY KEY,
    stream     text NOT NULL,
    payload    jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE event_outbox;
DROP TABLE pending_deletes;
DROP TABLE links;
DROP TABLE chats;
DROP TABLE bots;
