-- 0019_jurnal_catalog_and_knowledge.sql
-- Tambah katalog layanan "Jurnal" (TKT-JURNAL) yang identik dengan "Artikel" (TKT-ARTIKEL)
-- serta tanamkan Knowledge Base permanen pada AI Agent brand akademik (JOkiin35).

INSERT INTO services (
    id,
    brand_id,
    code,
    name,
    category,
    skill_required,
    unit,
    base_price,
    duration_days,
    revision_limit,
    is_fixed_price,
    is_active,
    description,
    form_config
)
SELECT
    '00000000-0000-4000-8000-000000000219'::uuid,
    b.id,
    'TKT-JURNAL',
    'Jurnal',
    'Tugas & Karya Tulis',
    'artikel',
    'paket',
    65000,
    2,
    1,
    TRUE,
    TRUE,
    'Pembuatan jurnal ilmiah (jasa & ketentuan sama dengan pembuatan Artikel). Garansi plagiat di bawah 20%.',
    '{
      "template_code": "ARTIKEL",
      "optional_fields": [
        "Template Jurnal",
        "Bahasa Penulisan",
        "Jumlah Kata & Halaman",
        "Deadline",
        "Jurusan/Fakultas/Universitas"
      ],
      "required_fields": [
        {
          "key": "judul",
          "label": "Judul Artikel / Jurnal",
          "aliases": ["judul", "judul artikel", "judul jurnal", "title"],
          "required": true
        },
        {
          "key": "nama_penulis",
          "label": "Nama Penulis",
          "aliases": ["nama penulis", "penulis", "author", "nama"],
          "required": true
        },
        {
          "key": "email",
          "label": "Email",
          "aliases": ["email", "e-mail", "surel"],
          "required": true
        }
      ]
    }'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE (s.brand_id = b.id AND UPPER(s.code) = 'TKT-JURNAL')
         OR UPPER(s.code) = 'TKT-JURNAL'
         OR s.id = '00000000-0000-4000-8000-000000000219'::uuid
  )
ON CONFLICT DO NOTHING;

UPDATE services
SET description = 'Pembuatan artikel / jurnal ilmiah (jasa & ketentuan sama dengan Jurnal). Garansi plagiat di bawah 20%.',
    updated_at = NOW()
WHERE brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND UPPER(code) = 'TKT-ARTIKEL'
  AND description = 'Garansi plagiat di bawah 20%.';

INSERT INTO ai_knowledge_items (
    id,
    agent_id,
    title,
    category,
    tags,
    content,
    source_type,
    source_filename,
    is_active
)
SELECT
    md5(a.id::text || ':kb-jurnal-artikel')::uuid,
    a.id,
    'Katalog: Pembuatan Jurnal Sama dengan Pembuatan Artikel',
    'katalog',
    ARRAY['jurnal','artikel','pembuatan jurnal','buat jurnal','bikin jurnal','jurnal ilmiah','katalog','harga','review jurnal','cjr'],
    E'Pembuatan Jurnal (jurnal ilmiah) adalah jasa yang SAMA dengan Pembuatan Artikel di katalog kami.\n- Harga sama: Rp65.000 / paket (harga tetap, garansi plagiat di bawah 20%, free revisi 1x, estimasi 2 hari).\n- Alur pemesanan & form pemesanan sama persis dengan layanan Artikel (menggunakan template form ARTIKEL: Judul, Nama Penulis, Email, Template Jurnal, Bahasa, Jumlah Kata/Halaman, Deadline, Jurusan/Fakultas/Universitas).\n- Jika klien menanyakan atau memesan "pembuatan jurnal", "buat jurnal", "bikin jurnal", atau "joki jurnal", sampaikan dengan jelas bahwa layanan pembuatan jurnal tersedia di katalog Jurnal (sama dengan layanan Artikel) dengan harga Rp65.000/paket dan garansi plagiat di bawah 20%.\n- PENTING — Bedakan dengan Review Jurnal / CJR:\n  1. Pembuatan Jurnal / Artikel (TKT-JURNAL / TKT-ARTIKEL, Rp65.000): menulis/membuat naskah jurnal atau artikel ilmiah dari awal/materi.\n  2. Review Jurnal / CJR (TKT-CJR, Rp35.000/jurnal): me-review/menganalisis jurnal yang sudah ada.\n  Jangan sampai tertukar antara pembuatan jurnal (Rp65.000) dan review jurnal/CJR (Rp35.000).',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('Katalog: Pembuatan Jurnal Sama dengan Pembuatan Artikel')
  )
ON CONFLICT DO NOTHING;
