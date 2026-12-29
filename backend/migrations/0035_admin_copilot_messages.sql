CREATE TABLE IF NOT EXISTS admin_copilot_messages (
    id               UUID PRIMARY KEY,
    brand_id         UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    conversation_id  UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    user_id          UUID REFERENCES users(id) ON DELETE SET NULL,
    role             TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
    content          TEXT NOT NULL,
    proposed_action  JSONB,
    action_status    TEXT NOT NULL DEFAULT 'none' CHECK (action_status IN ('none', 'pending', 'applied', 'dismissed')),
    applied_ref_type TEXT NOT NULL DEFAULT '',
    applied_ref_id   UUID,
    model_id         TEXT NOT NULL DEFAULT '',
    tokens_in        INT NOT NULL DEFAULT 0,
    tokens_out       INT NOT NULL DEFAULT 0,
    cost_idr         BIGINT NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_admin_copilot_conv_time
    ON admin_copilot_messages (conversation_id, created_at ASC);
