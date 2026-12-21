-- +goose Up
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

-- Events that are committed with their change and not yet in their Redis stream. Rows are removed once sent.
CREATE TABLE event_outbox (
    id         bigserial PRIMARY KEY,
    stream     text NOT NULL,
    payload    jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Counters of traffic: one row per resolution, time bucket and combination of dimensions.
-- The le_ columns count durations in milliseconds; they are not cumulative.
CREATE TABLE tg_stats (
    resolution      text NOT NULL CHECK (resolution IN ('minute', 'hour', 'day')),
    ts              timestamptz NOT NULL,
    bot_id          bigint NOT NULL DEFAULT 0,
    chat_id         bigint NOT NULL DEFAULT 0,
    op              text NOT NULL DEFAULT '',
    outcome         text NOT NULL DEFAULT '',
    calls           bigint NOT NULL DEFAULT 0,
    bytes           bigint NOT NULL DEFAULT 0,
    retry_after_sum bigint NOT NULL DEFAULT 0,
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
    PRIMARY KEY (resolution, ts, bot_id, chat_id, op, outcome)
);

CREATE TABLE tg_local_stats (
    resolution text NOT NULL CHECK (resolution IN ('minute', 'hour', 'day')),
    ts         timestamptz NOT NULL,
    event      text NOT NULL DEFAULT '',
    count      bigint NOT NULL DEFAULT 0,
    bytes      bigint NOT NULL DEFAULT 0,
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
DROP TABLE tg_local_stats;
DROP TABLE tg_stats;
DROP TABLE event_outbox;
DROP TABLE pending_deletes;
DROP TABLE links;
DROP TABLE chats;
DROP TABLE bots;
