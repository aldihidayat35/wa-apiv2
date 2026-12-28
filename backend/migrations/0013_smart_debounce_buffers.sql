CREATE TABLE IF NOT EXISTS ai_debounce_buffers (
    id                 UUID PRIMARY KEY,
    buffer_key         TEXT NOT NULL,
    device_id          TEXT NOT NULL,
    conversation_id    UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    chat_jid           TEXT NOT NULL,
    gateway_message_id TEXT NOT NULL DEFAULT '',
    body               TEXT NOT NULL,
    received_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    status             TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processing', 'processed', 'failed')),
    batch_id           UUID,
    attempts           INT NOT NULL DEFAULT 0,
    last_error         TEXT NOT NULL DEFAULT '',
    processed_at       TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_ai_debounce_dev_msg
    ON ai_debounce_buffers (device_id, gateway_message_id)
    WHERE gateway_message_id <> '';

CREATE INDEX IF NOT EXISTS idx_ai_debounce_key_status_time
    ON ai_debounce_buffers (buffer_key, status, received_at ASC, id ASC);

CREATE INDEX IF NOT EXISTS idx_ai_debounce_pending_recovery
    ON ai_debounce_buffers (status, received_at ASC)
    WHERE status IN ('pending', 'processing');
