-- 0043_app_guide_messages.sql
-- Menyimpan riwayat chat AI Guide per pengguna secara permanen agar tidak hilang saat drawer ditutup.
-- 100% idempoten.

CREATE TABLE IF NOT EXISTS app_guide_messages (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
    content TEXT NOT NULL,
    source TEXT NOT NULL DEFAULT 'ai_live',
    suggested_routes JSONB NOT NULL DEFAULT '[]'::jsonb,
    follow_up_questions JSONB NOT NULL DEFAULT '[]'::jsonb,
    model_id TEXT NOT NULL DEFAULT '',
    tokens_in INT NOT NULL DEFAULT 0,
    tokens_out INT NOT NULL DEFAULT 0,
    cost_idr BIGINT NOT NULL DEFAULT 0,
    current_path TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_app_guide_messages_user_created
    ON app_guide_messages (user_id, created_at ASC);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pingapp') THEN
        ALTER TABLE public.app_guide_messages OWNER TO pingapp;
        GRANT ALL ON TABLE public.app_guide_messages TO pingapp;
    END IF;
END $$;
