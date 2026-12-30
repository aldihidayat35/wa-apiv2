-- 0041_cek_ai_upfront_sop_no_filter.sql
-- Samakan SOP Cek AI (GPTZero) dengan Cek Turnitin:
--   1. Tanpa form pemesanan (clear form_config CEK-AI-GPTZERO).
--   2. KHUSUS Cek AI: TIDAK ADA FILTER (jangan tanya exclude daftar pustaka / kutipan / filter).
--   3. Langsung minta file & kirim QRIS secara fleksibel (file dulu -> QRIS, atau QRIS dulu -> minta file).
--   4. Fleksibel untuk reorder dan double/multi-file order (konfirmasi jumlah & total dulu jika 2+ file).
-- 100% idempoten.

-- 1. Pastikan layanan CEK-AI-GPTZERO tanpa form & deskripsi terbaru tanpa frasa kaku.
UPDATE services
SET form_config = '{"required_fields":[],"optional_fields":[]}'::jsonb,
    description = 'Cek deteksi AI menggunakan GPTZero tanpa filter & tanpa form: Rp12.000/dokumen, pembayaran di awal.',
    updated_at = NOW()
WHERE UPPER(code) = 'CEK-AI-GPTZERO'
   OR (LOWER(name) LIKE '%cek ai%' AND LOWER(name) NOT LIKE '%turnitin%' AND LOWER(name) NOT LIKE '%parafrase%' AND LOWER(name) NOT LIKE '%paket%');

-- 2. Knowledge Base: SOP Cek AI (GPTZero)
INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-sop-cek-ai-no-form-no-filter')::uuid,
    a.id,
    'SOP Cek AI (GPTZero): Tanpa Form, Tanpa Filter, QRIS Langsung & Reorder/Double Order',
    'sop',
    ARRAY['cek ai','gptzero','deteksi ai','filter','dapus','daftar pustaka','form','qris','reorder','double order','2 file'],
    E'SOP resmi Cek AI (GPTZero — Rp12.000/dokumen):\n1. TANPA FORM: Jangan pernah mengirim atau menawarkan form pemesanan untuk Cek AI.\n2. TANPA FILTER: Berbeda dengan Cek Turnitin yang punya opsi filter (exclude daftar pustaka/kutipan), Cek AI TIDAK ADA filternya. DILARANG menanyakan atau menawarkan filter untuk Cek AI. Jika klien bertanya soal filter/exclude dapus pada Cek AI, jawab ramah bahwa Cek AI tidak ada filternya sehingga langsung dicek utuh dari filenya.\n3. ALUR FLEKSIBEL (FILE & QRIS): Sama seperti Cek Turnitin — jika klien mengirim file dulu, langsung kirim QRIS; jika klien menyatakan niat cek AI sebelum kirim file, langsung kirim QRIS sekaligus minta filenya dikirim.\n4. REORDER & DOUBLE/MULTI-FILE ORDER: Jika klien order ulang 1 file langsung kirim QRIS Rp12.000; jika terindikasi 2+ file/double order (mis. "cek AI 2 file"), konfirmasi jumlah dan totalnya dulu ("Berarti Kakak pesan 2 Cek AI ya (total Rp24.000)?"), setelah dikonfirmasi baru kirim 1 QRIS sesuai totalnya.\n5. Pembayaran di awal; jangan pakai frasa kaku "wajib lunas di awal".',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('SOP Cek AI (GPTZero): Tanpa Form, Tanpa Filter, QRIS Langsung & Reorder/Double Order')
  )
ON CONFLICT DO NOTHING;

UPDATE ai_knowledge_items
SET content = E'SOP resmi Cek AI (GPTZero — Rp12.000/dokumen):\n1. TANPA FORM: Jangan pernah mengirim atau menawarkan form pemesanan untuk Cek AI.\n2. TANPA FILTER: Berbeda dengan Cek Turnitin yang punya opsi filter (exclude daftar pustaka/kutipan), Cek AI TIDAK ADA filternya. DILARANG menanyakan atau menawarkan filter untuk Cek AI. Jika klien bertanya soal filter/exclude dapus pada Cek AI, jawab ramah bahwa Cek AI tidak ada filternya sehingga langsung dicek utuh dari filenya.\n3. ALUR FLEKSIBEL (FILE & QRIS): Sama seperti Cek Turnitin — jika klien mengirim file dulu, langsung kirim QRIS; jika klien menyatakan niat cek AI sebelum kirim file, langsung kirim QRIS sekaligus minta filenya dikirim.\n4. REORDER & DOUBLE/MULTI-FILE ORDER: Jika klien order ulang 1 file langsung kirim QRIS Rp12.000; jika terindikasi 2+ file/double order (mis. "cek AI 2 file"), konfirmasi jumlah dan totalnya dulu ("Berarti Kakak pesan 2 Cek AI ya (total Rp24.000)?"), setelah dikonfirmasi baru kirim 1 QRIS sesuai totalnya.\n5. Pembayaran di awal; jangan pakai frasa kaku "wajib lunas di awal".',
    tags = ARRAY['cek ai','gptzero','deteksi ai','filter','dapus','daftar pustaka','form','qris','reorder','double order','2 file'],
    is_active = TRUE,
    updated_at = NOW()
WHERE LOWER(title) = LOWER('SOP Cek AI (GPTZero): Tanpa Form, Tanpa Filter, QRIS Langsung & Reorder/Double Order');

-- 3. AI Skill: SOP Cek AI (GPTZero) — Langsung File & QRIS Tanpa Filter
INSERT INTO ai_skills (
    id, agent_id, name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa, is_active
)
SELECT
    md5(a.id::text || ':skill-sop-cek-ai-no-filter')::uuid,
    a.id,
    'SOP Cek AI (GPTZero) — Langsung File & QRIS Tanpa Filter',
    'sop',
    'triggered',
    92,
    ARRAY['cek ai','gptzero','deteksi ai','filter ai','cek 2 file'],
    E'1. Cek AI (GPTZero, Rp12.000/dokumen) TIDAK memakai form pemesanan dan TIDAK memiliki filter apa pun.\n2. DILARANG menanyakan filter, exclude daftar pustaka, exclude kutipan, atau mengirim form untuk Cek AI.\n3. Jika klien mengirim file dulu -> langsung proses kirim QRIS. Jika klien belum mengirim file -> langsung kirim QRIS sekaligus minta filenya dikirim.\n4. Untuk double/multi-file order (2+ file), konfirmasi jumlah dan total dulu sebelum sistem mengirim 1 QRIS sesuai total.\n5. Reorder 1 file langsung diproses sebagai order baru + QRIS Rp12.000.',
    '[{"user":"Kak mau cek AI bisa? Ada filternya nggak kayak Turnitin?","assistant":"Bisa Kak, Cek AI (GPTZero) Rp12.000/dokumen dan untuk Cek AI tidak ada filternya ya Kak (langsung dicek tanpa isi form). Boleh langsung kirim filenya atau kabari kalau mau langsung kami kirim QRIS-nya 😊"}]'::jsonb,
    TRUE
FROM ai_agents a
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_skills s
      WHERE s.agent_id = a.id
        AND LOWER(s.name) = LOWER('SOP Cek AI (GPTZero) — Langsung File & QRIS Tanpa Filter')
  )
ON CONFLICT DO NOTHING;

-- 4. 4 contoh Q&A kurasi untuk Cek AI
WITH seed_cek_ai_qa(key_slug, user_message, ideal_reply, notes) AS (
    VALUES
    ('cek_ai_filter_inquiry',
     'Kak mau cek AI bisa? Ada filternya nggak kayak Turnitin?',
     'Bisa Kak, Cek AI (GPTZero) Rp12.000/dokumen dan untuk Cek AI tidak ada filternya ya Kak (langsung dicek tanpa isi form). Boleh langsung kirim filenya atau kabari kalau mau langsung kami kirim QRIS-nya 😊',
     'SOP Cek AI: tanpa form, tanpa filter, fleksibel file/QRIS'),
    ('cek_ai_double_order',
     'Kak bisa cek AI 2 file sekalian?',
     'Bisa Kak, berarti Kakak pesan 2 Cek AI (GPTZero) ya (total Rp24.000)?',
     'SOP Cek AI: konfirmasi jumlah & total dulu untuk double order'),
    ('cek_ai_reorder',
     'Mau cek AI lagi kayak kemarin kak',
     'Siap Kak, langsung kami kirimkan QRIS Rp12.000-nya ya, kalau filenya sudah siap boleh langsung dikirim juga 😊',
     'SOP Cek AI: reorder 1 file langsung QRIS + minta file'),
    ('cek_ai_exclude_dapus',
     'Cek AI pakai exclude daftar pustaka bisa nggak kak?',
     'Untuk Cek AI (GPTZero) tidak ada pengaturan filter atau exclude daftar pustaka ya Kak, jadi langsung dicek utuh dari filenya. Kalau mau sekalian kirim filenya boleh langsung ya Kak 😊',
     'SOP Cek AI: tidak mendukung exclude dapus / filter')
)
INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':cek-ai-sop-qa:' || q.key_slug)::uuid,
    a.id,
    NULL,
    q.user_message,
    q.ideal_reply,
    q.notes,
    'owner_guidance',
    TRUE
FROM ai_agents a
CROSS JOIN seed_cek_ai_qa q
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER(q.user_message)
  )
ON CONFLICT DO NOTHING;
