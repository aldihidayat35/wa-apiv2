-- 0028_ai_lab_sessions.sql
-- Tabel terisolasi untuk menyimpan state sesi simulator AI Lab & Visual Zone Tracker (/ai-lab).
-- Tidak pernah menyentuh tabel produksi orders, invoices, payments, customers, atau conversations.
-- 100% idempoten.

CREATE TABLE IF NOT EXISTS ai_lab_sessions (
    id              UUID PRIMARY KEY,
    brand_id        UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    agent_id        UUID NOT NULL REFERENCES ai_agents(id) ON DELETE CASCADE,
    mode            TEXT NOT NULL DEFAULT 'sandbox_full' CHECK (mode IN ('sandbox_full', 'llm_only')),
    customer_name   TEXT NOT NULL DEFAULT 'Kakak',
    customer_wa_jid TEXT NOT NULL DEFAULT '',
    current_zone    TEXT NOT NULL DEFAULT 'SAPAAN_AWAL',
    state_json      JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ai_lab_sessions_brand_agent
    ON ai_lab_sessions (brand_id, agent_id, updated_at DESC);
