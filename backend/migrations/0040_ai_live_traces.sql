-- 0040_ai_live_traces.sql
-- Real-time CLI-style AI execution trace logs (steps, thinking/reasoning, Vision, guardrails, errors)

CREATE TABLE IF NOT EXISTS ai_live_traces (
    id              UUID PRIMARY KEY,
    brand_id        UUID REFERENCES brands(id) ON DELETE CASCADE,
    device_id       TEXT NOT NULL DEFAULT '',
    conversation_id UUID REFERENCES conversations(id) ON DELETE SET NULL,
    customer_name   TEXT NOT NULL DEFAULT '',
    customer_phone  TEXT NOT NULL DEFAULT '',
    wa_jid          TEXT NOT NULL DEFAULT '',
    kind            TEXT NOT NULL DEFAULT 'chat_reply',
    title           TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'running',
    intent          TEXT NOT NULL DEFAULT '',
    model_id        TEXT NOT NULL DEFAULT '',
    input_preview   TEXT NOT NULL DEFAULT '',
    output_preview  TEXT NOT NULL DEFAULT '',
    error_reason    TEXT NOT NULL DEFAULT '',
    reasoning_text  TEXT NOT NULL DEFAULT '',
    analysis        JSONB,
    steps           JSONB NOT NULL DEFAULT '[]'::jsonb,
    tokens_in       INT NOT NULL DEFAULT 0,
    tokens_out      INT NOT NULL DEFAULT 0,
    cost_idr        BIGINT NOT NULL DEFAULT 0,
    duration_ms     INT NOT NULL DEFAULT 0,
    started_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at        TIMESTAMPTZ,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ai_live_traces_started
    ON ai_live_traces (started_at DESC);

CREATE INDEX IF NOT EXISTS idx_ai_live_traces_brand_started
    ON ai_live_traces (brand_id, started_at DESC);

CREATE INDEX IF NOT EXISTS idx_ai_live_traces_status_started
    ON ai_live_traces (status, started_at DESC);
