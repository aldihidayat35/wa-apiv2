-- 0025_referensi_jurnal_skripsi_catalog.sql
-- Tambah katalog layanan Pencarian Referensi Jurnal / Skripsi:
--   - Di bawah 20 referensi: Rp2.000 / referensi (TKT-REF-S)
--   - Mulai 20 referensi ke atas: Rp1.500 / referensi (TKT-REF-L)
-- Beserta Knowledge Base & 2 Q&A ringkas natural AI JOkiin35.
-- 100% idempoten.

INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000226'::uuid,
    b.id,
    'TKT-REF-S',
    'Pencarian Referensi Jurnal / Skripsi (< 20 Referensi)',
    'Tugas & Karya Tulis',
    'referensi',
    'referensi',
    2000,
    1,
    1,
    TRUE,
    TRUE,
    'Pencarian referensi jurnal ilmiah atau skripsi untuk jumlah di bawah 20 referensi: Rp2.000/referensi.',
    '{
      "optional_fields": [
        "Rentang Tahun Terbit (mis. 5 tahun terakhir)",
        "Sumber / Indeks (SINTA, Scopus, Google Scholar)",
        "Bahasa (Indonesia / Inggris)",
        "Deadline"
      ],
      "required_fields": [
        {
          "key": "topik",
          "label": "Topik / Judul Penelitian",
          "aliases": ["topik", "judul", "tema"],
          "required": true
        },
        {
          "key": "jumlah_referensi",
          "label": "Jumlah Referensi",
          "aliases": ["jumlah", "jumlah referensi", "banyaknya"],
          "required": true
        }
      ]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'TKT-REF-S'
         OR s.id = '00000000-0000-4000-8000-000000000226'::uuid
  )
ON CONFLICT DO NOTHING;

INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000227'::uuid,
    b.id,
    'TKT-REF-L',
    'Pencarian Referensi Jurnal / Skripsi (≥ 20 Referensi)',
    'Tugas & Karya Tulis',
    'referensi',
    'referensi',
    1500,
    2,
    1,
    TRUE,
    TRUE,
    'Pencarian referensi jurnal ilmiah atau skripsi mulai 20 referensi ke atas: tarif hemat Rp1.500/referensi.',
    '{
      "optional_fields": [
        "Rentang Tahun Terbit (mis. 5 tahun terakhir)",
        "Sumber / Indeks (SINTA, Scopus, Google Scholar)",
        "Bahasa (Indonesia / Inggris)",
        "Deadline"
      ],
      "required_fields": [
        {
          "key": "topik",
          "label": "Topik / Judul Penelitian",
          "aliases": ["topik", "judul", "tema"],
          "required": true
        },
        {
          "key": "jumlah_referensi",
          "label": "Jumlah Referensi",
          "aliases": ["jumlah", "jumlah referensi", "banyaknya"],
          "required": true
        }
      ]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'TKT-REF-L'
         OR s.id = '00000000-0000-4000-8000-000000000227'::uuid
  )
ON CONFLICT DO NOTHING;

INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-katalog-referensi')::uuid,
    a.id,
    'Katalog: Pencarian Referensi Jurnal & Skripsi',
    'katalog',
    ARRAY['referensi','cari referensi','pencarian referensi','referensi jurnal','referensi skripsi','sumber jurnal','daftar pustaka','20 referensi','1500','2000'],
    E'Layanan Pencarian Referensi Jurnal & Skripsi:\n- Di bawah 20 referensi (TKT-REF-S): Rp2.000 / referensi. Contoh: 10 referensi = Rp20.000, 15 referensi = Rp30.000.\n- Mulai 20 referensi ke atas (TKT-REF-L): tarif hemat Rp1.500 / referensi. Contoh: 20 referensi = Rp30.000, 25 referensi = Rp37.500, 30 referensi = Rp45.000.\n- Data yang ditanyakan: topik/judul penelitian, jumlah referensi, rentang tahun terbit (mis. 5 tahun terakhir), sumber/indeks (SINTA, Scopus, Google Scholar), bahasa, dan deadline.\n- PENTING — Bedakan dari jasa jurnal lain:\n  1. Pencarian Referensi Jurnal/Skripsi (Rp2.000 atau Rp1.500/referensi): mencarikan daftar sumber referensi jurnal/skripsi.\n  2. Review Jurnal / CJR (Rp35.000/jurnal): me-review jurnal yang sudah ada.\n  3. Pembuatan Jurnal / Artikel (Rp65.000/paket): menulis naskah jurnal atau artikel baru.',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('Katalog: Pencarian Referensi Jurnal & Skripsi')
  )
ON CONFLICT DO NOTHING;

WITH seed_ref_qa(key_slug, user_message, ideal_reply, notes) AS (
    VALUES
    ('sop_cari_referensi',
     'Kak bisa jasa pencarian referensi jurnal atau referensi skripsi nggak? Berapa harganya?',
     'Bisa banget Kak. Di bawah 20 referensi Rp2.000/referensi, kalau 20 referensi ke atas lebih hemat Rp1.500/referensi. Butuh berapa referensi dan topiknya apa ya Kak?',
     'Katalog: tarif pencarian referensi <20 vs >=20'),
    ('sop_cari_referensi_25',
     'Kalau cari 25 referensi jurnal buat skripsi kena berapa kak?',
     'Karena 25 referensi masuk tarif hemat Rp1.500/referensi, totalnya Rp37.500 ya Kak. Boleh info topik, rentang tahun (misal 5 tahun terakhir), sama deadlinenya?',
     'Katalog: contoh hitung 25 referensi = Rp37.500')
)
INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':sop15-qa:' || q.key_slug)::uuid,
    a.id,
    NULL,
    q.user_message,
    q.ideal_reply,
    q.notes,
    'sop_15_services',
    TRUE
FROM ai_agents a
CROSS JOIN seed_ref_qa q
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id AND LOWER(ex.user_message) = LOWER(q.user_message)
  )
ON CONFLICT DO NOTHING;
