-- 0029_deferred_order_recording_and_memory_reset.sql
-- Deferred order recording (is_recorded=FALSE until DP/full payment verified)
-- and flexible per-conversation AI memory reset/restore with soft-archived memories.

ALTER TABLE orders
  ADD COLUMN IF NOT EXISTS is_recorded BOOLEAN NOT NULL DEFAULT TRUE;

ALTER TABLE orders
  ADD COLUMN IF NOT EXISTS recorded_at TIMESTAMPTZ;

UPDATE orders
SET recorded_at = COALESCE(recorded_at, created_at)
WHERE is_recorded = TRUE AND recorded_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_orders_brand_recorded_created
  ON orders (brand_id, is_recorded, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_orders_conv_unrecorded
  ON orders (conversation_id, updated_at DESC)
  WHERE is_recorded = FALSE;

ALTER TABLE conversations
  ADD COLUMN IF NOT EXISTS memory_reset_at TIMESTAMPTZ;

ALTER TABLE conversations
  ADD COLUMN IF NOT EXISTS memory_reset_by UUID REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE ai_agent_memories
  ADD COLUMN IF NOT EXISTS archived_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_ai_agent_memories_active
  ON ai_agent_memories (agent_id, customer_wa_jid, updated_at DESC)
  WHERE archived_at IS NULL;
