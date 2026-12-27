-- 0001_identity_customers.sql
-- Identitas, sesi, RBAC, keahlian worker, afiliasi, pelanggan, inbox & audit

CREATE TABLE IF NOT EXISTS users (
    id            UUID PRIMARY KEY,
    email         TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    full_name     TEXT NOT NULL,
    phone         TEXT NOT NULL DEFAULT '',
    role          TEXT NOT NULL CHECK (role IN ('owner', 'worker', 'affiliate')),
    is_active     BOOLEAN NOT NULL DEFAULT TRUE,
    avatar_seed   TEXT NOT NULL DEFAULT 'default',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS sessions (
    id          UUID PRIMARY KEY,
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash  TEXT NOT NULL UNIQUE,
    user_agent  TEXT NOT NULL DEFAULT '',
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_sessions_user_active ON sessions(user_id) WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS password_reset_tokens (
    id         UUID PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS worker_skills (
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    skill_code  TEXT NOT NULL,
    approved_by UUID REFERENCES users(id),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, skill_code)
);

CREATE TABLE IF NOT EXISTS affiliate_accounts (
    id           UUID PRIMARY KEY,
    user_id      UUID NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    display_code TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS payout_accounts (
    id             UUID PRIMARY KEY,
    affiliate_id   UUID NOT NULL REFERENCES affiliate_accounts(id) ON DELETE CASCADE,
    bank_name      TEXT NOT NULL,
    account_number TEXT NOT NULL,
    account_holder TEXT NOT NULL,
    is_default     BOOLEAN NOT NULL DEFAULT TRUE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_payout_accounts_affiliate ON payout_accounts(affiliate_id);

CREATE TABLE IF NOT EXISTS customers (
    id                      UUID PRIMARY KEY,
    wa_jid                  TEXT NOT NULL UNIQUE,
    phone                   TEXT NOT NULL,
    name                    TEXT NOT NULL,
    avatar_seed             TEXT NOT NULL DEFAULT 'customer',
    latest_source           TEXT NOT NULL DEFAULT 'whatsapp',
    referred_by_affiliate_id UUID REFERENCES affiliate_accounts(id),
    first_paid_order_id     UUID,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS conversations (
    id                   UUID PRIMARY KEY,
    customer_id          UUID NOT NULL UNIQUE REFERENCES customers(id) ON DELETE CASCADE,
    ai_mode              TEXT NOT NULL DEFAULT 'copilot' CHECK (ai_mode IN ('manual', 'copilot', 'auto')),
    is_muted             BOOLEAN NOT NULL DEFAULT FALSE,
    unread_count         INT NOT NULL DEFAULT 0,
    last_message_at      TIMESTAMPTZ,
    last_message_preview TEXT NOT NULL DEFAULT '',
    active_order_id      UUID,
    chat_version         BIGINT NOT NULL DEFAULT 1,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_conversations_last_msg ON conversations(last_message_at DESC NULLS LAST);

CREATE TABLE IF NOT EXISTS messages (
    id                 UUID PRIMARY KEY,
    conversation_id    UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    gateway_account    TEXT NOT NULL DEFAULT 'sim-main',
    gateway_message_id TEXT,
    direction          TEXT NOT NULL CHECK (direction IN ('inbound', 'outbound')),
    origin             TEXT NOT NULL CHECK (origin IN ('customer', 'owner_phone', 'owner_ui', 'ai', 'scheduler', 'system')),
    content_type       TEXT NOT NULL DEFAULT 'text',
    body               TEXT NOT NULL DEFAULT '',
    quoted_message_id  UUID REFERENCES messages(id),
    media_asset_id     UUID,
    delivery_status    TEXT NOT NULL DEFAULT 'sent' CHECK (delivery_status IN ('queued', 'sent', 'delivered', 'read', 'failed', 'unknown')),
    sent_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_messages_gateway_id ON messages(gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_messages_conv_sent ON messages(conversation_id, sent_at DESC);
CREATE INDEX IF NOT EXISTS idx_messages_sent_at ON messages(sent_at DESC);

CREATE TABLE IF NOT EXISTS audit_events (
    id             UUID PRIMARY KEY,
    actor_id       UUID REFERENCES users(id),
    actor_role     TEXT NOT NULL DEFAULT 'system',
    action         TEXT NOT NULL,
    object_type    TEXT NOT NULL,
    object_id      TEXT NOT NULL DEFAULT '',
    correlation_id TEXT NOT NULL DEFAULT '',
    metadata       JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_audit_events_created ON audit_events(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_events_object ON audit_events(object_type, object_id);
