-- 0003_files_payments_affiliates_ops.sql
-- File privat, submission/QC, pengiriman, pembayaran idempoten, afiliasi, dompet, jadwal & notifikasi

CREATE TABLE IF NOT EXISTS assets (
    id                UUID PRIMARY KEY,
    owner_user_id     UUID REFERENCES users(id),
    order_id          UUID REFERENCES orders(id) ON DELETE CASCADE,
    kind              TEXT NOT NULL CHECK (kind IN ('customer_input', 'worker_result', 'payment_proof', 'transfer_proof', 'temp')),
    filename          TEXT NOT NULL,
    mime_type         TEXT NOT NULL,
    size_bytes        BIGINT NOT NULL CHECK (size_bytes >= 0),
    sha256            TEXT NOT NULL,
    storage_key       TEXT NOT NULL UNIQUE,
    is_worker_visible BOOLEAN NOT NULL DEFAULT FALSE,
    retention_hold    BOOLEAN NOT NULL DEFAULT FALSE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_assets_order_kind ON assets(order_id, kind);

CREATE TABLE IF NOT EXISTS submissions (
    id            UUID PRIMARY KEY,
    order_id      UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    assignment_id UUID REFERENCES assignments(id),
    version       INT NOT NULL,
    brief_version INT NOT NULL DEFAULT 1,
    submitted_by  UUID REFERENCES users(id),
    status        TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'submitted', 'approved', 'revision_requested', 'superseded')),
    notes         TEXT NOT NULL DEFAULT '',
    submitted_at  TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (order_id, version)
);

CREATE TABLE IF NOT EXISTS submission_files (
    id            UUID PRIMARY KEY,
    submission_id UUID NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
    asset_id      UUID NOT NULL REFERENCES assets(id),
    sort_order    INT NOT NULL DEFAULT 1,
    caption       TEXT NOT NULL DEFAULT '',
    send_as       TEXT NOT NULL DEFAULT 'document' CHECK (send_as IN ('document', 'media')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS reviews (
    id            UUID PRIMARY KEY,
    order_id      UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    submission_id UUID NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
    reviewer_id   UUID NOT NULL REFERENCES users(id),
    decision      TEXT NOT NULL CHECK (decision IN ('approved', 'revision_requested')),
    notes         TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS deliveries (
    id                 UUID PRIMARY KEY,
    order_id           UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    submission_id      UUID NOT NULL REFERENCES submissions(id),
    submission_file_id UUID NOT NULL REFERENCES submission_files(id),
    recipient_jid      TEXT NOT NULL,
    sort_order         INT NOT NULL DEFAULT 1,
    status             TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sending', 'sent_gateway', 'delivered', 'failed', 'needs_reconciliation', 'cancelled')),
    gateway_message_id TEXT,
    attempts           INT NOT NULL DEFAULT 0,
    last_error         TEXT NOT NULL DEFAULT '',
    sent_at            TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (order_id, submission_id, submission_file_id, recipient_jid)
);

CREATE TABLE IF NOT EXISTS invoices (
    id                  UUID PRIMARY KEY,
    order_id            UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    quote_version_id    UUID REFERENCES quote_versions(id),
    invoice_code        TEXT NOT NULL UNIQUE,
    invoice_type        TEXT NOT NULL CHECK (invoice_type IN ('dp', 'full', 'settlement', 'addon')),
    amount              BIGINT NOT NULL CHECK (amount > 0),
    currency            TEXT NOT NULL DEFAULT 'IDR',
    status              TEXT NOT NULL DEFAULT 'created' CHECK (status IN ('created', 'pending', 'paid', 'expired', 'failed', 'cancelled')),
    provider            TEXT NOT NULL DEFAULT 'simulator',
    provider_invoice_id TEXT,
    payment_url         TEXT NOT NULL DEFAULT '',
    expires_at          TIMESTAMPTZ,
    paid_at             TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_invoices_order ON invoices(order_id, created_at DESC);

CREATE TABLE IF NOT EXISTS provider_events (
    id                UUID PRIMARY KEY,
    provider          TEXT NOT NULL,
    provider_event_id TEXT NOT NULL,
    provider_tx_ref   TEXT NOT NULL DEFAULT '',
    event_type        TEXT NOT NULL,
    payload           JSONB NOT NULL DEFAULT '{}'::jsonb,
    processing_status TEXT NOT NULL DEFAULT 'received',
    error_message     TEXT NOT NULL DEFAULT '',
    received_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    processed_at      TIMESTAMPTZ,
    UNIQUE (provider, provider_event_id)
);

CREATE TABLE IF NOT EXISTS payments (
    id              UUID PRIMARY KEY,
    invoice_id      UUID REFERENCES invoices(id),
    order_id        UUID NOT NULL REFERENCES orders(id),
    provider        TEXT NOT NULL,
    provider_tx_ref TEXT NOT NULL,
    amount          BIGINT NOT NULL CHECK (amount >= 0),
    currency        TEXT NOT NULL DEFAULT 'IDR',
    status          TEXT NOT NULL CHECK (status IN ('verified', 'underpaid', 'overpaid', 'needs_reconciliation', 'failed')),
    paid_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider, provider_tx_ref)
);

CREATE TABLE IF NOT EXISTS allocations (
    id               UUID PRIMARY KEY,
    payment_id       UUID NOT NULL UNIQUE REFERENCES payments(id),
    order_id         UUID NOT NULL REFERENCES orders(id),
    invoice_id       UUID REFERENCES invoices(id),
    allocated_amount BIGINT NOT NULL CHECK (allocated_amount >= 0),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS refunds (
    id             UUID PRIMARY KEY,
    order_id       UUID NOT NULL REFERENCES orders(id),
    payment_id     UUID NOT NULL REFERENCES payments(id),
    amount         BIGINT NOT NULL CHECK (amount > 0),
    reason         TEXT NOT NULL,
    actor_id       UUID REFERENCES users(id),
    gateway_status TEXT NOT NULL DEFAULT 'recorded',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS referral_codes (
    id           UUID PRIMARY KEY,
    affiliate_id UUID NOT NULL REFERENCES affiliate_accounts(id) ON DELETE CASCADE,
    code         TEXT NOT NULL UNIQUE,
    is_active    BOOLEAN NOT NULL DEFAULT TRUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS commission_rules (
    id                      UUID PRIMARY KEY,
    version                 INT NOT NULL UNIQUE,
    customer_discount_type  TEXT NOT NULL DEFAULT 'fixed' CHECK (customer_discount_type IN ('fixed', 'percent')),
    customer_discount_value BIGINT NOT NULL DEFAULT 0 CHECK (customer_discount_value >= 0),
    first_order_rate_bps    INT NOT NULL DEFAULT 1000 CHECK (first_order_rate_bps >= 0),
    first_order_cap         BIGINT NOT NULL DEFAULT 50000 CHECK (first_order_cap >= 0),
    repeat_order_rate_bps   INT NOT NULL DEFAULT 500 CHECK (repeat_order_rate_bps >= 0),
    repeat_order_cap        BIGINT NOT NULL DEFAULT 25000 CHECK (repeat_order_cap >= 0),
    basis                   TEXT NOT NULL DEFAULT 'after_discount' CHECK (basis IN ('before_discount', 'after_discount')),
    min_withdrawal          BIGINT NOT NULL DEFAULT 50000 CHECK (min_withdrawal >= 0),
    point_conversion_rate   INT NOT NULL DEFAULT 1 CHECK (point_conversion_rate > 0),
    payout_eta_days         INT NOT NULL DEFAULT 2 CHECK (payout_eta_days > 0),
    is_active               BOOLEAN NOT NULL DEFAULT TRUE,
    created_by              UUID REFERENCES users(id),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS customer_attributions (
    id               UUID PRIMARY KEY,
    customer_id      UUID NOT NULL UNIQUE REFERENCES customers(id) ON DELETE CASCADE,
    affiliate_id     UUID NOT NULL REFERENCES affiliate_accounts(id),
    referral_code_id UUID REFERENCES referral_codes(id),
    first_source     TEXT NOT NULL DEFAULT 'referral',
    conflict_status  TEXT NOT NULL DEFAULT 'none' CHECK (conflict_status IN ('none', 'pending_review', 'resolved')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS commissions (
    id                   UUID PRIMARY KEY,
    order_id             UUID NOT NULL UNIQUE REFERENCES orders(id),
    affiliate_id         UUID NOT NULL REFERENCES affiliate_accounts(id),
    rule_id              UUID REFERENCES commission_rules(id),
    order_classification TEXT NOT NULL CHECK (order_classification IN ('first', 'repeat')),
    basis_amount         BIGINT NOT NULL CHECK (basis_amount >= 0),
    rate_bps             INT NOT NULL CHECK (rate_bps >= 0),
    cap_amount           BIGINT NOT NULL CHECK (cap_amount >= 0),
    computed_amount      BIGINT NOT NULL CHECK (computed_amount >= 0),
    status               TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'available', 'adjusted', 'reversed')),
    decision_seq         BIGINT NOT NULL DEFAULT 1,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS wallet_entries (
    id            UUID PRIMARY KEY,
    affiliate_id  UUID NOT NULL REFERENCES affiliate_accounts(id),
    order_id      UUID REFERENCES orders(id),
    commission_id UUID REFERENCES commissions(id),
    withdrawal_id UUID,
    bucket        TEXT NOT NULL CHECK (bucket IN ('pending', 'available', 'locked', 'paid_out')),
    delta_amount  BIGINT NOT NULL,
    entry_type    TEXT NOT NULL,
    reason        TEXT NOT NULL DEFAULT '',
    created_by    UUID REFERENCES users(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_wallet_entries_affiliate ON wallet_entries(affiliate_id, created_at DESC);

CREATE TABLE IF NOT EXISTS withdrawals (
    id                      UUID PRIMARY KEY,
    affiliate_id            UUID NOT NULL REFERENCES affiliate_accounts(id),
    idempotency_key         TEXT NOT NULL UNIQUE,
    amount                  BIGINT NOT NULL CHECK (amount > 0),
    status                  TEXT NOT NULL DEFAULT 'requested' CHECK (status IN ('requested', 'processing', 'succeeded', 'rejected')),
    estimated_complete_at   TIMESTAMPTZ NOT NULL,
    bank_name_snapshot      TEXT NOT NULL,
    account_number_snapshot TEXT NOT NULL,
    account_holder_snapshot TEXT NOT NULL,
    transfer_ref            TEXT NOT NULL DEFAULT '',
    proof_asset_id          UUID REFERENCES assets(id),
    rejection_reason        TEXT NOT NULL DEFAULT '',
    processed_by            UUID REFERENCES users(id),
    processed_at            TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS schedules (
    id            UUID PRIMARY KEY,
    customer_id   UUID REFERENCES customers(id),
    order_id      UUID REFERENCES orders(id),
    schedule_type TEXT NOT NULL,
    payload       JSONB NOT NULL DEFAULT '{}'::jsonb,
    run_at        TIMESTAMPTZ NOT NULL,
    recurrence    TEXT NOT NULL DEFAULT 'once',
    timezone      TEXT NOT NULL DEFAULT 'Asia/Jakarta',
    status        TEXT NOT NULL DEFAULT 'scheduled' CHECK (status IN ('scheduled', 'sent', 'cancelled', 'missed', 'failed')),
    cancel_reason TEXT NOT NULL DEFAULT '',
    created_by    UUID REFERENCES users(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_schedules_due ON schedules(status, run_at) WHERE status = 'scheduled';

CREATE TABLE IF NOT EXISTS notifications (
    id          UUID PRIMARY KEY,
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title       TEXT NOT NULL,
    body        TEXT NOT NULL,
    category    TEXT NOT NULL DEFAULT 'info',
    object_type TEXT NOT NULL DEFAULT '',
    object_id   TEXT NOT NULL DEFAULT '',
    is_read     BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_notifications_user_unread ON notifications(user_id, is_read, created_at DESC);

CREATE TABLE IF NOT EXISTS app_settings (
    key        TEXT PRIMARY KEY,
    value      JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_by UUID REFERENCES users(id),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
