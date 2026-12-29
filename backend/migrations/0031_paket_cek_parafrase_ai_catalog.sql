-- 0031_paket_cek_parafrase_ai_catalog.sql
-- Tambah 3 layanan katalog baru:
--   1. Paket Cek Turnitin + Cek AI (CEK-PAKET-TA): Rp20.000 / dokumen
--   2. Paket Parafrase Turnitin + Parafrase AI (PRF-PAKET-TA): Rp125.000 / dokumen
--   3. Parafrase AI (Target < 20%) (PRF-AI-20): Rp75.000 / dokumen
-- Beserta Knowledge Base & 3 Q&A kurasi untuk AI JOkiin35.
-- 100% idempoten.

INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000228'::uuid,
    b.id,
    'CEK-PAKET-TA',
    'Paket Cek Turnitin + Cek AI',
    'Pengecekan Plagiasi & AI',
    'cek_plagiasi',
    'dokumen',
    20000,
    1,
    0,
    TRUE,
    TRUE,
    'Paket hemat cek plagiasi Turnitin sekaligus cek deteksi AI (GPTZero) dalam satu order: Rp20.000/dokumen (pembayaran lunas di awal).',
    '{
      "required_fields": [
        {
          "key": "file_dokumen",
          "label": "File Dokumen",
          "aliases": ["file", "dokumen", "pdf", "docx", "word"],
          "required": true
        }
      ],
      "optional_fields": [
        "Catatan khusus (no-repository / exclude bibliografi)"
      ]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'CEK-PAKET-TA'
         OR s.id = '00000000-0000-4000-8000-000000000228'::uuid
  )
ON CONFLICT DO NOTHING;

INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000229'::uuid,
    b.id,
    'PRF-PAKET-TA',
    'Paket Parafrase Turnitin + Parafrase AI',
    'Jasa Parafrase (Turnitin)',
    'parafrase',
    'dokumen',
    125000,
    3,
    1,
    TRUE,
    TRUE,
    'Paket lengkap parafrase untuk menurunkan persentase plagiasi Turnitin sekaligus menurunkan skor deteksi AI: Rp125.000/dokumen.',
    '{
      "required_fields": [
        {
          "key": "file_dokumen",
          "label": "File Dokumen",
          "aliases": ["file", "dokumen", "pdf", "docx", "word"],
          "required": true
        },
        {
          "key": "deadline",
          "label": "Deadline",
          "aliases": ["deadline", "tenggat", "batas waktu", "kapan"],
          "required": true
        }
      ],
      "optional_fields": [
        "Target persentase Turnitin & AI",
        "Catatan khusus bagian yang tidak boleh diubah"
      ]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'PRF-PAKET-TA'
         OR s.id = '00000000-0000-4000-8000-000000000229'::uuid
  )
ON CONFLICT DO NOTHING;

INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000230'::uuid,
    b.id,
    'PRF-AI-20',
    'Parafrase AI (Target < 20%)',
    'Jasa Parafrase (Turnitin)',
    'parafrase',
    'dokumen',
    75000,
    2,
    1,
    TRUE,
    TRUE,
    'Jasa parafrase / humanize naskah untuk menurunkan deteksi AI ke di bawah 20%: Rp75.000/dokumen.',
    '{
      "required_fields": [
        {
          "key": "file_dokumen",
          "label": "File Dokumen",
          "aliases": ["file", "dokumen", "pdf", "docx", "word"],
          "required": true
        },
        {
          "key": "deadline",
          "label": "Deadline",
          "aliases": ["deadline", "tenggat", "batas waktu", "kapan"],
          "required": true
        }
      ],
      "optional_fields": [
        "Hasil cek AI saat ini (jika ada)",
        "Catatan khusus istilah/kutipan yang dipertahankan"
      ]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'PRF-AI-20'
         OR s.id = '00000000-0000-4000-8000-000000000230'::uuid
  )
ON CONFLICT DO NOTHING;

INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-katalog-paket-cek-parafrase-ai')::uuid,
    a.id,
    'Katalog: Paket Cek Turnitin+AI, Parafrase AI & Paket Parafrase Lengkap',
    'katalog',
    ARRAY['paket cek turnitin','cek turnitin dan cek ai','cek turnitin + ai','parafrase ai','parafase ai','menurunkan ai','turunkan ai','humanize','paket parafrase','parafase turnitin dan ai','20000','75000','125000'],
    E'Layanan Paket Cek & Parafrase AI terbaru:\n- Paket Cek Turnitin + Cek AI (CEK-PAKET-TA): Rp20.000 / dokumen. Lebih hemat dibanding pesan terpisah (Turnitin Rp10.000 + Cek AI GPTZero Rp12.000 = Rp22.000). Pembayaran lunas di awal.\n- Jasa Parafrase AI Target < 20% (PRF-AI-20): Rp75.000 / dokumen. Untuk menurunkan skor deteksi AI (humanize) ke di bawah 20%.\n- Paket Parafrase Turnitin + Parafrase AI (PRF-PAKET-TA): Rp125.000 / dokumen. Menurunkan persentase plagiasi Turnitin sekaligus menurunkan skor deteksi AI dalam satu paket (lebih hemat dibanding pesan terpisah Rp65.000 + Rp75.000 = Rp140.000).\n- Jangan campur dengan satuan:\n  1. Cek Turnitin saja = Rp10.000.\n  2. Cek AI (GPTZero) saja = Rp12.000.\n  3. Parafrase Turnitin saja (<20%) = Rp65.000.',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('Katalog: Paket Cek Turnitin+AI, Parafrase AI & Paket Parafrase Lengkap')
  )
ON CONFLICT DO NOTHING;

WITH seed_pkg_qa(key_slug, user_message, ideal_reply, notes) AS (
    VALUES
    ('paket_cek_turnitin_ai',
     'Kak ada paket cek turnitin sekalian cek AI nggak? Berapa harganya?',
     'Ada Kak 😊 Paket Cek Turnitin + Cek AI harganya Rp20.000/dokumen (lebih hemat dibanding pisah Rp22.000), pembayarannya lunas di awal. Boleh langsung kirim file dokumennya ya Kak.',
     'Katalog: Paket Cek Turnitin + Cek AI Rp20.000'),
    ('paket_parafrase_turnitin_ai',
     'Kalau paket parafrase Turnitin sekaligus nurunin deteksi AI kena berapa kak?',
     'Untuk Paket Parafrase Turnitin + Parafrase AI harganya Rp125.000/dokumen Kak (lebih hemat dibanding terpisah Rp140.000), sudah termasuk free revisi 1x. Boleh kirim file dan deadlinenya ya Kak?',
     'Katalog: Paket Parafrase Turnitin + AI Rp125.000'),
    ('parafrase_ai_20',
     'Kak jasa parafrase AI supaya di bawah 20% berapa?',
     'Untuk Jasa Parafrase AI target di bawah 20% harganya Rp75.000/dokumen Kak, sudah free revisi 1x. Boleh kirim file sama deadlinenya ya Kak?',
     'Katalog: Parafrase AI target <20% Rp75.000')
)
INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':pkg-ai-qa:' || q.key_slug)::uuid,
    a.id,
    NULL,
    q.user_message,
    q.ideal_reply,
    q.notes,
    'paket_cek_parafrase_ai',
    TRUE
FROM ai_agents a
CROSS JOIN seed_pkg_qa q
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id AND LOWER(ex.user_message) = LOWER(q.user_message)
  )
ON CONFLICT DO NOTHING;
