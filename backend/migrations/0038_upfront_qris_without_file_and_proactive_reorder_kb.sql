-- 0038_upfront_qris_without_file_and_proactive_reorder_kb.sql
-- SOP baru layanan pengecekan (Cek Turnitin, Cek AI, Paket Turnitin+AI, Cek iThenticate):
-- QRIS langsung dikirim begitu klien berniat order/cek/cek ulang tanpa menunggu file dulu.
-- Bukti pembayaran proaktif / reorder langsung diteruskan ke Owner untuk verifikasi ACC.

INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-sop-cek-qris-langsung-tanpa-file')::uuid,
    a.id,
    'SOP Layanan Pengecekan (QRIS Langsung Tanpa Tunggu File & Reorder Proaktif)',
    'sop',
    ARRAY['cek turnitin','cek ai','cek lagi','cek ulang','parafrase dulu','qris','pembayaran di awal','reorder','file baru','bukti pembayaran'],
    E'SOP terbaru layanan pengecekan (Cek Turnitin, Cek AI, Paket Cek Turnitin + AI, Cek iThenticate):\n1. Saat klien menunjukkan niat order, cek baru, atau cek ulang (mis. "mau cek turnitin", "bisa dicek lagi?", "mau parafrase dulu lalu cek lagi"), JANGAN menunggu file dikirim dulu — langsung kirim QRIS sesuai nominal layanan.\n2. Jika klien hanya bertanya harga/ketersediaan (mis. "cek turnitin berapa?"), cukup jawab harganya secara ramah tanpa mengirim QRIS.\n3. Jika klien berkata "saya mau parafrase dulu lalu cek lagi", layanannya adalah Cek Turnitin (Rp10.000), bukan jasa Parafrase (Rp65.000).\n4. Klien boleh membayar lebih dulu (termasuk transfer ke QRIS sebelumnya saat reorder) dan mengirim file sesudahnya; bukti pembayaran akan otomatis diverifikasi ke tim.',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('SOP Layanan Pengecekan (QRIS Langsung Tanpa Tunggu File & Reorder Proaktif)')
  )
ON CONFLICT DO NOTHING;

INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':qa-cek-ulang-parafrase-sendiri-qris-langsung')::uuid,
    a.id,
    NULL,
    'Apa bisa di cek lagi kah kak? Saya mau parafrase dlu',
    'Bisa banget Kak, untuk cek ulang Turnitin Rp10.000 (pembayaran di awal). Ini langsung kami kirimkan QRIS-nya ya, kalau file hasil parafrasenya sudah siap boleh langsung dikirim juga 😊',
    'Reorder cek ulang + parafrase sendiri = Cek Turnitin Rp10.000 & QRIS langsung tanpa tunggu file',
    'owner_guidance',
    TRUE
FROM ai_agents a
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER('Apa bisa di cek lagi kah kak? Saya mau parafrase dlu')
  )
ON CONFLICT DO NOTHING;

-- Bersihkan instruksi lama yang masih menyuruh klien kirim file dulu baru dikirim QRIS.
UPDATE ai_training_examples
SET ideal_reply = regexp_replace(ideal_reply, '(?i)setelah\s+file[\s-]*nya\s+masuk\s+langsung\s+kami\s+kirim\s+qris[\s-]*nya', 'langsung kami kirimkan QRIS-nya ya, kalau filenya sudah siap boleh sekalian dikirim', 'g')
WHERE is_active = TRUE
  AND ideal_reply ~* 'setelah\s+file[\s-]*nya\s+masuk\s+langsung\s+kami\s+kirim\s+qris';

UPDATE ai_knowledge_items
SET content = regexp_replace(content, '(?i)(?:tunggu|menunggu)\s+file\s+dulu\s+baru\s+(?:kirim|mengirim)\s+qris', 'langsung kirim QRIS saat klien berniat cek tanpa menunggu file', 'g')
WHERE is_active = TRUE
  AND content ~* '(?:tunggu|menunggu)\s+file\s+dulu\s+baru\s+(?:kirim|mengirim)\s+qris';
