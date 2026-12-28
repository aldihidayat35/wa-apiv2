-- Migration 0009: Agent WhatsApp Stage 1 workflow (Sapaan -> Gali Kebutuhan -> DP 20-30% -> QRIS -> Owner Reply ACC -> Diproses)
-- Existing orders are intentionally untouched (agent_stage remains NULL).

ALTER TABLE services
  ADD COLUMN IF NOT EXISTS form_config JSONB NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE orders
  ADD COLUMN IF NOT EXISTS conversation_id UUID REFERENCES conversations(id) ON DELETE SET NULL,
  ADD COLUMN IF NOT EXISTS agent_stage TEXT,
  ADD COLUMN IF NOT EXISTS form_data JSONB NOT NULL DEFAULT '{}'::jsonb,
  ADD COLUMN IF NOT EXISTS missing_fields JSONB NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN IF NOT EXISTS open_questions JSONB NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN IF NOT EXISTS brief_notes JSONB NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN IF NOT EXISTS last_question_type TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS last_question_key TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS summary_text TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS summary_version INTEGER NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS client_confirmed_summary_version INTEGER,
  ADD COLUMN IF NOT EXISTS dp_offered_amount BIGINT,
  ADD COLUMN IF NOT EXISTS dp_offered_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS dp_offer_event_id TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS dp_qris_sent_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS dp_qris_message_id TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS payment_reported_at TIMESTAMPTZ;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conname = 'orders_agent_stage_check'
  ) THEN
    ALTER TABLE orders
      ADD CONSTRAINT orders_agent_stage_check
      CHECK (
        agent_stage IS NULL OR agent_stage IN (
          'SAPAAN_AWAL',
          'MENUNGGU_FORM',
          'VALIDASI_FORM',
          'GALI_KEBUTUHAN',
          'MENUNGGU_SETUJU_DP',
          'MENUNGGU_BAYAR_DP',
          'MENUNGGU_VERIFIKASI_OWNER',
          'DIPROSES'
        )
      );
  END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_orders_conv_brand_stage
  ON orders (brand_id, conversation_id, agent_stage)
  WHERE agent_stage IS NOT NULL;

CREATE TABLE IF NOT EXISTS agent_inbound_events (
  gateway_account TEXT NOT NULL,
  gateway_message_id TEXT NOT NULL,
  brand_id UUID NOT NULL REFERENCES brands(id),
  conversation_id UUID REFERENCES conversations(id) ON DELETE SET NULL,
  order_id UUID REFERENCES orders(id) ON DELETE SET NULL,
  action_taken TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (gateway_account, gateway_message_id)
);

CREATE TABLE IF NOT EXISTS dp_verification_requests (
  id UUID PRIMARY KEY,
  brand_id UUID NOT NULL REFERENCES brands(id),
  order_id UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
  conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  invoice_id UUID NOT NULL REFERENCES invoices(id) ON DELETE CASCADE,
  expected_amount BIGINT NOT NULL CHECK (expected_amount > 0),
  payment_ref TEXT NOT NULL DEFAULT '',
  owner_phone_snapshot TEXT NOT NULL DEFAULT '',
  notify_device_id TEXT NOT NULL DEFAULT '',
  notify_gateway_message_id TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','verified','failed','cancelled')),
  verified_by_reply_message_id TEXT NOT NULL DEFAULT '',
  verified_at TIMESTAMPTZ,
  client_confirmed_message_id TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_dp_verify_notify_msg
  ON dp_verification_requests (notify_device_id, notify_gateway_message_id)
  WHERE notify_gateway_message_id <> '';

CREATE UNIQUE INDEX IF NOT EXISTS uq_dp_verify_pending_invoice
  ON dp_verification_requests (invoice_id)
  WHERE status = 'pending';
