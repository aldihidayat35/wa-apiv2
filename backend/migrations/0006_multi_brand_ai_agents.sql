-- 0006_multi_brand_ai_agents.sql
-- Arsitektur Multi-Brand AI Agent: pemetaan sesi WA -> Brand Agent, Skills, Knowledge Base, Memory & Hasil Pelatihan

CREATE TABLE IF NOT EXISTS ai_agents (
    id             UUID PRIMARY KEY,
    slug           TEXT NOT NULL UNIQUE,
    name           TEXT NOT NULL,
    brand_label    TEXT NOT NULL DEFAULT '',
    description    TEXT NOT NULL DEFAULT '',
    personality    TEXT NOT NULL DEFAULT '',
    model_override TEXT NOT NULL DEFAULT '',
    temperature    DOUBLE PRECISION NOT NULL DEFAULT 0.4,
    max_tokens     INT NOT NULL DEFAULT 1024,
    is_default     BOOLEAN NOT NULL DEFAULT FALSE,
    is_active      BOOLEAN NOT NULL DEFAULT TRUE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO ai_agents (id, slug, name, brand_label, description, personality, model_override, temperature, max_tokens, is_default, is_active)
VALUES (
    '00000000-0000-4000-8000-000000000101',
    'akademik',
    'Akademik',
    'Brand A · Akademik',
    'AI Agent utama untuk layanan jasa akademik (makalah, PPT, animasi, web).',
    '',
    '',
    0.4,
    1024,
    TRUE,
    TRUE
)
ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS session_ai_agents (
    device_id  TEXT PRIMARY KEY,
    agent_id   UUID NOT NULL REFERENCES ai_agents(id) ON DELETE CASCADE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS ai_skills (
    id               UUID PRIMARY KEY,
    agent_id         UUID NOT NULL REFERENCES ai_agents(id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    category         TEXT NOT NULL DEFAULT 'umum',
    activation_mode  TEXT NOT NULL DEFAULT 'triggered' CHECK (activation_mode IN ('always', 'triggered')),
    priority         INT NOT NULL DEFAULT 50,
    trigger_keywords TEXT[] NOT NULL DEFAULT '{}',
    instructions     TEXT NOT NULL,
    sample_qa        JSONB NOT NULL DEFAULT '[]'::jsonb,
    is_active        BOOLEAN NOT NULL DEFAULT TRUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_ai_skills_agent ON ai_skills(agent_id, is_active, activation_mode, priority DESC);

CREATE TABLE IF NOT EXISTS ai_knowledge_items (
    id              UUID PRIMARY KEY,
    agent_id        UUID NOT NULL REFERENCES ai_agents(id) ON DELETE CASCADE,
    title           TEXT NOT NULL,
    category        TEXT NOT NULL DEFAULT 'faq',
    tags            TEXT[] NOT NULL DEFAULT '{}',
    content         TEXT NOT NULL,
    source_type     TEXT NOT NULL DEFAULT 'manual',
    source_filename TEXT NOT NULL DEFAULT '',
    is_active       BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_ai_knowledge_agent ON ai_knowledge_items(agent_id, is_active, category);

CREATE TABLE IF NOT EXISTS ai_agent_memories (
    id              UUID PRIMARY KEY,
    agent_id        UUID NOT NULL REFERENCES ai_agents(id) ON DELETE CASCADE,
    customer_wa_jid TEXT NOT NULL,
    customer_name   TEXT NOT NULL DEFAULT '',
    memory_key      TEXT NOT NULL,
    memory_value    TEXT NOT NULL,
    source          TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'auto')),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (agent_id, customer_wa_jid, memory_key)
);
CREATE INDEX IF NOT EXISTS idx_ai_memories_agent_cust ON ai_agent_memories(agent_id, customer_wa_jid);

CREATE TABLE IF NOT EXISTS ai_training_examples (
    id           UUID PRIMARY KEY,
    agent_id     UUID NOT NULL REFERENCES ai_agents(id) ON DELETE CASCADE,
    skill_id     UUID REFERENCES ai_skills(id) ON DELETE SET NULL,
    user_message TEXT NOT NULL,
    ideal_reply  TEXT NOT NULL,
    notes        TEXT NOT NULL DEFAULT '',
    source       TEXT NOT NULL DEFAULT 'simulator',
    is_active    BOOLEAN NOT NULL DEFAULT TRUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_ai_examples_agent ON ai_training_examples(agent_id, is_active);

ALTER TABLE ai_runs
    ADD COLUMN IF NOT EXISTS agent_id UUID REFERENCES ai_agents(id) ON DELETE SET NULL;
