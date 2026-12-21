-- +goose Up
CREATE TABLE bots (
    id            bigint PRIMARY KEY,
    label         text NOT NULL DEFAULT '',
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
    type          text NOT NULL CHECK (type IN ('storage', 'forward')),
    admin_state   text NOT NULL DEFAULT 'active' CHECK (admin_state IN ('active', 'disabled', 'draining')),
    health        text NOT NULL DEFAULT 'pending' CHECK (health IN ('pending', 'ok', 'dead')),
    health_reason text NOT NULL DEFAULT '',
    health_since  timestamptz NOT NULL DEFAULT now(),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    deleted_at    timestamptz
);

-- The bots attached to a chat. A storage chat uploads through them; a forward chat receives copies through them.
CREATE TABLE chat_bots (
    chat_id    bigint NOT NULL REFERENCES chats (id),
    bot_id     bigint NOT NULL REFERENCES bots (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (chat_id, bot_id)
);
CREATE INDEX chat_bots_bot_id_idx ON chat_bots (bot_id);

-- The storage chats whose files a forward chat holds copies of.
CREATE TABLE chat_sources (
    chat_id        bigint NOT NULL REFERENCES chats (id),
    source_chat_id bigint NOT NULL REFERENCES chats (id),
    PRIMARY KEY (chat_id, source_chat_id),
    CHECK (chat_id <> source_chat_id)
);
CREATE INDEX chat_sources_source_chat_id_idx ON chat_sources (source_chat_id);

-- The observed state of one (bot, chat) pair. The rows are exactly the pairs that chat_bots and chat_sources imply.
CREATE TABLE links (
    bot_id        bigint NOT NULL REFERENCES bots (id),
    chat_id       bigint NOT NULL REFERENCES chats (id),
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
DROP TABLE chat_sources;
DROP TABLE chat_bots;
DROP TABLE chats;
DROP TABLE bots;
