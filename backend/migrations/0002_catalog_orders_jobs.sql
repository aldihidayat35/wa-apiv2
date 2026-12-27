-- 0002_catalog_orders_jobs.sql
-- Katalog layanan, knowledge base, template, order multi-konteks, penugasan worker & AI

CREATE TABLE IF NOT EXISTS services (
    id             UUID PRIMARY KEY,
    code           TEXT NOT NULL UNIQUE,
    name           TEXT NOT NULL,
    category       TEXT NOT NULL,
    skill_required TEXT NOT NULL DEFAULT 'umum',
    unit           TEXT NOT NULL DEFAULT 'paket',
    base_price     BIGINT NOT NULL CHECK (base_price >= 0),
    package_limits JSONB NOT NULL DEFAULT '{}'::jsonb,
    duration_days  INT NOT NULL DEFAULT 3 CHECK (duration_days > 0),
    revision_limit INT NOT NULL DEFAULT 2 CHECK (revision_limit >= 0),
    extra_fees     JSONB NOT NULL DEFAULT '[]'::jsonb,
    is_fixed_price BOOLEAN NOT NULL DEFAULT TRUE,
    is_active      BOOLEAN NOT NULL DEFAULT TRUE,
    effective_from TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS price_versions (
    id             UUID PRIMARY KEY,
    service_id     UUID NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    version        INT NOT NULL,
    price          BIGINT NOT NULL CHECK (price >= 0),
    snapshot       JSONB NOT NULL DEFAULT '{}'::jsonb,
    effective_from TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_by     UUID REFERENCES users(id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (service_id, version)
);

CREATE TABLE IF NOT EXISTS policy_versions (
    id           UUID PRIMARY KEY,
    slug         TEXT NOT NULL,
    title        TEXT NOT NULL,
    category     TEXT NOT NULL,
    content      TEXT NOT NULL,
    version      INT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'archived')),
    approved_by  UUID REFERENCES users(id),
    published_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (slug, version)
);

CREATE TABLE IF NOT EXISTS templates (
    id              UUID PRIMARY KEY,
    code            TEXT NOT NULL UNIQUE,
    title           TEXT NOT NULL,
    body            TEXT NOT NULL,
    trigger_keyword TEXT NOT NULL DEFAULT '',
    category        TEXT NOT NULL DEFAULT 'umum',
    is_active       BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS orders (
    id                      UUID PRIMARY KEY,
    order_code              TEXT NOT NULL UNIQUE,
    customer_id             UUID NOT NULL REFERENCES customers(id),
    service_id              UUID REFERENCES services(id),
    title                   TEXT NOT NULL,
    status                  TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'awaiting_initial_payment', 'active', 'closed', 'cancelled')),
    payment_status          TEXT NOT NULL DEFAULT 'unpaid' CHECK (payment_status IN ('unpaid', 'dp_paid', 'paid_full', 'refunded')),
    total_amount            BIGINT NOT NULL DEFAULT 0 CHECK (total_amount >= 0),
    discount_amount         BIGINT NOT NULL DEFAULT 0 CHECK (discount_amount >= 0),
    net_amount              BIGINT NOT NULL DEFAULT 0 CHECK (net_amount >= 0),
    dp_percent              INT NOT NULL DEFAULT 30 CHECK (dp_percent >= 0 AND dp_percent <= 100),
    dp_amount               BIGINT NOT NULL DEFAULT 0 CHECK (dp_amount >= 0),
    paid_amount             BIGINT NOT NULL DEFAULT 0 CHECK (paid_amount >= 0),
    remaining_amount        BIGINT NOT NULL DEFAULT 0 CHECK (remaining_amount >= 0),
    deadline_at             TIMESTAMPTZ,
    active_quote_version_id UUID,
    approved_submission_id  UUID,
    referral_code_id        UUID,
    affiliate_id            UUID REFERENCES affiliate_accounts(id),
    is_repeat_order         BOOLEAN NOT NULL DEFAULT FALSE,
    needs_owner_price       BOOLEAN NOT NULL DEFAULT FALSE,
    latest_source           TEXT NOT NULL DEFAULT 'whatsapp',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_orders_customer ON orders(customer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_orders_status ON orders(status, deadline_at);

CREATE TABLE IF NOT EXISTS order_messages (
    order_id      UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    message_id    UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    relation_type TEXT NOT NULL DEFAULT 'context',
    PRIMARY KEY (order_id, message_id)
);

CREATE TABLE IF NOT EXISTS quote_versions (
    id                       UUID PRIMARY KEY,
    order_id                 UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    version                  INT NOT NULL,
    scope                    TEXT NOT NULL,
    deadline_at              TIMESTAMPTZ,
    subtotal                 BIGINT NOT NULL CHECK (subtotal >= 0),
    discount                 BIGINT NOT NULL DEFAULT 0 CHECK (discount >= 0),
    total                    BIGINT NOT NULL CHECK (total >= 0),
    dp_amount                BIGINT NOT NULL CHECK (dp_amount >= 0),
    expires_at               TIMESTAMPTZ,
    status                   TEXT NOT NULL DEFAULT 'pending_owner' CHECK (status IN ('pending_owner', 'sent', 'accepted', 'superseded', 'rejected')),
    service_price_version_id UUID REFERENCES price_versions(id),
    created_by               UUID REFERENCES users(id),
    created_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (order_id, version)
);

CREATE TABLE IF NOT EXISTS approvals (
    id            UUID PRIMARY KEY,
    order_id      UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    approval_type TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    requested_by  UUID REFERENCES users(id),
    decided_by    UUID REFERENCES users(id),
    notes         TEXT NOT NULL DEFAULT '',
    payload       JSONB NOT NULL DEFAULT '{}'::jsonb,
    decided_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS order_briefs (
    id                     UUID PRIMARY KEY,
    order_id               UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    version                INT NOT NULL,
    deliverables           TEXT NOT NULL DEFAULT '',
    specs                  TEXT NOT NULL DEFAULT '',
    deadline_at            TIMESTAMPTZ,
    confirmed_instructions JSONB NOT NULL DEFAULT '[]'::jsonb,
    open_questions         JSONB NOT NULL DEFAULT '[]'::jsonb,
    source_refs            JSONB NOT NULL DEFAULT '[]'::jsonb,
    owner_notes            TEXT NOT NULL DEFAULT '',
    worker_visible_summary TEXT NOT NULL DEFAULT '',
    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (order_id, version)
);

CREATE TABLE IF NOT EXISTS assignments (
    id                     UUID PRIMARY KEY,
    order_id               UUID NOT NULL UNIQUE REFERENCES orders(id) ON DELETE CASCADE,
    executor_type          TEXT NOT NULL DEFAULT 'unassigned' CHECK (executor_type IN ('unassigned', 'owner', 'worker')),
    status                 TEXT NOT NULL DEFAULT 'pending_assignment' CHECK (status IN ('pending_assignment', 'open', 'claimed', 'in_progress', 'awaiting_review', 'revision_requested', 'approved', 'pending_hold')),
    worker_id              UUID REFERENCES users(id),
    worker_fee             BIGINT NOT NULL DEFAULT 0 CHECK (worker_fee >= 0),
    category               TEXT NOT NULL DEFAULT 'umum',
    required_skill         TEXT NOT NULL DEFAULT 'umum',
    deadline_at            TIMESTAMPTZ,
    claim_deadline_at      TIMESTAMPTZ,
    brief_snapshot_version INT NOT NULL DEFAULT 1,
    public_summary         TEXT NOT NULL DEFAULT '',
    hold_reason            TEXT NOT NULL DEFAULT '',
    hold_prev_status       TEXT NOT NULL DEFAULT '',
    claimed_at             TIMESTAMPTZ,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_assignments_status_skill ON assignments(status, required_skill);
CREATE INDEX IF NOT EXISTS idx_assignments_worker ON assignments(worker_id) WHERE worker_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS claims (
    id           UUID PRIMARY KEY,
    assignment_id UUID NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    worker_id    UUID NOT NULL REFERENCES users(id),
    fee_snapshot BIGINT NOT NULL CHECK (fee_snapshot >= 0),
    status       TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'released', 'reassigned')),
    reason       TEXT NOT NULL DEFAULT '',
    claimed_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at     TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_claims_active_assignment ON claims(assignment_id) WHERE status = 'active';

CREATE TABLE IF NOT EXISTS ai_runs (
    id              UUID PRIMARY KEY,
    conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    order_id        UUID REFERENCES orders(id),
    chat_version    BIGINT NOT NULL DEFAULT 1,
    model_id        TEXT NOT NULL,
    prompt_version  TEXT NOT NULL DEFAULT 'v1',
    intent          TEXT NOT NULL DEFAULT '',
    draft_reply     TEXT NOT NULL DEFAULT '',
    structured_out  JSONB NOT NULL DEFAULT '{}'::jsonb,
    tokens_in       INT NOT NULL DEFAULT 0,
    tokens_out      INT NOT NULL DEFAULT 0,
    cost_idr        BIGINT NOT NULL DEFAULT 0,
    status          TEXT NOT NULL DEFAULT 'drafted' CHECK (status IN ('drafted', 'sent', 'edited', 'cancelled', 'failed')),
    error_message   TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS ai_feedback (
    id              UUID PRIMARY KEY,
    ai_run_id       UUID NOT NULL REFERENCES ai_runs(id) ON DELETE CASCADE,
    reviewer_id     UUID REFERENCES users(id),
    original_draft  TEXT NOT NULL,
    corrected_reply TEXT NOT NULL,
    approved_for_kb BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
