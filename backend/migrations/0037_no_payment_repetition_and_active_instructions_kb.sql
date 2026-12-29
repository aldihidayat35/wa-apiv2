-- 0037_no_payment_repetition_and_active_instructions_kb.sql
-- Ajarkan AI agar tidak mengulang konfirmasi pembayaran / bukti bayar yang sudah disampaikan,
-- menjawab progres langsung pada inti statusnya, serta mencatat & mengonfirmasi instruksi tambahan
-- pada pesanan aktif (mis. filter Turnitin Exclude Quotes/Bibliography/Small Matches).

INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-anti-pengulangan-pembayaran-dan-catatan-order')::uuid,
    a.id,
    'Etika Anti-Pengulangan Pembayaran & Catatan Tambahan Order Aktif',
    'sop',
    ARRAY['bukti pembayaran','pembayaran sudah terkonfirmasi','apakah sudah','progres','filter turnitin','exclude quotes','exclude bibliography','exclude small matches','catatan tambahan','daftar pustaka'],
    E'Aturan komunikasi setelah pembayaran dikonfirmasi:\n1. Jangan pernah mengulang kalimat "bukti pembayarannya sudah kami terima", "sudah kami simpan", atau "pembayaran sudah terkonfirmasi" jika sudah pernah disampaikan pada riwayat chat.\n2. Jika klien menanyakan progres ("apakah sudah ya kak?", "gimana hasilnya?"), langsung jawab status pengerjaannya secara singkat dan ramah (contoh: "Masih dalam proses ya Kak sesuai antrean, nanti begitu selesai langsung kami kirim ke sini.").\n3. Jika klien mengirim instruksi atau catatan tambahan untuk order yang sedang diproses (misalnya filter Turnitin Exclude Quotes, Exclude Bibliography, Exclude Small Matches), langsung konfirmasi bahwa catatan sudah dimasukkan ke pesanan dan diteruskan ke tim tanpa membahas pembayaran lagi.\n4. Saat menyebut harga jasa pengecekan (Turnitin, GPTZero, iThenticate), jangan gunakan frasa kaku "wajib lunas di awal"; gunakan "pembayarannya di awal".',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('Etika Anti-Pengulangan Pembayaran & Catatan Tambahan Order Aktif')
  )
ON CONFLICT DO NOTHING;

INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':qa-tanya-progres-tanpa-ulang-bayar')::uuid,
    a.id,
    NULL,
    'Apakah sudah ya kak?',
    'Masih dalam proses ya Kak sesuai antrean, nanti begitu selesai langsung kami kirim ke sini 😊',
    'Anti-pengulangan: jawab progres langsung tanpa mengulang konfirmasi pembayaran',
    'owner_guidance',
    TRUE
FROM ai_agents a
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER('Apakah sudah ya kak?')
  )
ON CONFLICT DO NOTHING;

INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':qa-instruksi-filter-turnitin-order-aktif')::uuid,
    a.id,
    NULL,
    'Pakai Filter ini ya kak semuanya di aktifin 1.Exclude Quotes, 2.Exclude Bibliography, 3.Exclude Small Matches',
    'Siap Kak, catatannya (Exclude Quotes, Exclude Bibliography, dan Exclude Small Matches) sudah kami masukkan ke pesanan dan diteruskan ke tim ya 😊',
    'Catatan tambahan order aktif: konfirmasi singkat tanpa mengulang bukti bayar',
    'owner_guidance',
    TRUE
FROM ai_agents a
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER('Pakai Filter ini ya kak semuanya di aktifin 1.Exclude Quotes, 2.Exclude Bibliography, 3.Exclude Small Matches')
  )
ON CONFLICT DO NOTHING;

-- Bersihkan frasa kaku "wajib lunas di awal" di KB & contoh pelatihan aktif.
UPDATE ai_training_examples
SET ideal_reply = regexp_replace(ideal_reply, '(?i)wajib\s+lunas\s+di\s+awal', 'pembayaran di awal', 'g')
WHERE is_active = TRUE
  AND ideal_reply ~* 'wajib\s+lunas\s+di\s+awal';

UPDATE ai_knowledge_items
SET content = regexp_replace(content, '(?i)wajib\s+lunas\s+di\s+awal', 'pembayaran di awal', 'g')
WHERE is_active = TRUE
  AND content ~* 'wajib\s+lunas\s+di\s+awal';
