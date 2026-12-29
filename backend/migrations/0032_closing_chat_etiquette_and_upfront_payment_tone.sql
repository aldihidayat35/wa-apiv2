-- 0032_closing_chat_etiquette_and_upfront_payment_tone.sql
-- 1. Soften & defer upfront-payment wording for Turnitin / Cek AI / iThenticate / Paket Cek:
--    - Do NOT mention "lunas di awal" during initial price/availability inquiry; ask client to send the file first.
--    - Only after file is sent, say "Untuk pembayarannya di awal ya Kak, silakan payment di sini".
-- 2. Add concise Closing Chat Etiquette KB & Q&A ("Siap Kak, kami revisi ya 🙏" / "Siap Kak 🙏" / "🙏" / silent close).
-- 100% idempoten.

-- Update 7 Q&A examples mentioning "lunas di awal" (scoped to default brand JOkiin35).
UPDATE ai_training_examples ex
SET ideal_reply = 'Bisa Kak, Turnitin Rp10.000/file (opsi lain Rp30.000) ya. Boleh langsung kirim file finalnya ke sini ya Kak 😊',
    updated_at = NOW()
FROM ai_agents a
WHERE ex.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND ex.user_message = 'Halo admin, mau cek plagiasi Turnitin bisa? Berapa per file?';

UPDATE ai_training_examples ex
SET ideal_reply = 'Bisa Kak, GPTZero Rp12.000/file ya. Boleh langsung kirim file finalnya ke sini ya Kak 😊',
    updated_at = NOW()
FROM ai_agents a
WHERE ex.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND ex.user_message = 'Kak bisa cek AI GPTZero nggak? Harganya berapa?';

UPDATE ai_training_examples ex
SET ideal_reply = 'Bisa Kak. Mau cek pakai Turnitin (Rp10.000) atau iThenticate (Rp25.000)? Boleh kirim filenya dulu ya Kak 😊',
    updated_at = NOW()
FROM ai_agents a
WHERE ex.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND ex.user_message = 'Kak mau cek plagiasi bisa?';

UPDATE ai_training_examples ex
SET ideal_reply = 'Untuk jasa pengecekan (Turnitin, iThenticate, GPTZero) pembayarannya di awal ya Kak, belum bisa DP. Boleh kirim filenya dulu ya Kak, nanti langsung kami kirim QRIS-nya.',
    updated_at = NOW()
FROM ai_agents a
WHERE ex.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND ex.user_message = 'Cek Turnitin atau GPTZero boleh DP dulu nggak kak?';

UPDATE ai_training_examples ex
SET ideal_reply = 'Bisa Kak, cek iThenticate Rp25.000/file ya. Pastikan kirim file finalnya ya Kak soalnya salah kirim file jadi tanggung jawab klien.',
    updated_at = NOW()
FROM ai_agents a
WHERE ex.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND ex.user_message = 'Kak bisa cek plagiasi pakai iThenticate nggak? Berapa?';

UPDATE ai_training_examples ex
SET ideal_reply = 'Maaf Kak, DrillBit belum tersedia. Untuk cek AI kami pakai GPTZero (Rp12.000/file). Mau pakai GPTZero, Kak?',
    updated_at = NOW()
FROM ai_agents a
WHERE ex.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND ex.user_message = 'Kak bisa cek AI pakai DrillBit nggak?';

UPDATE ai_training_examples ex
SET ideal_reply = 'Ada Kak 😊 Paket Cek Turnitin + Cek AI harganya Rp20.000/dokumen (lebih hemat dibanding pisah Rp22.000). Boleh langsung kirim file dokumennya ya Kak.',
    updated_at = NOW()
FROM ai_agents a
WHERE ex.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND ex.user_message = 'Kak ada paket cek turnitin sekalian cek AI nggak? Berapa harganya?';

-- Soften "lunas di awal" wording inside the 3 existing KB items and clarify defer-until-file rule.
UPDATE ai_knowledge_items kb
SET content = REPLACE(
      REPLACE(
        REPLACE(kb.content, 'wajib lunas di awal', 'pembayarannya di awal setelah file dikirim'),
        'Pembayaran lunas di awal.',
        'Jangan sebut pembayaran di awal saat klien baru tanya harga — baru sampaikan "Untuk pembayarannya di awal ya Kak, silakan payment di sini" setelah file dikirim.'
      ),
      'lunas di awal',
      'pembayarannya di awal (sampaikan setelah file dikirim)'
    ),
    updated_at = NOW()
FROM ai_agents a
WHERE kb.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND kb.title IN (
      'FAQ Turnitin, Cek AI (GPTZero), Parafrase, & Ketentuan Referensi',
      'SOP Fleksibilitas Pembayaran (DP Lebih Besar & Langsung Lunas)',
      'Katalog: Paket Cek Turnitin+AI, Parafrase AI & Paket Parafrase Lengkap'
  )
  AND kb.content ILIKE '%lunas di awal%';

-- Add concise Closing Chat Etiquette KB item.
INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-etika-closing-chat')::uuid,
    a.id,
    'Etika Penutupan Chat Singkat (Closing Chat)',
    'komunikasi',
    ARRAY['closing','akhiri chat','ok kk','iy kk','siap kak','revisi','terima kasih','salam'],
    E'Aturan menutup chat singkat agar natural & tidak bertele-tele:\n1. Saat klien membalas konfirmasi singkat seperti "Ok kk", "Siap kak", atau "Iy kk" setelah info pengerjaan/revisi, JANGAN membalas "Siap Kak, terima kasih ya" (kurang nyambung).\n2. Gunakan balasan singkat yang relevan:\n   - Untuk konteks revisi: "Siap Kak, kami revisi ya 🙏"\n   - Untuk konteks umum: "Siap Kak 🙏"\n3. Jika percakapan sudah jelas berakhir (kita sudah menutup dan klien masih membalas "Iy kk" / "Ok kk"), cukup kirim emoji "🙏" atau akhiri chat tanpa memperpanjang obrolan.\n4. Untuk katalog Cek Turnitin / Cek AI / iThenticate / Paket Cek: saat klien baru tanya harga, JANGAN menjelaskan "lunas di awal". Cukup infokan harga dan minta kirim file dulu. Setelah file diterima, baru sampaikan "Untuk pembayarannya di awal ya Kak, silakan payment di sini." sambil mengirim QRIS.',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('Etika Penutupan Chat Singkat (Closing Chat)')
  )
ON CONFLICT DO NOTHING;

-- Add 2 curated closing-chat Q&A examples.
WITH seed_closing_qa(key_slug, user_message, ideal_reply, notes) AS (
    VALUES
    ('closing_revisi_ok',
     'Ok kk',
     'Siap Kak, kami revisi ya 🙏',
     'Etika closing chat: jangan pakai terima kasih setelah konfirmasi revisi'),
    ('closing_iy_kk',
     'Iy kk',
     '🙏',
     'Etika closing chat: akhiri natural dengan emot salam tangan dua')
)
INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':closing-qa:' || q.key_slug)::uuid,
    a.id,
    NULL,
    q.user_message,
    q.ideal_reply,
    q.notes,
    'closing_chat_etiquette',
    TRUE
FROM ai_agents a
CROSS JOIN seed_closing_qa q
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id AND LOWER(ex.user_message) = LOWER(q.user_message)
  )
ON CONFLICT DO NOTHING;
