-- 0004_chat_reactions_previews.sql
-- Persistent message reactions (two-way from dashboard, phone/web, and clients)
-- and cached last message snapshot per live GOWA chat for fast 1-line previews.

CREATE TABLE IF NOT EXISTS chat_message_reactions (
    device_id      TEXT NOT NULL,
    chat_jid       TEXT NOT NULL,
    message_id     TEXT NOT NULL,
    sender_jid     TEXT NOT NULL,
    sender_name    TEXT NOT NULL DEFAULT '',
    is_from_me     BOOLEAN NOT NULL DEFAULT FALSE,
    emoji          TEXT NOT NULL,
    target_preview TEXT NOT NULL DEFAULT '',
    reacted_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (device_id, message_id, sender_jid)
);

CREATE INDEX IF NOT EXISTS idx_chat_msg_reactions_chat_time
    ON chat_message_reactions (device_id, chat_jid, reacted_at DESC);

CREATE INDEX IF NOT EXISTS idx_chat_msg_reactions_msg
    ON chat_message_reactions (device_id, message_id);

CREATE TABLE IF NOT EXISTS chat_last_messages (
    device_id    TEXT NOT NULL,
    chat_jid     TEXT NOT NULL,
    message_id   TEXT NOT NULL DEFAULT '',
    sender_name  TEXT NOT NULL DEFAULT '',
    is_from_me   BOOLEAN NOT NULL DEFAULT FALSE,
    media_type   TEXT NOT NULL DEFAULT '',
    filename     TEXT NOT NULL DEFAULT '',
    content      TEXT NOT NULL DEFAULT '',
    message_time TIMESTAMPTZ NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (device_id, chat_jid)
);
