-- 0030_ai_usage_tracking.sql
-- Track complete AI & Vision token/cost usage including non-conversation calls
-- (Vision proof/image reading, order summaries, AI Lab/Simulator, connection tests).

ALTER TABLE ai_runs
  ALTER COLUMN conversation_id DROP NOT NULL;

ALTER TABLE ai_runs
  ADD COLUMN IF NOT EXISTS usage_purpose TEXT NOT NULL DEFAULT '';

ALTER TABLE ai_runs
  ADD COLUMN IF NOT EXISTS usage_detail TEXT NOT NULL DEFAULT '';

ALTER TABLE ai_runs
  ADD COLUMN IF NOT EXISTS latency_ms INT NOT NULL DEFAULT 0;

UPDATE ai_runs
SET usage_purpose = CASE
  WHEN model_id LIKE '%fastpath%'
    OR model_id IN (
      'stage1-engine', 'stage3-engine',
      'stage4-clarify', 'stage4-file-purpose', 'stage4-file-pending',
      'stage4-clarify-resolved', 'payment-proof-late-ack'
    )
    OR (tokens_in = 0 AND tokens_out = 0 AND status <> 'failed')
    THEN 'fastpath_0token'
  WHEN prompt_version LIKE 'stage1%' OR intent LIKE 'stage1%'
    THEN 'stage1_reply'
  WHEN prompt_version LIKE 'escalation%' OR intent LIKE '%escalat%'
    THEN 'escalation_reply'
  WHEN status = 'drafted'
    THEN 'chat_copilot_draft'
  ELSE 'chat_auto_reply'
END
WHERE usage_purpose = '';

UPDATE ai_runs
SET usage_detail = COALESCE(NULLIF(intent, ''), usage_purpose)
WHERE usage_detail = '';

CREATE INDEX IF NOT EXISTS idx_ai_runs_created_brand_purpose
  ON ai_runs (created_at DESC, brand_id, usage_purpose);
