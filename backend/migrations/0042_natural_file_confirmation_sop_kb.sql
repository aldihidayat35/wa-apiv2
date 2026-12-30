-- 0042_natural_file_confirmation_sop_kb.sql
-- SOP respon natural untuk file tugas, pengabaian stiker, dan balasan singkat bukti pembayaran.
-- 100% idempoten.

INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-sop-respon-file-stiker-bukti-bayar')::uuid,
    a.id,
    'SOP Respon File Tugas, Stiker & Bukti Pembayaran',
    'sop',
    ARRAY['file','pdf','dokumen','docx','gambar','tugas','soal','panduan','stiker','sticker','bukti pembayaran','kami cek dulu','konfirmasi file'],
    E'Aturan respon file, stiker, dan bukti pembayaran:\n1. FILE TUGAS (PDF/DOCX/Gambar soal atau panduan): JANGAN mengirim balasan tahanan seperti "Kami cek dulu filenya/PDF-nya/dokumennya ya". Langsung baca isi file, lalu konfirmasi santai ala admin (mis. "Oh berarti ini tugasnya bikin [inti tugas & ketentuannya] ya Kak? Deadlinenya kapan?").\n2. NASKAH UTUH TANPA KETERANGAN: Jika klien mengirim dokumen/PDF utuh (mis. skripsi/artikel) tanpa teks apa pun, jangan merangkum panjang. Tanya singkat tujuannya (mis. "File-nya sudah masuk Kak, ini mau dicek Turnitin/AI, diparafrase, atau dibantu revisi?").\n3. LAYANAN CEK (Turnitin / Cek AI): Jika tujuan sudah jelas, langsung jalankan SOP tanpa merangkum isi file.\n4. BUKTI PEMBAYARAN: Untuk semua bukti pembayaran (baik ada order/draft cocok maupun belum cocok), balas singkat "Siap Kak, kami cek dulu pembayarannya ya 😊" tanpa mengonfirmasi lunas sebelum ACC tim. Jangan ulangi jika baru dikirim.\n5. STIKER: Stiker tetap tampil di Inbox, namun diabaikan sepenuhnya oleh AI (tanpa balasan).',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('SOP Respon File Tugas, Stiker & Bukti Pembayaran')
  )
ON CONFLICT DO NOTHING;

UPDATE ai_knowledge_items
SET content = E'Aturan respon file, stiker, dan bukti pembayaran:\n1. FILE TUGAS (PDF/DOCX/Gambar soal atau panduan): JANGAN mengirim balasan tahanan seperti "Kami cek dulu filenya/PDF-nya/dokumennya ya". Langsung baca isi file, lalu konfirmasi santai ala admin (mis. "Oh berarti ini tugasnya bikin [inti tugas & ketentuannya] ya Kak? Deadlinenya kapan?").\n2. NASKAH UTUH TANPA KETERANGAN: Jika klien mengirim dokumen/PDF utuh (mis. skripsi/artikel) tanpa teks apa pun, jangan merangkum panjang. Tanya singkat tujuannya (mis. "File-nya sudah masuk Kak, ini mau dicek Turnitin/AI, diparafrase, atau dibantu revisi?").\n3. LAYANAN CEK (Turnitin / Cek AI): Jika tujuan sudah jelas, langsung jalankan SOP tanpa merangkum isi file.\n4. BUKTI PEMBAYARAN: Untuk semua bukti pembayaran (baik ada order/draft cocok maupun belum cocok), balas singkat "Siap Kak, kami cek dulu pembayarannya ya 😊" tanpa mengonfirmasi lunas sebelum ACC tim. Jangan ulangi jika baru dikirim.\n5. STIKER: Stiker tetap tampil di Inbox, namun diabaikan sepenuhnya oleh AI (tanpa balasan).',
    tags = ARRAY['file','pdf','dokumen','docx','gambar','tugas','soal','panduan','stiker','sticker','bukti pembayaran','kami cek dulu','konfirmasi file'],
    is_active = TRUE,
    updated_at = NOW()
WHERE LOWER(title) = LOWER('SOP Respon File Tugas, Stiker & Bukti Pembayaran');

WITH seed_file_qa(key_slug, user_message, ideal_reply, notes) AS (
    VALUES
    ('file_tugas_panduan',
     '[Kirim PDF panduan tugas pembuatan makalah minimal 10 halaman + PPT 8 slide]',
     'Oh berarti ini tugasnya bikin makalah minimal 10 halaman sama PPT 8 slide ya Kak? Deadlinenya kapan nih Kak?',
     'SOP Respon File: langsung baca & konfirmasi santai ala admin tanpa "kami cek dulu"'),
    ('file_naskah_polos',
     '[Kirim file skripsi.docx tanpa teks]',
     'File-nya sudah masuk Kak, ini mau dicek Turnitin/AI, diparafrase, atau dibantu revisi?',
     'SOP Respon File: naskah utuh tanpa keterangan -> tanya singkat tujuannya tanpa rangkuman panjang')
)
INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':file-sop-qa:' || q.key_slug)::uuid,
    a.id,
    NULL,
    q.user_message,
    q.ideal_reply,
    q.notes,
    'owner_guidance',
    TRUE
FROM ai_agents a
CROSS JOIN seed_file_qa q
WHERE a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER(q.user_message)
  )
ON CONFLICT DO NOTHING;
