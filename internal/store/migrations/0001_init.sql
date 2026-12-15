-- The whole data model (plan §5.3). Live state is in memory; this is the
-- durable record: accounts, ratings, and every match as an append-only log.

-- +goose Up
CREATE EXTENSION IF NOT EXISTS citext;

CREATE TABLE accounts (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    handle      citext NOT NULL UNIQUE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    github_id   bigint UNIQUE,
    is_admin    boolean NOT NULL DEFAULT false,
    banned_at   timestamptz,
    deleted_at  timestamptz
);

CREATE TABLE ssh_keys (
    fingerprint   text PRIMARY KEY,
    account_id    uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    public_key    text NOT NULL,
    comment       text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_used_at  timestamptz
);
CREATE INDEX ssh_keys_account ON ssh_keys (account_id);

CREATE TABLE web_sessions (
    id_hash       bytea PRIMARY KEY,
    account_id    uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL,
    last_seen_at  timestamptz NOT NULL DEFAULT now(),
    user_agent    text NOT NULL DEFAULT ''
);
CREATE INDEX web_sessions_account ON web_sessions (account_id);

CREATE TABLE link_codes (
    code              text PRIMARY KEY,
    direction         text NOT NULL CHECK (direction IN ('web_to_ssh', 'ssh_to_web')),
    account_id        uuid REFERENCES accounts (id) ON DELETE CASCADE,
    web_session_hash  bytea,
    expires_at        timestamptz NOT NULL,
    consumed_at       timestamptz
);

CREATE TABLE ratings (
    account_id  uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    pool        text NOT NULL CHECK (pool IN ('classic', 'salvo')),
    rating      double precision NOT NULL,
    rd          double precision NOT NULL,
    vol         double precision NOT NULL,
    games       integer NOT NULL DEFAULT 0,
    wins        integer NOT NULL DEFAULT 0,
    losses      integer NOT NULL DEFAULT 0,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, pool)
);
CREATE INDEX ratings_leaderboard ON ratings (pool, rating DESC) WHERE rd < 110;

CREATE TABLE matches (
    id               text PRIMARY KEY,
    pool             text NOT NULL CHECK (pool IN ('classic', 'salvo')),
    time_control     text NOT NULL,
    rated            boolean NOT NULL,
    status           text NOT NULL CHECK (status IN ('live', 'finished')),
    created_at       timestamptz NOT NULL,
    started_at       timestamptz,
    ended_at         timestamptz,
    p1_account       uuid REFERENCES accounts (id) ON DELETE SET NULL,
    p2_account       uuid REFERENCES accounts (id) ON DELETE SET NULL,
    p1_label         text NOT NULL,
    p2_label         text NOT NULL,
    p1_client        text NOT NULL CHECK (p1_client IN ('ssh', 'web', 'bot')),
    p2_client        text NOT NULL CHECK (p2_client IN ('ssh', 'web', 'bot')),
    winner           smallint CHECK (winner IN (1, 2)),
    end_reason       text CHECK (end_reason IN ('sunk', 'resign', 'timeout', 'abandon', 'abort')),
    p1_commit        text,
    p2_commit        text,
    p1_rating_delta  integer,
    p2_rating_delta  integer
);
CREATE INDEX matches_live ON matches (status) WHERE status = 'live';
CREATE INDEX matches_p1 ON matches (p1_account, ended_at DESC);
CREATE INDEX matches_p2 ON matches (p2_account, ended_at DESC);

-- Includes hidden data (layouts, salts): never sent to a client raw.
CREATE TABLE match_events (
    match_id  text NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    seq       bigint NOT NULL,
    at        timestamptz NOT NULL,
    kind      text NOT NULL,
    payload   jsonb NOT NULL,
    PRIMARY KEY (match_id, seq)
);

CREATE TABLE rating_history (
    account_id  uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    pool        text NOT NULL,
    match_id    text NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    rating      double precision NOT NULL,
    rd          double precision NOT NULL,
    at          timestamptz NOT NULL,
    PRIMARY KEY (account_id, match_id)
);
CREATE INDEX rating_history_account ON rating_history (account_id, pool, at);

CREATE TABLE reports (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    reporter        uuid REFERENCES accounts (id) ON DELETE SET NULL,
    target_account  uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    reason          text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    resolved_at     timestamptz
);

-- +goose Down
DROP TABLE reports, rating_history, match_events, matches, ratings, link_codes, web_sessions, ssh_keys, accounts;
