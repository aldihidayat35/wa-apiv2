-- 0007_multi_brand_core.sql
-- PRD Ping! Pembaruan Multi-Brand (17 Modul + Eskalasi AI ke WA Owner)
-- Catatan: seluruh data lama dipetakan secara deterministik ke Brand #1 'Akademik'
-- ('00000000-0000-4000-8000-000000000101'). Brand lain dari ai_agents (mis. 'Undangan Digital')
-- ikut disinkronkan sebagai Brand dengan ID yang sama agar riwayat & AI Agent tetap utuh.

CREATE TABLE IF NOT EXISTS brands (
    id                    UUID PRIMARY KEY,
    slug                  TEXT NOT NULL UNIQUE,
    name                  TEXT NOT NULL,
    tagline               TEXT NOT NULL DEFAULT '',
    color_token           TEXT NOT NULL DEFAULT 'mint',
    admin_contact_name    TEXT NOT NULL DEFAULT '',
    admin_contact_phone   TEXT NOT NULL DEFAULT '',
    working_hours         JSONB NOT NULL DEFAULT '{"days":"Sen-Sab","start":"08:00","end":"21:00","timezone":"Asia/Jakarta"}'::jsonb,
    order_settings        JSONB NOT NULL DEFAULT '{}'::jsonb,
    payment_settings      JSONB NOT NULL DEFAULT '{}'::jsonb,
    notification_settings JSONB NOT NULL DEFAULT '{}'::jsonb,
    is_default            BOOLEAN NOT NULL DEFAULT FALSE,
    is_active             BOOLEAN NOT NULL DEFAULT TRUE,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Pastikan Brand #1 Akademik selalu tersedia (bahkan pada DB test kosong).
INSERT INTO brands (id, slug, name, tagline, color_token, is_default, is_active)
VALUES (
    '00000000-0000-4000-8000-000000000101',
    'akademik',
    'Akademik',
    'Layanan jasa akademik (makalah, PPT, animasi, web).',
    'mint',
    TRUE,
    TRUE
)
ON CONFLICT (id) DO NOTHING;

-- Sinkronkan seluruh AI Agent yang sudah terdaftar (mis. 'Undangan Digital') ke tabel brands.
INSERT INTO brands (id, slug, name, tagline, color_token, is_default, is_active, created_at, updated_at)
SELECT
    a.id,
    a.slug,
    a.name,
    COALESCE(a.description, ''),
    CASE
        WHEN a.id = '00000000-0000-4000-8000-000000000101' THEN 'mint'
        WHEN LOWER(a.slug) LIKE '%undang%' THEN 'lilac'
        ELSE 'lemon'
    END,
    a.is_default,
    a.is_active,
    a.created_at,
    a.updated_at
FROM ai_agents a
ON CONFLICT (id) DO NOTHING;

-- Hubungkan ai_agents -> brands (1 Brand = 1 AI Agent).
ALTER TABLE ai_agents
    ADD COLUMN IF NOT EXISTS brand_id UUID REFERENCES brands(id) ON DELETE CASCADE;

UPDATE ai_agents SET brand_id = id WHERE brand_id IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_ai_agents_brand ON ai_agents(brand_id) WHERE brand_id IS NOT NULL;

-- Penugasan multi-brand untuk Worker (opsional akses CS Chat) & Affiliate.
CREATE TABLE IF NOT EXISTS user_brand_assignments (
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    brand_id   UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    can_cs     BOOLEAN NOT NULL DEFAULT FALSE,
    created_by UUID REFERENCES users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, brand_id)
);
CREATE INDEX IF NOT EXISTS idx_user_brand_assignments_brand ON user_brand_assignments(brand_id, user_id);

-- Backfill user worker & affiliate yang sudah ada ke Brand default Akademik.
INSERT INTO user_brand_assignments (user_id, brand_id, can_cs)
SELECT u.id, '00000000-0000-4000-8000-000000000101', FALSE
FROM users u
WHERE u.role IN ('worker', 'affiliate')
ON CONFLICT (user_id, brand_id) DO NOTHING;

-- Pemetaan sesi GOWA -> Brand (1 Brand dapat memiliki banyak nomor/sesi WA).
CREATE TABLE IF NOT EXISTS brand_devices (
    device_id  TEXT PRIMARY KEY,
    brand_id   UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_brand_devices_brand ON brand_devices(brand_id);

INSERT INTO brand_devices (device_id, brand_id, updated_at)
SELECT sa.device_id, COALESCE(a.brand_id, a.id), sa.updated_at
FROM session_ai_agents sa
JOIN ai_agents a ON a.id = sa.agent_id
ON CONFLICT (device_id) DO NOTHING;

-- Tambah brand_id pada seluruh tabel operasional inti (default ke Akademik agar 100% aman untuk data lama).
ALTER TABLE templates
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
ALTER TABLE templates DROP CONSTRAINT IF EXISTS templates_code_key;
CREATE UNIQUE INDEX IF NOT EXISTS uq_templates_brand_code ON templates(brand_id, UPPER(code));
CREATE INDEX IF NOT EXISTS idx_templates_brand ON templates(brand_id, is_active, code);

ALTER TABLE services
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
ALTER TABLE services DROP CONSTRAINT IF EXISTS services_code_key;
CREATE UNIQUE INDEX IF NOT EXISTS uq_services_brand_code ON services(brand_id, UPPER(code));
CREATE INDEX IF NOT EXISTS idx_services_brand ON services(brand_id, is_active, category);

ALTER TABLE customers
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id),
    ADD COLUMN IF NOT EXISTS internal_notes TEXT NOT NULL DEFAULT '';
ALTER TABLE customers DROP CONSTRAINT IF EXISTS customers_wa_jid_key;
CREATE UNIQUE INDEX IF NOT EXISTS uq_customers_brand_wa_jid ON customers(brand_id, wa_jid);
CREATE INDEX IF NOT EXISTS idx_customers_brand ON customers(brand_id, created_at DESC);

ALTER TABLE conversations
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id),
    ADD COLUMN IF NOT EXISTS gateway_device_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_conversations_brand ON conversations(brand_id, last_message_at DESC NULLS LAST);

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_orders_brand ON orders(brand_id, status, created_at DESC);

ALTER TABLE assignments
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_assignments_brand ON assignments(brand_id, status);

ALTER TABLE invoices
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_invoices_brand ON invoices(brand_id, status);

ALTER TABLE payments
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_payments_brand ON payments(brand_id, status, created_at DESC);

ALTER TABLE allocations
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_allocations_brand ON allocations(brand_id, created_at DESC);

ALTER TABLE refunds
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_refunds_brand ON refunds(brand_id, created_at DESC);

ALTER TABLE commissions
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_commissions_brand ON commissions(brand_id, status, created_at DESC);

ALTER TABLE wallet_entries
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_wallet_entries_brand ON wallet_entries(brand_id, affiliate_id, created_at DESC);

ALTER TABLE withdrawals
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_withdrawals_brand ON withdrawals(brand_id, status, created_at DESC);

ALTER TABLE schedules
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_schedules_brand ON schedules(brand_id, status, run_at);

ALTER TABLE notifications
    ADD COLUMN IF NOT EXISTS brand_id UUID REFERENCES brands(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_notifications_brand ON notifications(user_id, brand_id, is_read, created_at DESC);

ALTER TABLE ai_runs
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
UPDATE ai_runs ar
SET brand_id = COALESCE(a.brand_id, a.id)
FROM ai_agents a
WHERE ar.agent_id = a.id;
CREATE INDEX IF NOT EXISTS idx_ai_runs_brand ON ai_runs(brand_id, created_at DESC);

ALTER TABLE commission_rules
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
ALTER TABLE commission_rules DROP CONSTRAINT IF EXISTS commission_rules_version_key;
CREATE UNIQUE INDEX IF NOT EXISTS uq_commission_rules_brand_version ON commission_rules(brand_id, version);
CREATE INDEX IF NOT EXISTS idx_commission_rules_brand ON commission_rules(brand_id, is_active, version DESC);

ALTER TABLE referral_codes
    ADD COLUMN IF NOT EXISTS brand_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000101' REFERENCES brands(id);
CREATE INDEX IF NOT EXISTS idx_referral_codes_brand ON referral_codes(brand_id, is_active);

-- Modul 10: Broadcast terpisah per Brand (aktif sejak rilis awal).
CREATE TABLE IF NOT EXISTS broadcasts (
    id                UUID PRIMARY KEY,
    brand_id          UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    name              TEXT NOT NULL,
    template_id       UUID REFERENCES templates(id) ON DELETE SET NULL,
    sender_device_id  TEXT NOT NULL DEFAULT '',
    body              TEXT NOT NULL,
    media_storage_key TEXT NOT NULL DEFAULT '',
    media_filename    TEXT NOT NULL DEFAULT '',
    media_mimetype    TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','scheduled','sending','completed','cancelled','failed')),
    scheduled_at      TIMESTAMPTZ,
    started_at        TIMESTAMPTZ,
    completed_at      TIMESTAMPTZ,
    total_recipients  INT NOT NULL DEFAULT 0,
    sent_count        INT NOT NULL DEFAULT 0,
    failed_count      INT NOT NULL DEFAULT 0,
    created_by        UUID REFERENCES users(id),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_broadcasts_brand ON broadcasts(brand_id, status, created_at DESC);

CREATE TABLE IF NOT EXISTS broadcast_recipients (
    id                 UUID PRIMARY KEY,
    broadcast_id       UUID NOT NULL REFERENCES broadcasts(id) ON DELETE CASCADE,
    brand_id           UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    customer_id        UUID REFERENCES customers(id) ON DELETE SET NULL,
    wa_jid             TEXT NOT NULL,
    phone              TEXT NOT NULL DEFAULT '',
    name               TEXT NOT NULL DEFAULT '',
    status             TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','sent','failed','skipped')),
    gateway_message_id TEXT NOT NULL DEFAULT '',
    error_message      TEXT NOT NULL DEFAULT '',
    sent_at            TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (broadcast_id, wa_jid)
);
CREATE INDEX IF NOT EXISTS idx_broadcast_recipients_bc ON broadcast_recipients(broadcast_id, status);

-- Modul 11: Alur Automasi per Brand (+ salin antarbrand independen).
CREATE TABLE IF NOT EXISTS brand_automations (
    id               UUID PRIMARY KEY,
    brand_id         UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    kind             TEXT NOT NULL CHECK (kind IN ('greeting','follow_up','payment_reminder','order_status')),
    name             TEXT NOT NULL,
    is_active        BOOLEAN NOT NULL DEFAULT TRUE,
    trigger_config   JSONB NOT NULL DEFAULT '{}'::jsonb,
    template_id      UUID REFERENCES templates(id) ON DELETE SET NULL,
    sender_device_id TEXT NOT NULL DEFAULT '',
    message_body     TEXT NOT NULL DEFAULT '',
    copied_from_id   UUID REFERENCES brand_automations(id) ON DELETE SET NULL,
    created_by       UUID REFERENCES users(id),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_brand_automations_brand ON brand_automations(brand_id, kind, is_active);

-- Halaman 4 PRD: Eskalasi AI ke WhatsApp Owner (internal, idempoten, tidak bocor ke pelanggan).
CREATE TABLE IF NOT EXISTS ai_escalations (
    id                   UUID PRIMARY KEY,
    brand_id             UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    conversation_id      UUID REFERENCES conversations(id) ON DELETE SET NULL,
    order_id             UUID REFERENCES orders(id) ON DELETE SET NULL,
    ai_run_id            UUID REFERENCES ai_runs(id) ON DELETE SET NULL,
    idempotency_key      TEXT NOT NULL UNIQUE,
    reason_category      TEXT NOT NULL DEFAULT 'other',
    summary              TEXT NOT NULL,
    question             TEXT NOT NULL DEFAULT '',
    owner_phone_snapshot TEXT NOT NULL DEFAULT '',
    status               TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','sent','failed','resolved')),
    attempts             INT NOT NULL DEFAULT 0,
    gateway_message_id   TEXT NOT NULL DEFAULT '',
    last_error           TEXT NOT NULL DEFAULT '',
    sent_at              TIMESTAMPTZ,
    resolved_at          TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_ai_escalations_brand ON ai_escalations(brand_id, status, created_at DESC);
