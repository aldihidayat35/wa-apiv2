-- 0044_multi_model_management.sql
-- Multi-Model AI Registry & Pemetaan Model per Fitur (100% idempoten).
-- Memungkinkan Owner menyimpan banyak model AI (SumoPod maupun provider OpenAI-compatible lain)
-- serta memilih model mana yang dipakai oleh setiap fitur AI di seluruh aplikasi.

CREATE TABLE IF NOT EXISTS ai_models (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT 'sumopod',
    base_url TEXT NOT NULL DEFAULT '',
    api_key TEXT NOT NULL DEFAULT '',
    model_id TEXT NOT NULL,
    reasoning_effort TEXT NOT NULL DEFAULT '',
    supports_vision BOOLEAN NOT NULL DEFAULT TRUE,
    input_price_per_1m_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
    output_price_per_1m_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
    notes TEXT NOT NULL DEFAULT '',
    is_default BOOLEAN NOT NULL DEFAULT FALSE,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ai_models_default_active
    ON ai_models (is_default DESC, is_active DESC, created_at ASC);

CREATE TABLE IF NOT EXISTS ai_feature_models (
    feature_key TEXT PRIMARY KEY,
    ai_model_id UUID REFERENCES ai_models(id) ON DELETE SET NULL,
    updated_by UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Seed 1 model default otomatis dari pengaturan global jika tabel ai_models masih kosong.
INSERT INTO ai_models (
    id, name, provider, base_url, api_key, model_id,
    reasoning_effort, supports_vision, input_price_per_1m_usd, output_price_per_1m_usd,
    notes, is_default, is_active
)
SELECT
    md5('default-primary-ai-model')::uuid,
    'Model Utama (SumoPod)',
    'sumopod',
    '',
    '',
    COALESCE(
        NULLIF(
            BTRIM(
                TRIM(BOTH '"' FROM COALESCE(
                    (SELECT value::text FROM app_settings WHERE key = 'ai_model' LIMIT 1),
                    ''
                ))
            ),
            ''
        ),
        'glm-5.3-flash'
    ),
    '',
    TRUE,
    0,
    0,
    'Model bawaan yang mewarisi Base URL, API Key, dan Reasoning Effort dari pengaturan global AI & Otomasi.',
    TRUE,
    TRUE
WHERE NOT EXISTS (SELECT 1 FROM ai_models)
ON CONFLICT (id) DO NOTHING;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pingapp') THEN
        ALTER TABLE public.ai_models OWNER TO pingapp;
        GRANT ALL ON TABLE public.ai_models TO pingapp;
        ALTER TABLE public.ai_feature_models OWNER TO pingapp;
        GRANT ALL ON TABLE public.ai_feature_models TO pingapp;
    END IF;
END $$;
