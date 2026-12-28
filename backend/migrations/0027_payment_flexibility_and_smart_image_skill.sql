-- 0027_payment_flexibility_and_smart_image_skill.sql
-- Tambah AI Skill deteksi & filter gambar (Smart Image Gate: bukti bayar / soal vs dokumentasi >5 foto),
-- Knowledge Base SOP fleksibilitas pembayaran (DP lebih besar & langsung lunas),
-- serta 4 contoh Q&A ringkas natural JOkiin35.
-- 100% idempoten.

-- 1. AI Skill: Deteksi & Filter Gambar (Bukti Bayar, Soal vs Dokumentasi)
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
    md5(a.id::text || ':skill-jokiin35:smart_image_gate')::uuid,
    a.id,
    'Deteksi & Filter Gambar (Bukti Bayar, Soal vs Dokumentasi)',
    'file',
    'triggered',
    88,
    ARRAY['foto','gambar','screenshot','ss','dokumentasi','bukti','soal','lampiran','struk','tf','transfer'],
    E'1. Periksa `inferred_role` setiap lampiran gambar di `attachments`:\n   - `documentation_skipped`: Foto dokumentasi/kegiatan (>5 gambar atau galeri) sudah diterima & tersimpan aman untuk tim pengerja. Sampaikan secara singkat & ramah bahwa foto dokumentasinya sudah diterima dan tersimpan, JANGAN berpura-pura sudah membaca isi fotonya dan JANGAN minta klien kirim ulang.\n   - `main_material` / `revision_target` (dengan teks hasil baca Vision): Tanggapi langsung berdasarkan fakta teks yang terbaca di gambar, lalu tanyakan hal yang masih kurang jelas saja.\n   - `payment_proof`: DILARANG mengonfirmasi pembayaran berhasil/lunas. Sampaikan singkat bahwa pembayaran sedang dicek tim dan akan segera dikabari.\n2. Jika gambar tidak terbaca / model belum mendukung pembacaan otomatis: sampaikan dengan sopan agar klien mengirim potongan yang lebih jelas atau mengetik poin utamanya.',
    '[{"user": "Ini saya kirim 8 foto dokumentasi kegiatan KKN buat laporan ya kak", "assistant": "Siap Kak, 8 foto dokumentasinya sudah kami terima dan tersimpan aman buat bahan laporan tim ya. Ada tambahan catatan lain?"}]'::jsonb,
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_skills s
      WHERE s.agent_id = a.id
        AND LOWER(s.name) = LOWER('Deteksi & Filter Gambar (Bukti Bayar, Soal vs Dokumentasi)')
  )
ON CONFLICT DO NOTHING;

-- 2. Knowledge Base: SOP Fleksibilitas Pembayaran (DP Lebih Besar & Langsung Lunas)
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
    md5(a.id::text || ':kb-jokiin35:sop_fleksibilitas_pembayaran')::uuid,
    a.id,
    'SOP Fleksibilitas Pembayaran (DP Lebih Besar & Langsung Lunas)',
    'pembayaran',
    ARRAY['dp','lunas','langsung lunas','setengahnya','50%','dp lebih besar','minimal dp','qris','bayar semua','full'],
    E'Aturan Fleksibilitas Pembayaran JOkiin35:\n1. Standar pemesanan menawarkan DP 20–30% (kecuali layanan cek Turnitin/iThenticate/GPTZero yang wajib lunas di awal 100%).\n2. Klien BOLEH memilih bayar LANGSUNG LUNAS di awal (100%) meskipun awalnya ditawari DP — sistem akan otomatis menerbitkan QRIS dinamis sesuai nominal lunas.\n3. Klien BOLEH memilih DP LEBIH BESAR dari yang ditawarkan (mis. ditawarkan DP Rp20.000 lalu klien minta DP setengahnya Rp40.000 atau DP 50%) — sistem akan otomatis menerbitkan QRIS dinamis sesuai nominal yang diminta.\n4. Perubahan dari DP ke DP lebih besar / lunas juga tetap didukung sebelum klien membayar meski QRIS awal sudah sempat dikirim.\n5. Klien TIDAK boleh meminta DP di bawah batas minimal yang ditawarkan; tolak sopan dan ingatkan batas minimal DP serta opsi langsung lunas.',
    'manual',
    '',
    TRUE
FROM ai_agents a
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id
        AND LOWER(kb.title) = LOWER('SOP Fleksibilitas Pembayaran (DP Lebih Besar & Langsung Lunas)')
  )
ON CONFLICT DO NOTHING;

-- 3. Training Examples (4 Q&A ringkas natural)
WITH seed_qa(slug, user_message, ideal_reply, notes) AS (
    VALUES
    ('flex_full_upfront',
     'Kak saya nggak usah DP deh, mau langsung bayar lunas aja sekalian.',
     'Bisa banget Kak. Langsung kami buatkan QRIS sesuai nominal lunasnya ya, nanti begitu masuk langsung kami proses.',
     'Fleksibilitas bayar langsung lunas di awal'),
    ('flex_higher_dp',
     'Kak saya mau DP setengahnya aja langsung 40k ya biar sisanya ringan.',
     'Bisa Kak, langsung kami kirimkan QRIS baru sebesar Rp40.000 ya. Sisanya baru dilunasi setelah tugasnya selesai.',
     'Fleksibilitas DP lebih besar dari nominal minimal'),
    ('flex_dp_too_low',
     'Boleh DP 10k dulu aja nggak kak?',
     'Maaf Kak, untuk pesanan ini minimal DP-nya Rp20.000 ya. Kalau mau DP lebih besar atau langsung lunas juga bisa banget. Mau lanjut di nominal berapa, Kak?',
     'Penolakan sopan DP di bawah batas minimal'),
    ('img_bulk_docs',
     'Ini saya kirim 8 foto dokumentasi kegiatan lapangan buat dimasukkan ke laporan ya kak.',
     'Siap Kak, 8 foto dokumentasinya sudah kami terima dan tersimpan aman buat bahan laporan tim. Ada keterangan tambahan lainnya?',
     'Smart Image Gate: >5 foto dokumentasi dilewati Vision AI')
)
INSERT INTO ai_training_examples (
    id,
    agent_id,
    skill_id,
    user_message,
    ideal_reply,
    notes,
    source,
    is_active
)
SELECT
    md5(a.id::text || ':qa-payflex-img:' || q.slug)::uuid,
    a.id,
    NULL,
    q.user_message,
    q.ideal_reply,
    q.notes,
    'payment_flex_image_gate',
    TRUE
FROM ai_agents a
CROSS JOIN seed_qa q
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples e
      WHERE e.agent_id = a.id
        AND e.source = 'payment_flex_image_gate'
        AND LOWER(e.user_message) = LOWER(q.user_message)
  )
ON CONFLICT DO NOTHING;
