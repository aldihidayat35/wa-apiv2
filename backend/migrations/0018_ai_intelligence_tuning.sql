-- 0018_ai_intelligence_tuning.sql
-- Opsi 1 & 2: Setelan presisi lebih tajam untuk analisis (temperature=0.2, max_tokens>=8192)
-- dan default reasoning_effort='high' agar model berpikir lebih cermat sebelum membalas.

UPDATE ai_agents
SET temperature = 0.2, updated_at = NOW()
WHERE is_active = TRUE AND temperature >= 0.35;

UPDATE ai_agents
SET max_tokens = 8192, updated_at = NOW()
WHERE is_active = TRUE AND max_tokens < 8192;

INSERT INTO app_settings (key, value, updated_at)
VALUES ('ai_reasoning_effort', '"high"'::jsonb, NOW())
ON CONFLICT (key) DO NOTHING;
