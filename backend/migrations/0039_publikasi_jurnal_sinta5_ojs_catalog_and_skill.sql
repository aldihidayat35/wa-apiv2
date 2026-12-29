-- 0039_publikasi_jurnal_sinta5_ojs_catalog_and_skill.sql
-- Tambah 4 katalog Publikasi Jurnal (brand JOkiin35):
--   1. PUB-OJS          : Publikasi Jurnal OJS (Rp125.000, DP fix Rp50.000, sisa setelah LOA terbit)
--   2. PUB-OJS-LAY      : Publikasi Jurnal OJS + Layouting (Rp150.000, DP fix Rp50.000, sisa setelah LOA terbit)
--   3. PUB-SINTA5-FULL  : Publikasi Jurnal Sinta 5 (Full Service) (Rp550.000, DP fix Rp200.000, sisa Rp350.000 setelah LOA siap)
--   4. PUB-SINTA5-ART   : Publikasi Jurnal Sinta 5 (Artikel Sudah Ada) (Rp500.000, DP fix Rp200.000, sisa Rp300.000 setelah LOA siap)
-- Beserta AI Skill baru, Knowledge Base, 4 contoh Q&A, dan pembersihan konflik aturan lama Sinta/LoA.
-- 100% idempoten.

-- 1. Publikasi Jurnal OJS (Rp125.000, DP fix Rp50.000)
INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000231'::uuid,
    b.id,
    'PUB-OJS',
    'Publikasi Jurnal OJS',
    'Publikasi Jurnal',
    'publikasi_jurnal',
    'artikel',
    125000,
    3,
    1,
    TRUE,
    TRUE,
    'Publikasi Jurnal OJS (tanpa layouting). DP tetap Rp50.000, pelunasan Rp75.000 setelah LOA terbit. Estimasi LOA 1–2 hari, publikasi hari ke-3.',
    '{
      "fixed_dp": 50000,
      "required_fields": [
        {
          "key": "bidang_jurusan",
          "label": "Bidang/Jurusan",
          "aliases": ["bidang", "jurusan", "prodi", "fakultas"],
          "required": true
        },
        {
          "key": "judul_file_artikel",
          "label": "Judul/File Artikel",
          "aliases": ["judul", "topik", "artikel", "file", "naskah"],
          "required": true
        }
      ],
      "optional_fields": ["Target deadline publikasi"]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'PUB-OJS'
         OR s.id = '00000000-0000-4000-8000-000000000231'::uuid
  )
ON CONFLICT DO NOTHING;

-- 2. Publikasi Jurnal OJS + Layouting (Rp150.000, DP fix Rp50.000)
INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000232'::uuid,
    b.id,
    'PUB-OJS-LAY',
    'Publikasi Jurnal OJS + Layouting',
    'Publikasi Jurnal',
    'publikasi_jurnal',
    'artikel',
    150000,
    3,
    1,
    TRUE,
    TRUE,
    'Publikasi Jurnal OJS lengkap dengan layouting artikel. DP tetap Rp50.000, pelunasan Rp100.000 setelah LOA terbit. Estimasi LOA 1–2 hari, publikasi hari ke-3.',
    '{
      "fixed_dp": 50000,
      "required_fields": [
        {
          "key": "bidang_jurusan",
          "label": "Bidang/Jurusan",
          "aliases": ["bidang", "jurusan", "prodi", "fakultas"],
          "required": true
        },
        {
          "key": "judul_file_artikel",
          "label": "Judul/File Artikel",
          "aliases": ["judul", "topik", "artikel", "file", "naskah"],
          "required": true
        }
      ],
      "optional_fields": ["Target deadline publikasi"]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'PUB-OJS-LAY'
         OR s.id = '00000000-0000-4000-8000-000000000232'::uuid
  )
ON CONFLICT DO NOTHING;

-- 3. Publikasi Jurnal Sinta 5 (Full Service) (Rp550.000, DP fix Rp200.000)
INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000233'::uuid,
    b.id,
    'PUB-SINTA5-FULL',
    'Publikasi Jurnal Sinta 5 (Full Service)',
    'Publikasi Jurnal',
    'publikasi_jurnal',
    'artikel',
    550000,
    14,
    99,
    TRUE,
    TRUE,
    'Terima bersih Publikasi Jurnal Sinta 5 (pembuatan artikel, layouting, revisi, editor, submit — semua diurus admin). DP tetap Rp200.000, pelunasan Rp350.000 setelah LOA siap. Estimasi LOA 3 hari, publikasi paling lama 2 minggu.',
    '{
      "fixed_dp": 200000,
      "required_fields": [
        {
          "key": "bidang_jurusan",
          "label": "Bidang/Jurusan",
          "aliases": ["bidang", "jurusan", "prodi", "fakultas"],
          "required": true
        },
        {
          "key": "topik_judul",
          "label": "Topik/Judul Artikel",
          "aliases": ["judul", "topik", "tema", "artikel"],
          "required": true
        }
      ],
      "optional_fields": ["Nama penulis & afiliasi kampus", "Target deadline"]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'PUB-SINTA5-FULL'
         OR s.id = '00000000-0000-4000-8000-000000000233'::uuid
  )
ON CONFLICT DO NOTHING;

-- 4. Publikasi Jurnal Sinta 5 (Artikel Sudah Ada) (Rp500.000, DP fix Rp200.000)
INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000234'::uuid,
    b.id,
    'PUB-SINTA5-ART',
    'Publikasi Jurnal Sinta 5 (Artikel Sudah Ada)',
    'Publikasi Jurnal',
    'publikasi_jurnal',
    'artikel',
    500000,
    14,
    99,
    TRUE,
    TRUE,
    'Publikasi Jurnal Sinta 5 untuk artikel yang sudah ada (kirim file artikel sebelum/sesudah DP untuk di-layout & submit oleh admin). DP tetap Rp200.000, pelunasan Rp300.000 setelah LOA siap. Estimasi LOA 3 hari, publikasi paling lama 2 minggu.',
    '{
      "fixed_dp": 200000,
      "required_fields": [
        {
          "key": "bidang_jurusan",
          "label": "Bidang/Jurusan",
          "aliases": ["bidang", "jurusan", "prodi", "fakultas"],
          "required": true
        },
        {
          "key": "file_artikel",
          "label": "File Artikel",
          "aliases": ["file", "dokumen", "artikel", "naskah", "word", "docx", "pdf"],
          "required": true
        }
      ],
      "optional_fields": ["Nama penulis & afiliasi kampus", "Target deadline"]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'PUB-SINTA5-ART'
         OR s.id = '00000000-0000-4000-8000-000000000234'::uuid
  )
ON CONFLICT DO NOTHING;

-- 5. AI Skill baru: Publikasi Jurnal (Sinta 5 & OJS) — priority 93 (di atas skill custom 88)
INSERT INTO ai_skills (
    id, agent_id, name, trigger_keywords, instructions, priority, is_active
)
SELECT
    md5(a.id::text || ':skill-publikasi-jurnal-sinta5-ojs')::uuid,
    a.id,
    'Publikasi Jurnal (Sinta 5 & OJS)',
    ARRAY['publikasi','publish','submit jurnal','sinta','sinta 5','sinta5','ojs','loa','layouting jurnal','terbit jurnal','jurnal sinta'],
    E'Alur simpel & to the point untuk layanan Publikasi Jurnal:\n1. Pastikan pilihan paket klien dengan singkat:\n   - OJS: Rp125.000 (atau +Layouting Rp150.000) · DP tetap Rp50.000, sisa setelah LOA terbit · LOA 1–2 hari, publikasi hari ke-3.\n   - Sinta 5: Full Service terima bersih Rp550.000 (pembuatan artikel, layouting, revisi, editor, submit semua diurus admin) atau Artikel Sudah Ada Rp500.000 · DP tetap Rp200.000, sisa setelah LOA siap · LOA 3 hari, publikasi paling lama 2 minggu.\n2. Minta info inti saja secara ringkas: bidang/jurusan + topik/judul (atau file artikel bila sudah ada). Jangan kirim form panjang bertele-tele.\n3. Khusus Sinta 5 artikel sudah ada (Rp500.000), ingatkan klien bahwa file artikel bisa dikirim sebelum atau sesudah DP biar di-layout admin.\n4. Tekankan singkat sistem pembayaran aman: DP tetap dulu (Rp50.000 OJS / Rp200.000 Sinta 5), pelunasan baru setelah LOA siap/terbit.\n5. Kalau klien sudah memilih paket & data inti jelas, langsung arahkan DP tetap (QRIS dikirim otomatis 1 bubble oleh sistem).\n6. Jika klien menanyakan Sinta 1, 2, 3, 4 atau Scopus, sampaikan ramah bahwa level tersebut perlu dicek ketersediaan & biayanya ke tim dulu (eskalasi ke tim, jangan mengarang harga).',
    93,
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_skills sk
      WHERE sk.agent_id = a.id
        AND LOWER(sk.name) = LOWER('Publikasi Jurnal (Sinta 5 & OJS)')
  )
ON CONFLICT DO NOTHING;

-- 6. Knowledge Base: Katalog & SOP Publikasi Jurnal (Sinta 5 & OJS)
INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-publikasi-jurnal-sinta5-ojs')::uuid,
    a.id,
    'Katalog & SOP Publikasi Jurnal (Sinta 5 & OJS)',
    'katalog',
    ARRAY['publikasi jurnal','sinta 5','sinta5','ojs','loa','layouting','full service','dp 200k','dp 50k','submit jurnal'],
    E'Daftar Resmi Layanan Publikasi Jurnal:\n\n1. Publikasi Jurnal OJS (PUB-OJS): Rp125.000\n   - Tanpa layouting.\n   - Pembayaran: DP tetap Rp50.000, pelunasan Rp75.000 setelah LOA terbit.\n   - Estimasi: LOA 1–2 hari, publikasi hari ke-3.\n\n2. Publikasi Jurnal OJS + Layouting (PUB-OJS-LAY): Rp150.000\n   - Sudah termasuk layouting artikel.\n   - Pembayaran: DP tetap Rp50.000, pelunasan Rp100.000 setelah LOA terbit.\n   - Estimasi: LOA 1–2 hari, publikasi hari ke-3.\n\n3. Publikasi Jurnal Sinta 5 Full Service (PUB-SINTA5-FULL): Rp550.000\n   - Terima bersih: pembuatan artikel, layouting, revisi, editor, dan submit semuanya diurus admin.\n   - Pembayaran: DP tetap Rp200.000, pelunasan Rp350.000 setelah LOA siap.\n   - Estimasi: LOA 3 hari, publikasi paling lama 2 minggu.\n\n4. Publikasi Jurnal Sinta 5 Artikel Sudah Ada (PUB-SINTA5-ART): Rp500.000\n   - Klien wajib mengirim file artikel (sebelum atau sesudah DP) untuk di-layout dan disubmit admin.\n   - Pembayaran: DP tetap Rp200.000, pelunasan Rp300.000 setelah LOA siap.\n   - Estimasi: LOA 3 hari, publikasi paling lama 2 minggu.\n\nCatatan: Untuk publikasi Sinta 1–4 atau Scopus, cek ketersediaan & biaya ke tim terlebih dahulu.',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('Katalog & SOP Publikasi Jurnal (Sinta 5 & OJS)')
  )
ON CONFLICT DO NOTHING;

-- 7. Contoh Q&A kurasi (4 skenario inti, to the point & simpel)
INSERT INTO ai_training_examples (id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active)
SELECT
    md5(a.id::text || ':qa-pub-jurnal-tanya-harga')::uuid,
    a.id,
    (SELECT id FROM ai_skills WHERE agent_id = a.id AND LOWER(name) = LOWER('Publikasi Jurnal (Sinta 5 & OJS)') LIMIT 1),
    'Kak ada jasa publikasi jurnal sinta 5 atau ojs? Harganya berapa ya?',
    E'Bisa banget Kak 😊 Ini pilihannya:\n\n1. OJS: Rp125.000 (atau +layouting Rp150.000) · DP Rp50.000\n2. Sinta 5 Full Service (terima bersih): Rp550.000 · DP Rp200.000\n3. Sinta 5 (artikel sudah ada): Rp500.000 · DP Rp200.000\n\nPelunasan baru setelah LOA siap/terbit ya Kak. Mau pilih yang mana dan bidang/jurusannya apa?',
    'Publikasi Jurnal: tanya harga Sinta 5 & OJS ringkas',
    'owner_guidance',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER('Kak ada jasa publikasi jurnal sinta 5 atau ojs? Harganya berapa ya?')
  )
ON CONFLICT DO NOTHING;

INSERT INTO ai_training_examples (id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active)
SELECT
    md5(a.id::text || ':qa-pub-jurnal-estimasi-loa')::uuid,
    a.id,
    (SELECT id FROM ai_skills WHERE agent_id = a.id AND LOWER(name) = LOWER('Publikasi Jurnal (Sinta 5 & OJS)') LIMIT 1),
    'Kalau publikasi jurnal LOA keluar berapa lama ya kak?',
    E'Untuk OJS, LOA estimasi 1–2 hari dan publikasi di hari ke-3 ya Kak. Kalau Sinta 5, LOA estimasi 3 hari dan publikasi paling lama 2 minggu. Pelunasannya baru setelah LOA siap/terbit 😊',
    'Publikasi Jurnal: SLA LOA & terbit OJS vs Sinta 5',
    'owner_guidance',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER('Kalau publikasi jurnal LOA keluar berapa lama ya kak?')
  )
ON CONFLICT DO NOTHING;

INSERT INTO ai_training_examples (id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active)
SELECT
    md5(a.id::text || ':qa-pub-sinta5-artikel-ada')::uuid,
    a.id,
    (SELECT id FROM ai_skills WHERE agent_id = a.id AND LOWER(name) = LOWER('Publikasi Jurnal (Sinta 5 & OJS)') LIMIT 1),
    'Mau publikasi jurnal sinta 5 kak, artikelnya sudah ada',
    'Siap Kak, kalau artikel sudah ada harganya Rp500.000 (DP Rp200.000, sisa Rp300.000 setelah LOA siap). Boleh info bidang/jurusannya dan kirim file artikelnya sebelum atau sesudah DP biar langsung kami layout ya Kak 😊',
    'Publikasi Jurnal Sinta 5 artikel sudah ada',
    'owner_guidance',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER('Mau publikasi jurnal sinta 5 kak, artikelnya sudah ada')
  )
ON CONFLICT DO NOTHING;

INSERT INTO ai_training_examples (id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active)
SELECT
    md5(a.id::text || ':qa-pub-ojs-layout')::uuid,
    a.id,
    (SELECT id FROM ai_skills WHERE agent_id = a.id AND LOWER(name) = LOWER('Publikasi Jurnal (Sinta 5 & OJS)') LIMIT 1),
    'Mau publish jurnal ojs sekalian layouting kak',
    'Siap Kak, untuk OJS + layouting Rp150.000 (DP Rp50.000, sisa Rp100.000 setelah LOA terbit). Estimasi LOA 1–2 hari dan terbit hari ke-3 ya. Boleh info bidang/jurusan serta kirim file artikelnya ya Kak 😊',
    'Publikasi Jurnal OJS + Layouting',
    'owner_guidance',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER('Mau publish jurnal ojs sekalian layouting kak')
  )
ON CONFLICT DO NOTHING;

-- 8. Bersihkan konflik pada skill & KB layanan custom lama (Sinta 5 & OJS kini sudah masuk katalog resmi;
--    hanya Sinta 1–4 & Scopus yang tetap dicek tim dulu).
UPDATE ai_skills
SET instructions = regexp_replace(instructions, 'SINTA/LoA', 'Sinta 1–4/Scopus', 'gi'),
    trigger_keywords = array_remove(array_remove(trigger_keywords, 'sinta'), 'loa'),
    updated_at = NOW()
WHERE LOWER(name) = LOWER('Penanganan Trust, Penolakan Nego, & Layanan Custom')
  AND agent_id IN (SELECT id FROM ai_agents WHERE brand_id = '00000000-0000-4000-8000-000000000101'::uuid);

UPDATE ai_knowledge_items
SET content = regexp_replace(content, 'SINTA/LoA', 'Sinta 1–4 / Scopus', 'gi'),
    updated_at = NOW()
WHERE LOWER(title) = LOWER('Layanan Custom di Luar Katalog & Batasan Teknis')
  AND agent_id IN (SELECT id FROM ai_agents WHERE brand_id = '00000000-0000-4000-8000-000000000101'::uuid);
