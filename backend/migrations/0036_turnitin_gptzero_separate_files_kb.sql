-- 0036_turnitin_gptzero_separate_files_kb.sql
-- Tambahkan pengetahuan resmi bahwa Paket Cek Turnitin + Cek AI menghasilkan
-- 2 file terpisah: plagiasi menggunakan Turnitin dan cek AI menggunakan GPTZero.

INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-hasil-cek-turnitin-gptzero-terpisah')::uuid,
    a.id,
    'Hasil Cek Turnitin + Cek AI (File Terpisah · Turnitin & GPTZero)',
    'faq',
    ARRAY['cek turnitin + ai','file terpisah','jadi satu','jdi 1','terpisah','gptzero','turnitin','hasil pengecekan','plagiasi','cek ai'],
    E'Untuk Paket Cek Turnitin + Cek AI (Rp20.000/dokumen), file hasil pengecekannya terpisah menjadi 2 file:\n1. Hasil cek plagiasi menggunakan Turnitin.\n2. Hasil cek AI menggunakan GPTZero.',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('Hasil Cek Turnitin + Cek AI (File Terpisah · Turnitin & GPTZero)')
  )
ON CONFLICT DO NOTHING;

INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':qa-turnitin-gptzero-terpisah')::uuid,
    a.id,
    NULL,
    'Kalo cek turnitin + ai itu nanti filenya jadi 1 atau terpisah kak hasil pengecekannya?',
    'Filenya terpisah ya Kak, nanti dapat 2 file: hasil cek plagiasi pakai Turnitin dan hasil cek AI pakai GPTZero 😊',
    'FAQ: hasil cek Turnitin + AI dipisah (Turnitin & GPTZero)',
    'owner_guidance',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id
        AND LOWER(ex.user_message) = LOWER('Kalo cek turnitin + ai itu nanti filenya jadi 1 atau terpisah kak hasil pengecekannya?')
  )
ON CONFLICT DO NOTHING;
