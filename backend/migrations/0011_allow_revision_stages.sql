ALTER TABLE orders DROP CONSTRAINT IF EXISTS orders_agent_stage_check;
ALTER TABLE orders ADD CONSTRAINT orders_agent_stage_check CHECK (
    agent_stage IS NULL OR agent_stage = ANY (ARRAY[
        'SAPAAN_AWAL'::text,
        'MENUNGGU_FORM'::text,
        'VALIDASI_FORM'::text,
        'GALI_KEBUTUHAN'::text,
        'MENUNGGU_SETUJU_DP'::text,
        'MENUNGGU_BAYAR_DP'::text,
        'MENUNGGU_VERIFIKASI_OWNER'::text,
        'DIPROSES'::text,
        'MENUNGGU_DETAIL_REVISI'::text,
        'MENUNGGU_ACC_REVISI'::text
    ])
);

ALTER TABLE revision_approval_requests ADD COLUMN IF NOT EXISTS reject_reason TEXT NOT NULL DEFAULT '';
