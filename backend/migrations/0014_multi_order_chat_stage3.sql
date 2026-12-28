-- Migration 0014: Tahap 3 — Pengelolaan Banyak Pesanan dalam Satu Chat WhatsApp
-- Idempotent & backward compatible: preserves all existing order IDs, codes, relations, attachments, and history.

CREATE TABLE IF NOT EXISTS customer_order_counters (
    brand_id    UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    customer_id UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    last_number INT NOT NULL DEFAULT 0 CHECK (last_number >= 0),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (brand_id, customer_id)
);

CREATE TABLE IF NOT EXISTS order_groups (
    id              UUID PRIMARY KEY,
    brand_id        UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    customer_id     UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    conversation_id UUID REFERENCES conversations(id) ON DELETE SET NULL,
    group_code      TEXT NOT NULL UNIQUE,
    label           TEXT NOT NULL DEFAULT '',
    source_batch_id UUID,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_order_groups_brand_cust
    ON order_groups (brand_id, customer_id, created_at DESC);

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS client_order_number INT,
    ADD COLUMN IF NOT EXISTS group_id UUID REFERENCES order_groups(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS group_position INT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS topic TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS page_count INT,
    ADD COLUMN IF NOT EXISTS special_instructions TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS source_message_ref TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS version INT NOT NULL DEFAULT 1;

-- Safe idempotent backfill: assigns permanent sequential numbers per (brand_id, customer_id)
-- ordered by (created_at ASC, id ASC). Never alters already-assigned numbers!
WITH existing_max AS (
    SELECT brand_id, customer_id, COALESCE(MAX(client_order_number), 0) AS max_num
    FROM orders
    GROUP BY brand_id, customer_id
),
numbered AS (
    SELECT o.id,
           em.max_num + ROW_NUMBER() OVER (
               PARTITION BY o.brand_id, o.customer_id
               ORDER BY o.created_at ASC, o.id ASC
           )::int AS new_num
    FROM orders o
    JOIN existing_max em ON em.brand_id = o.brand_id AND em.customer_id = o.customer_id
    WHERE o.client_order_number IS NULL
)
UPDATE orders o
SET client_order_number = n.new_num
FROM numbered n
WHERE o.id = n.id;

INSERT INTO customer_order_counters (brand_id, customer_id, last_number, updated_at)
SELECT brand_id, customer_id, COALESCE(MAX(client_order_number), 0)::int, NOW()
FROM orders
WHERE client_order_number IS NOT NULL
GROUP BY brand_id, customer_id
ON CONFLICT (brand_id, customer_id)
DO UPDATE SET
    last_number = GREATEST(customer_order_counters.last_number, EXCLUDED.last_number),
    updated_at = NOW();

CREATE UNIQUE INDEX IF NOT EXISTS uq_orders_brand_customer_client_num
    ON orders (brand_id, customer_id, client_order_number)
    WHERE client_order_number IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_orders_group
    ON orders (group_id, group_position)
    WHERE group_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS order_change_history (
    id                 UUID PRIMARY KEY,
    brand_id           UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    order_id           UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    conversation_id    UUID REFERENCES conversations(id) ON DELETE SET NULL,
    action_type        TEXT NOT NULL,
    source_message_ref TEXT NOT NULL DEFAULT '',
    before_snapshot    JSONB NOT NULL DEFAULT '{}'::jsonb,
    after_snapshot     JSONB NOT NULL DEFAULT '{}'::jsonb,
    note               TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_order_change_history_order
    ON order_change_history (order_id, created_at DESC);

CREATE TABLE IF NOT EXISTS conversation_order_lists (
    id                 UUID PRIMARY KEY,
    brand_id           UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    conversation_id    UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    customer_id        UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    gateway_message_id TEXT NOT NULL DEFAULT '',
    order_ids          JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_conv_order_lists_conv
    ON conversation_order_lists (conversation_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_conv_order_lists_gwmsg
    ON conversation_order_lists (conversation_id, gateway_message_id)
    WHERE gateway_message_id <> '';

CREATE TABLE IF NOT EXISTS conversation_pending_clarifications (
    id                  UUID PRIMARY KEY,
    brand_id            UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    conversation_id     UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    customer_id         UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    action_intent       TEXT NOT NULL,
    proposed_fields     JSONB NOT NULL DEFAULT '{}'::jsonb,
    candidate_order_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    question_text       TEXT NOT NULL DEFAULT '',
    source_message_ref  TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'resolved', 'cancelled')),
    resolved_order_ids  JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_conv_pending_clarify_active
    ON conversation_pending_clarifications (conversation_id, status, created_at DESC)
    WHERE status = 'pending';

CREATE TABLE IF NOT EXISTS ai_batch_action_plans (
    id                  UUID PRIMARY KEY,
    brand_id            UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    conversation_id     UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    customer_id         UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    batch_key           TEXT NOT NULL UNIQUE,
    source_message_refs JSONB NOT NULL DEFAULT '[]'::jsonb,
    plan_json           JSONB NOT NULL DEFAULT '{}'::jsonb,
    executed_actions    JSONB NOT NULL DEFAULT '{}'::jsonb,
    reply_text          TEXT NOT NULL DEFAULT '',
    reply_status        TEXT NOT NULL DEFAULT 'pending' CHECK (reply_status IN ('pending', 'sent', 'failed', 'skipped')),
    reply_gateway_id    TEXT NOT NULL DEFAULT '',
    reply_attempts      INT NOT NULL DEFAULT 0,
    last_error          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_ai_batch_plans_reply_retry
    ON ai_batch_action_plans (reply_status, updated_at ASC)
    WHERE reply_status = 'failed' AND reply_attempts < 3;

ALTER TABLE ai_debounce_buffers
    ADD COLUMN IF NOT EXISTS quoted_gateway_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS attachment_ref TEXT NOT NULL DEFAULT '';
