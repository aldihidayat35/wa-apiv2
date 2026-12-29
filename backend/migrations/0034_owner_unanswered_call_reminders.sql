CREATE TABLE IF NOT EXISTS owner_call_reminders (
    id                        UUID PRIMARY KEY,
    source_type               TEXT NOT NULL CHECK (source_type IN ('dp_verification','revision_approval','ai_escalation','ai_hold_alert')),
    source_id                 UUID,
    brand_id                  UUID REFERENCES brands(id) ON DELETE SET NULL,
    conversation_id           UUID REFERENCES conversations(id) ON DELETE SET NULL,
    owner_phone               TEXT NOT NULL,
    device_id                 TEXT NOT NULL DEFAULT '',
    notify_gateway_message_id TEXT NOT NULL DEFAULT '',
    summary                   TEXT NOT NULL DEFAULT '',
    sent_at                   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    due_at                    TIMESTAMPTZ NOT NULL,
    status                    TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','calling','called','answered','cancelled','failed')),
    call_id                   TEXT NOT NULL DEFAULT '',
    called_at                 TIMESTAMPTZ,
    answered_at               TIMESTAMPTZ,
    last_error                TEXT NOT NULL DEFAULT '',
    created_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_owner_call_reminders_source
    ON owner_call_reminders (source_type, source_id)
    WHERE source_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_owner_call_reminders_due
    ON owner_call_reminders (due_at ASC)
    WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS idx_owner_call_reminders_notify_msg
    ON owner_call_reminders (notify_gateway_message_id)
    WHERE notify_gateway_message_id <> '';
