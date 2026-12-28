-- 0026_flexible_pricing_owner_quote.sql
-- Harga Fleksibel (is_fixed_price = FALSE) dengan verifikasi harga fix & DP ke Owner sebelum deal:
--   1. Tambah stage 'MENUNGGU_HARGA_OWNER' pada orders_agent_stage_check
--   2. Pastikan VID-EDIT, DES-GRAFIS, dan DES-3D bertanda is_fixed_price = FALSE
--   3. Tambah KB & perbarui Q&A agar AI wajib cek harga fix & DP ke tim/owner sebelum deal
-- 100% idempoten.

ALTER TABLE orders DROP CONSTRAINT IF EXISTS orders_agent_stage_check;
ALTER TABLE orders ADD CONSTRAINT orders_agent_stage_check CHECK (
    agent_stage IS NULL OR agent_stage = ANY (ARRAY[
        'SAPAAN_AWAL'::text,
        'MENUNGGU_FORM'::text,
        'VALIDASI_FORM'::text,
        'GALI_KEBUTUHAN'::text,
        'MENUNGGU_HARGA_OWNER'::text,
        'MENUNGGU_SETUJU_DP'::text,
        'MENUNGGU_BAYAR_DP'::text,
        'MENUNGGU_VERIFIKASI_OWNER'::text,
        'DIPROSES'::text,
        'MENUNGGU_DETAIL_REVISI'::text,
        'MENUNGGU_ACC_REVISI'::text
    ])
);

UPDATE services
SET is_fixed_price = FALSE,
    description = CASE
        WHEN UPPER(code) = 'VID-EDIT' THEN 'Adobe Flash, Adobe Animate, Canva, dll. Mulai dari Rp50.000 (harga fleksibel — diverifikasi tim sebelum DP).'
        WHEN UPPER(code) = 'DES-GRAFIS' THEN 'Layanan desain grafis, mulai dari Rp50.000 (harga fleksibel — diverifikasi tim sebelum DP).'
        WHEN UPPER(code) = 'DES-3D' THEN '3D modeling menggunakan aplikasi apapun, mulai dari Rp50.000 (harga fleksibel — diverifikasi tim sebelum DP).'
        ELSE description
    END,
    updated_at = NOW()
WHERE brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND UPPER(code) IN ('VID-EDIT', 'DES-GRAFIS', 'DES-3D');

INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-harga-fleksibel')::uuid,
    a.id,
    'Kebijakan Harga Fleksibel (Video Editing, Desain Grafis, 3D Modeling, dll.)',
    'kebijakan',
    ARRAY['harga fleksibel','mulai dari','video editing','desain grafis','3d modeling','pemodelan 3d','poster','editing video','verifikasi harga','harga fix','owner','tim'],
    E'Aturan Harga Fleksibel (is_fixed_price = false, mis. Video Editing, Desain Grafis, 3D Modeling):\n1. Angka di katalog (mis. "mulai Rp50.000") BUKAN harga final.\n2. Kumpulkan dulu detail kebutuhan klien (konsep, aplikasi, durasi/ukuran, referensi, dan deadline).\n3. Setelah detail lengkap, JANGAN langsung menawarkan DP dari angka "mulai dari". Sampaikan dengan ramah: "Siap Kak, detailnya sudah kami catat, sebentar kami cek biayanya ke tim ya."\n4. Sistem akan meneruskan brief ke WA internal tim/owner untuk menentukan harga fix dan DP.\n5. Begitu tim membalas harga fix (dan DP, atau otomatis 20–30% bila tim hanya menyebut harga total), harga yang tercatat di pesanan otomatis memakai harga fix tersebut dan baru dilanjutkan ke penawaran DP/QRIS.',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('Kebijakan Harga Fleksibel (Video Editing, Desain Grafis, 3D Modeling, dll.)')
  )
ON CONFLICT DO NOTHING;

WITH flex_qa(user_message, ideal_reply) AS (
    VALUES
    ('Kak jasa video editing pakai Adobe Animate atau Canva berapa harganya?',
     'Bisa Kak, video editing mulai Rp50.000 ya (harga fleksibel). Kirim konsep, aplikasi, sama deadlinenya dulu biar dicek harga fix-nya sama tim.'),
    ('Kak bisa desain poster atau infografis nggak? Mulai berapa?',
     'Bisa Kak, desain grafis mulai Rp50.000 ya (harga fleksibel). Kirim ukuran, materi, sama referensi desainnya dulu biar dicek harga fix-nya sama tim.'),
    ('Kak terima jasa 3D modeling nggak? Pakai Blender atau SketchUp?',
     'Bisa Kak, 3D modeling mulai Rp50.000 ya (harga fleksibel). Kirim detail objek, aplikasi, referensi, sama deadlinenya dulu biar dicek harga fix-nya sama tim.')
)
UPDATE ai_training_examples ex
SET ideal_reply = q.ideal_reply,
    updated_at = NOW()
FROM ai_agents a, flex_qa q
WHERE ex.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND LOWER(ex.user_message) = LOWER(q.user_message)
  AND ex.ideal_reply IS DISTINCT FROM q.ideal_reply;
