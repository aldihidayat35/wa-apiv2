CREATE TABLE IF NOT EXISTS revision_approval_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    brand_id UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    order_id UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    revision_summary TEXT NOT NULL,
    owner_phone_snapshot TEXT NOT NULL DEFAULT '',
    notify_device_id TEXT NOT NULL DEFAULT '',
    notify_gateway_message_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected','failed')),
    decided_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_rev_approval_order ON revision_approval_requests(order_id, status);
CREATE INDEX IF NOT EXISTS idx_rev_approval_msg ON revision_approval_requests(notify_gateway_message_id) WHERE notify_gateway_message_id <> '';
