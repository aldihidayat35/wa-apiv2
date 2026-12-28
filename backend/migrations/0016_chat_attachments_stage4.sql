-- 0016_chat_attachments_stage4.sql
-- Tahap 4: Pemahaman fungsi file dalam chat WhatsApp, status pemrosesan, indeks per halaman/bagian,
-- cache per (brand_id, customer_id, sha256, extraction_version), dan telemetri token/halaman.

CREATE TABLE IF NOT EXISTS chat_attachments (
    id                 UUID PRIMARY KEY,
    brand_id           UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    device_id          TEXT NOT NULL,
    conversation_id    UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    customer_id        UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    message_id         UUID REFERENCES messages(id) ON DELETE SET NULL,
    gateway_message_id TEXT NOT NULL,
    quoted_gateway_id  TEXT NOT NULL DEFAULT '',
    media_type         TEXT NOT NULL DEFAULT 'document',
    filename           TEXT NOT NULL DEFAULT '',
    mime_type          TEXT NOT NULL DEFAULT '',
    detected_kind      TEXT NOT NULL DEFAULT '',
    size_bytes         BIGINT NOT NULL DEFAULT 0,
    sha256             TEXT NOT NULL DEFAULT '',
    extraction_version INT NOT NULL DEFAULT 1,
    source_path        TEXT NOT NULL DEFAULT '',
    caption            TEXT NOT NULL DEFAULT '',
    processing_status  TEXT NOT NULL DEFAULT 'received'
        CHECK (processing_status IN ('received', 'reading', 'partial', 'complete', 'failed')),
    processing_error   TEXT NOT NULL DEFAULT '',
    page_count         INT NOT NULL DEFAULT 0,
    word_count         INT NOT NULL DEFAULT 0,
    has_images         BOOLEAN NOT NULL DEFAULT FALSE,
    has_tables         BOOLEAN NOT NULL DEFAULT FALSE,
    has_comments       BOOLEAN NOT NULL DEFAULT FALSE,
    unreadable_pages   JSONB NOT NULL DEFAULT '[]'::jsonb,
    section_index      JSONB NOT NULL DEFAULT '[]'::jsonb,
    extracted_pages    JSONB NOT NULL DEFAULT '[]'::jsonb,
    comments_text      TEXT NOT NULL DEFAULT '',
    inferred_role      TEXT NOT NULL DEFAULT 'unclear',
    role_reason        TEXT NOT NULL DEFAULT '',
    linked_order_id    UUID REFERENCES orders(id) ON DELETE SET NULL,
    injection_detected BOOLEAN NOT NULL DEFAULT FALSE,
    received_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    processed_at       TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (device_id, gateway_message_id)
);

CREATE INDEX IF NOT EXISTS idx_chat_attachments_conv_recent
    ON chat_attachments (conversation_id, received_at DESC);

CREATE INDEX IF NOT EXISTS idx_chat_attachments_hash_cache
    ON chat_attachments (brand_id, customer_id, sha256, extraction_version)
    WHERE sha256 <> '' AND processing_status IN ('complete', 'partial');

CREATE TABLE IF NOT EXISTS attachment_extraction_metrics (
    id                  UUID PRIMARY KEY,
    brand_id            UUID NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
    conversation_id     UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    attachment_id       UUID REFERENCES chat_attachments(id) ON DELETE CASCADE,
    pages_extracted     INT NOT NULL DEFAULT 0,
    pages_sent_to_model INT NOT NULL DEFAULT 0,
    cache_reused        BOOLEAN NOT NULL DEFAULT FALSE,
    ai_calls            INT NOT NULL DEFAULT 0,
    tokens_in           INT NOT NULL DEFAULT 0,
    tokens_out          INT NOT NULL DEFAULT 0,
    extraction_ms       BIGINT NOT NULL DEFAULT 0,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_attachment_metrics_conv
    ON attachment_extraction_metrics (conversation_id, created_at DESC);
