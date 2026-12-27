-- 0005_template_packages_and_media.sql
-- Paket template per sesi WhatsApp, deskripsi template, dan metadata lampiran gambar WebP

CREATE TABLE IF NOT EXISTS template_packages (
    id          UUID PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    is_default  BOOLEAN NOT NULL DEFAULT FALSE,
    is_active   BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO template_packages (id, name, description, is_default, is_active)
VALUES ('00000000-0000-4000-8000-000000000001', 'Umum / Default', 'Paket template bawaan untuk semua sesi WhatsApp.', TRUE, TRUE)
ON CONFLICT (id) DO NOTHING;

ALTER TABLE templates
    ADD COLUMN IF NOT EXISTS package_id UUID REFERENCES template_packages(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS media_storage_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS media_filename TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS media_mimetype TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS media_size_bytes BIGINT NOT NULL DEFAULT 0;

UPDATE templates
SET package_id = '00000000-0000-4000-8000-000000000001'
WHERE package_id IS NULL;

CREATE INDEX IF NOT EXISTS idx_templates_package ON templates(package_id, is_active, code);

CREATE TABLE IF NOT EXISTS session_template_packages (
    device_id  TEXT PRIMARY KEY,
    package_id UUID NOT NULL REFERENCES template_packages(id) ON DELETE CASCADE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
