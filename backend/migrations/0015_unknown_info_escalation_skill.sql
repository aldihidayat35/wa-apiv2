-- 0015_unknown_info_escalation_skill.sql
-- Seed Skill bawaan "Eskalasi Jawaban Tidak Diketahui" (mode always, prioritas 95)
-- ke seluruh Brand AI Agent aktif yang belum memilikinya.
-- Skill ini bisa diedit, dinonaktifkan, atau disesuaikan langsung di halaman /ai-training.

INSERT INTO ai_skills (
    id,
    agent_id,
    name,
    category,
    activation_mode,
    priority,
    trigger_keywords,
    instructions,
    sample_qa,
    is_active
)
SELECT
    md5(a.id::text || ':eskalasi-jawaban-tidak-diketahui')::uuid,
    a.id,
    'Eskalasi Jawaban Tidak Diketahui',
    'guardrail',
    'always',
    95,
    ARRAY['progres', 'progress', 'sudah sampai mana', 'sudah jadi', 'kapan jadi', 'gimana tugas', 'belum ada info'],
    E'JIKA Anda tidak memiliki data/fakta yang pasti pada active_order_statuses, past_orders, history_messages, Knowledge Base, maupun Katalog — misalnya klien menanyakan progres pesanan lama dari sesi WhatsApp yang baru dihubungkan, menanyakan file/kesepakatan yang tidak ada di riwayat, atau bertanya hal teknis/kebijakan yang tidak Anda ketahui jawabannya:\n1. DILARANG mengarang jawaban, menebak status pengerjaan, atau menjawab kaku seperti "belum ada pesanan tercatat di sistem kami".\n2. WAJIB set needs_escalation=true, escalation_reason="unknown_info", dan isi escalation_question dengan ringkasan hal yang perlu dicek tim/owner.\n3. WAJIB isi draft_reply persis singkat dan sopan: "Baik, kami cek dulu ya Kak" (jangan panjang-panjang).\n4. PENGECUALIAN: Jika klien hanya menyapa, menanyakan layanan/harga katalog, menawar harga (tetap tolak sopan tanpa eskalasi), atau membuat order baru, tangani seperti biasa tanpa eskalasi.',
    '[{"user":"Kak gimana progres makalah saya kemarin?","assistant":"Baik, kami cek dulu ya Kak"},{"user":"Kak file revisi yang minggu lalu dikirim via email sudah masuk belum?","assistant":"Baik, kami cek dulu ya Kak"}]'::jsonb,
    TRUE
FROM ai_agents a
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_skills s
      WHERE s.agent_id = a.id
        AND LOWER(s.name) = LOWER('Eskalasi Jawaban Tidak Diketahui')
  );
