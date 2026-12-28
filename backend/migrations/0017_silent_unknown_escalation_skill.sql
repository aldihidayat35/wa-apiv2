-- 0017_silent_unknown_escalation_skill.sql
-- 1. Izinkan status 'escalated_owner' pada ai_runs (dibutuhkan eskalasi senyap & fallback live).
-- 2. Indeks parsial untuk pencarian cepat eskalasi saat Owner me-reply pesan eskalasi di WA Owner.
-- 3. Perbarui skill bawaan "Eskalasi Jawaban Tidak Diketahui" agar AI diam ke klien (draft_reply="")
--    dan langsung meneruskan pertanyaan ke WA Owner tanpa mengirim "Baik, kami cek dulu ya Kak".

ALTER TABLE ai_runs DROP CONSTRAINT IF EXISTS ai_runs_status_check;
ALTER TABLE ai_runs ADD CONSTRAINT ai_runs_status_check
    CHECK (status IN ('drafted', 'sent', 'edited', 'cancelled', 'failed', 'escalated_owner'));

CREATE INDEX IF NOT EXISTS idx_ai_escalations_gw_msg
    ON ai_escalations (gateway_message_id)
    WHERE gateway_message_id <> '' AND status = 'sent';

UPDATE ai_skills
SET
    instructions = E'JIKA Anda tidak memiliki data/fakta yang pasti pada active_order_statuses, past_orders, history_messages, Knowledge Base, maupun Katalog — misalnya klien menanyakan progres pesanan lama dari sesi WhatsApp yang baru dihubungkan, menanyakan file/kesepakatan yang tidak ada di riwayat, atau bertanya hal teknis/kebijakan yang tidak Anda ketahui jawabannya:\n1. DILARANG mengarang jawaban, menebak status pengerjaan, atau menjawab kaku seperti "belum ada pesanan tercatat di sistem kami".\n2. WAJIB set needs_escalation=true, escalation_reason="unknown_info", dan isi escalation_question dengan ringkasan hal yang perlu dicek tim/owner.\n3. WAJIB set draft_reply="" (kosong) — JANGAN mengirim "Baik, kami cek dulu ya Kak" atau balasan tahanan apa pun ke klien. Sistem akan langsung meneruskan pertanyaan ini ke WA Owner secara senyap, dan setelah Owner me-reply pesan eskalasi tersebut, AI akan merapikan & mengirim jawabannya ke klien.\n4. PENGECUALIAN: Jika klien hanya menyapa, menanyakan layanan/harga katalog, menawar harga (tetap tolak sopan tanpa eskalasi), atau membuat order baru, tangani seperti biasa tanpa eskalasi.',
    sample_qa = '[]'::jsonb,
    updated_at = NOW()
WHERE LOWER(name) = LOWER('Eskalasi Jawaban Tidak Diketahui');
