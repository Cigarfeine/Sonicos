-- Sonicos reference schema (informational).
-- The application creates and upgrades these tables automatically at startup
-- (CREATE TABLE IF NOT EXISTS). This file documents the durable message queue
-- table for DBAs; it is not executed by the application.

CREATE TABLE IF NOT EXISTS sonicos_message_jobs (
    chat_jid     TEXT    NOT NULL,
    message_id   TEXT    NOT NULL,
    sender_jid   TEXT    NOT NULL,
    is_from_me   INTEGER NOT NULL DEFAULT 0,
    is_group     INTEGER NOT NULL DEFAULT 0,
    timestamp_ms BIGINT  NOT NULL,
    payload      BYTEA   NOT NULL,
    status       TEXT    NOT NULL DEFAULT 'pending',
    attempts     INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 5,
    last_error   TEXT,
    available_at BIGINT  NOT NULL,
    locked_at    BIGINT,
    created_at   BIGINT  NOT NULL,
    updated_at   BIGINT  NOT NULL,
    PRIMARY KEY (chat_jid, message_id)
);

CREATE INDEX IF NOT EXISTS idx_sonicos_message_jobs_dispatch
    ON sonicos_message_jobs (status, available_at);
CREATE INDEX IF NOT EXISTS idx_sonicos_message_jobs_locked
    ON sonicos_message_jobs (status, locked_at);