-- 0023_sop_15_services_catalog_and_kb.sql
-- Implementasi SOP Layanan & Instruksi Katalog (Jasa 01–15) + konfirmasi admin:
--   1. Tambah katalog Cek iThenticate (Rp25.000), Parafrase >=200 hal <15% (Rp110.000) & <10% (Rp125.000)
--   2. Selaraskan batas Video Animasi (<180s Rp60k/m vs >=180s Rp50k/m proporsional per detik) & wajib lunas cek
--   3. Tanamkan 4 Knowledge Base SOP khusus per rumpun bidang jasa (01–15) + sinkronisasi 2 KB lama
--   4. Perbarui skill pembayaran (wajib lunas 100% di awal tanpa DP untuk jasa pengecekan)
--   5. Sinkronisasi 4 Q&A terdampak + tambah +10 Q&A SOP ringkas natural (source='sop_15_services')
-- 100% idempoten, anonim, bebas PII, dan memakai "tim" (bukan "owner") ke klien.

-- =============================================================================
-- 1. KATALOG PRODUK (services)
-- =============================================================================
INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000223'::uuid,
    b.id,
    'CEK-ITHENTICATE',
    'Cek iThenticate',
    'Pengecekan Plagiasi & AI',
    'turnitin',
    'dokumen',
    25000,
    1,
    0,
    TRUE,
    TRUE,
    'Pengecekan plagiasi dokumen menggunakan iThenticate. Wajib lunas di awal (tanpa DP).',
    '{"template_code":"CEK","required_fields":[{"key":"file","label":"File Dokumen Final","aliases":["file","dokumen","naskah"],"required":true}]}'::jsonb
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'CEK-ITHENTICATE'
         OR s.id = '00000000-0000-4000-8000-000000000223'::uuid
  )
ON CONFLICT DO NOTHING;

INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000224'::uuid,
    b.id,
    'PRF-200P-15',
    'Parafrase Turnitin (≥ 200 Halaman, Target < 15%)',
    'Jasa Parafrase (Turnitin)',
    'parafrase',
    'dokumen',
    110000,
    4,
    1,
    TRUE,
    TRUE,
    'Dokumen mulai 200 halaman, target similarity 15% ke bawah (Rp95.000 + Rp15.000 = Rp110.000).',
    COALESCE((SELECT s2.form_config FROM services s2 WHERE s2.brand_id = b.id AND UPPER(s2.code) = 'PRF-20' LIMIT 1), '{}'::jsonb)
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'PRF-200P-15'
         OR s.id = '00000000-0000-4000-8000-000000000224'::uuid
  )
ON CONFLICT DO NOTHING;

INSERT INTO services (
    id, brand_id, code, name, category, skill_required, unit, base_price,
    duration_days, revision_limit, is_fixed_price, is_active, description, form_config
)
SELECT
    '00000000-0000-4000-8000-000000000225'::uuid,
    b.id,
    'PRF-200P-10',
    'Parafrase Turnitin (≥ 200 Halaman, Target < 10%)',
    'Jasa Parafrase (Turnitin)',
    'parafrase',
    'dokumen',
    125000,
    5,
    1,
    TRUE,
    TRUE,
    'Dokumen mulai 200 halaman, target similarity 10% ke bawah (Rp95.000 + Rp30.000 = Rp125.000).',
    COALESCE((SELECT s2.form_config FROM services s2 WHERE s2.brand_id = b.id AND UPPER(s2.code) = 'PRF-20' LIMIT 1), '{}'::jsonb)
FROM brands b
WHERE b.id = '00000000-0000-4000-8000-000000000101'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM services s
      WHERE UPPER(s.code) = 'PRF-200P-10'
         OR s.id = '00000000-0000-4000-8000-000000000225'::uuid
  )
ON CONFLICT DO NOTHING;

UPDATE services
SET name = 'Parafrase Turnitin (≥ 200 Halaman, Target < 20%)',
    is_fixed_price = TRUE,
    description = 'Dokumen mulai 200 halaman, target similarity 20% ke bawah (Rp95.000).',
    updated_at = NOW()
WHERE brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND UPPER(code) = 'PRF-200P';

UPDATE services
SET name = 'Video Animasi (< 3 Menit)',
    description = 'Durasi di bawah 3 menit (< 180 detik): Rp60.000/menit, dihitung proporsional per detik (detik × Rp60.000 ÷ 60) tanpa pembulatan 10 detik.',
    updated_at = NOW()
WHERE brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND UPPER(code) = 'VID-ANIM-S';

UPDATE services
SET name = 'Video Animasi (≥ 3 Menit)',
    description = 'Mulai tepat 3 menit (≥ 180 detik): tarif khusus Rp50.000/menit untuk seluruh durasi, dihitung proporsional per detik (detik × Rp50.000 ÷ 60). Contoh: 3 menit = Rp150.000.',
    updated_at = NOW()
WHERE brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND UPPER(code) = 'VID-ANIM-L';

UPDATE services
SET description = RTRIM(COALESCE(description, '')) || ' Wajib lunas di awal (tanpa DP).',
    updated_at = NOW()
WHERE brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND UPPER(code) IN ('CEK-TURNITIN', 'CEK-TURNITIN-PLUS', 'CEK-AI-GPTZERO')
  AND LOWER(COALESCE(description, '')) NOT LIKE '%wajib lunas%';

-- =============================================================================
-- 2. KNOWLEDGE BASE (4 SOP BARU + SINKRONISASI 2 KB LAMA)
-- =============================================================================
WITH seed_sop_kb(slug, title, category, tags, content) AS (
    VALUES
    ('sop_01_03',
     'SOP Jasa 01–03: Parafrase Turnitin, Cek Plagiasi (Turnitin/iThenticate), & Cek AI (GPTZero)',
     'sop',
     ARRAY['parafrase','turnitin','ithenticate','cek plagiasi','cek ai','gptzero','drillbit','200 halaman','lunas','estimasi','10 menit','selisih','similarity'],
     E'SOP Pengecekan & Parafrase (Jasa 01–03):\n\n01. Parafrase Turnitin:\n- Minta file terlebih dahulu, periksa jumlah halaman, dan tanyakan target similarity.\n- Tarif:\n  - Di bawah 200 halaman: <=20% Rp65.000 | <=15% Rp85.000 | <=10% Rp95.000.\n  - Mulai 200 halaman: <=20% Rp95.000 | <=15% Rp110.000 (+Rp15.000) | <=10% Rp125.000 (+Rp30.000; tambahan tidak dijumlahkan).\n- Tawarkan DP atau pelunasan; proses dimulai setelah pembayaran terverifikasi.\n- Jika klien bertanya soal hasil kampus berbeda: "Dari pengalaman kami, selisihnya biasanya sekitar 1–3 poin persentase, Kak. Hasil di kampus bisa berbeda, jadi selisih itu hanya perkiraan."\n\n02. Cek Plagiasi:\n- Tanyakan pilihan: "Bisa, Kak. Mau cek menggunakan Turnitin (Rp10.000) atau iThenticate (Rp25.000)?"\n- Setelah platform dipilih, langsung minta file final dan ingatkan bahwa kesalahan pengiriman file menjadi tanggung jawab klien (pastikan versi final sebelum diproses).\n\n03. Cek AI:\n- Layanan tersedia menggunakan GPTZero (Rp12.000/dokumen).\n- Jika klien meminta DrillBit atau platform lain: "Maaf, Kak, DrillBit belum tersedia. Untuk cek AI, kami menyediakan GPTZero. Mau menggunakan GPTZero?"\n\nPembayaran & Estimasi Jasa Pengecekan:\n- WAJIB LUNAS 100% DI AWAL untuk Turnitin, iThenticate, dan GPTZero. JANGAN menawarkan atau menerima DP.\n- Estimasi ikut antrean, paling cepat sekitar 10 menit. Untuk perkiraan paling lama gunakan periode berikutnya tanpa menjanjikan jam pasti: pesan pagi -> siang, siang -> sore, sore -> malam, malam -> pagi berikutnya.'),

    ('sop_04_05',
     'SOP Jasa 04–05: Pembuatan Proposal & Pembuatan Bab IV',
     'sop',
     ARRAY['proposal','skripsi','bab 1','bab 2','bab 3','bab 4','bab iv','acc judul','mini proposal','mini riset','panduan kampus','rnd','r&d','produk penelitian','olah data','bab 5','abstrak'],
     E'SOP Proposal & Bab IV (Jasa 04–05):\n\n04. Pembuatan Proposal (Bab 1–3):\n1. Tanyakan apakah judul sudah di-ACC dosen dan apakah sudah ada mini proposal / mini riset. Catat status persetujuan judul agar tim tahu apakah judul masih bisa berubah.\n2. Jika ada mini proposal/mini riset, minta filenya. Jika belum ada, minta judul yang sudah disetujui (atau catat jika belum ACC).\n3. Minta panduan penulisan proposal/skripsi dari kampus untuk acuan format & sistematika.\n4. Sampaikan urutan paket katalog lengkap: Proposal lengkap gratis revisi 1x (Rp350.000), Proposal lengkap sampai ACC (Rp750.000), Per bab gratis revisi 1x (Rp175.000/bab), Per bab sampai ACC (Rp275.000/bab).\n5. Jelaskan pengecualian revisi sebelum klien menyetujui paket: perubahan judul setelah proposal dibuat di luar revisi gratis.\n\n05. Pembuatan Bab IV:\n1. Pastikan proposal sudah final atau masih menunggu revisi, serta tanyakan apakah data penelitian sudah tersedia dan sudah diolah.\n2. Khusus penelitian R&D, tanyakan apakah produk penelitian sudah ada. Catat status produk bersama status proposal & olah data untuk tim pengerja.\n3. Jika klien keberatan harga, jelaskan nilai paket Rp800.000: sudah termasuk olah data + bonus Bab V dan abstrak.'),

    ('sop_06_11',
     'SOP Jasa 06–11: Makalah, PPT, Artikel, Review Jurnal, Review Buku, & Pembuatan Jurnal',
     'sop',
     ARRAY['makalah','cover','ppt','powerpoint','presentasi','slide','artikel','jurnal','pembuatan jurnal','review jurnal','cjr','review buku','cbr','tujuan penggunaan','format review'],
     E'SOP Karya Tulis & Presentasi (Jasa 06–11):\n\n06. Pembuatan Makalah:\n- Klien baru: minta contoh cover atau contoh makalah dari kampus sebagai acuan.\n- Klien lama: periksa file terdahulu yang relevan terlebih dahulu; jika belum ketemu, tanyakan riwayat pemesanan sebelum meminta file lagi.\n\n07. Pembuatan PPT (PowerPoint):\n- Jangan meminta ulang materi yang sudah dikirim.\n- Jalur Dokumen: minta makalah/skripsi/proposal/file sumber dan pastikan bagian yang dipresentasikan.\n- Jalur Topik: catat topik, instruksi dosen, minimal slide, dan tema yang diinginkan.\n- Jika tidak ada aturan khusus dari klien/dosen, catat bahwa format bebas.\n\n08. Pembuatan Artikel & 11. Pembuatan Jurnal (Rp65.000, jasa sama):\n- Tanyakan tujuan penggunaan artikel/jurnal (tugas kuliah / publikasi) dan template yang diikuti.\n- Simpan tujuan penggunaan dan sumber materi di catatan internal tim pengerja.\n\n09. Review Jurnal (CJR, Rp35.000/jurnal):\n- Minta file jurnal jika belum ada, dan tanyakan: "Ada format review khusus dari dosen, Kak, atau boleh pakai format standar?"\n\n10. Review Buku (CBR, Rp45.000/buku):\n- Pastikan buku yang ditinjau dan tanyakan format khusus vs standar. Jika format khusus, minta file contoh dan kaitkan dengan buku tersebut.'),

    ('sop_12_15',
     'SOP Jasa 12–15: Video Animasi, Video Editing, Desain Grafis, & Pemodelan 3D',
     'sop',
     ARRAY['animasi','video animasi','durasi','detik','180 detik','3 menit','proporsional','video editing','adobe animate','canva','desain grafis','poster','3d','3d modeling','pemodelan 3d','blender','sketchup','referensi visual'],
     E'SOP Kreatif, Multimedia, & Aturan Umum (Jasa 12–15):\n\n12. Pembuatan Video Animasi:\n- Tanyakan apakah ingin animasi berbasis AI atau aplikasi tertentu (catat nama aplikasi bila ada).\n- Pastikan durasi & minta referensi gaya visual (bila belum ada, sarankan cari contoh di media sosial & kirim link).\n- Hitung biaya proporsional per detik TANPA pembulatan kelipatan 10 detik:\n  - Di bawah 180 detik (< 3 menit): detik × Rp60.000 ÷ 60.\n  - Mulai 180 detik (≥ 3 menit): detik × Rp50.000 ÷ 60 untuk seluruh durasi.\n  - Contoh hitungan tepat: 45 detik = Rp45.000 | 1 menit 30 detik = Rp90.000 | 1 menit 35 detik (95s) = Rp95.000 | 2 menit 30 detik (150s) = Rp150.000 | 3 menit (180s) = Rp150.000 | 3 menit 30 detik (210s) = Rp175.000.\n\n13. Video Editing:\n- Tanyakan aplikasi yang diinginkan, materi video, dan hasil yang diinginkan (catat mis. Canva).\n- Jika klien belum menentukan aplikasi, tawarkan Adobe Animate terutama untuk kebutuhan animasi.\n\n14. Desain Grafis:\n- Tanyakan aplikasi pilihan klien, jenis desain, dan referensi visual; catat ketentuan khusus untuk tim desain.\n\n15. Pemodelan 3D:\n- Tanyakan aplikasi yang diinginkan dan objek yang dibuat; minta referensi bila tersedia dan catat detail teknis untuk tim.\n\nAturan Percakapan Global:\n- Tanyakan hanya informasi yang masih kurang; pisahkan catatan tiap pesanan; gunakan label seperti "Orderan 01" di chat dan simpan kode teknis hanya untuk internal tim.')
)
INSERT INTO ai_knowledge_items (
    id, agent_id, title, category, tags, content, source_type, source_filename, is_active
)
SELECT
    md5(a.id::text || ':kb-sop15:' || k.slug)::uuid,
    a.id,
    k.title,
    k.category,
    k.tags,
    k.content,
    'manual',
    '',
    TRUE
FROM ai_agents a
CROSS JOIN seed_sop_kb k
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_knowledge_items kb
      WHERE kb.agent_id = a.id AND LOWER(kb.title) = LOWER(k.title)
  )
ON CONFLICT DO NOTHING;

-- Sinkronisasi KB lama: Panduan Teknis Video Animasi
UPDATE ai_knowledge_items kb
SET content = E'Standar Produksi Video Animasi & Editing JOkiin35:\n1. Tarif katalog video animasi (dihitung proporsional per detik tanpa pembulatan 10 detik):\n   - Di bawah 3 menit (< 180 detik): Rp60.000/menit (detik × Rp60.000 ÷ 60).\n   - Mulai tepat 3 menit (≥ 180 detik): tarif khusus Rp50.000/menit untuk seluruh durasi (detik × Rp50.000 ÷ 60). Contoh: 3 menit = Rp150.000, 1 menit 35 detik = Rp95.000, 5 menit = Rp250.000.\n   - Video editing (Adobe Flash, Adobe Animate, Canva, dll.) mulai Rp50.000.\n2. Voice Over (VO), naskah, storyboard, dan aset gambar dari klien sangat diterima dan mempercepat proses pengerjaan.\n3. Jika klien ingin mempersingkat durasi agar masuk budget, lakukan efisiensi/pemotongan naskah — JANGAN mempercepat tempo VO karena mengurangi kualitas audio.\n4. Video animasi dari materi PPT bukan sekadar rekam layar PPT, melainkan diolah menjadi animasi bergerak dengan narasi penjelasan.\n5. Format hasil standar adalah .mp4; format khusus seperti .swf/.fla bisa diminta sejak awal sesuai ketentuan kampus.\n6. Jika ukuran file hasil terlalu besar atau klien meminta versi PDF/Word pendamping, kirimkan melalui link Google Drive.',
    updated_at = NOW()
FROM ai_agents a
WHERE kb.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND LOWER(kb.title) = LOWER('Panduan Teknis Video Animasi, VO, & Media Pembelajaran');

-- Sinkronisasi KB lama: FAQ Turnitin, Cek AI (GPTZero), Parafrase
UPDATE ai_knowledge_items kb
SET content = E'FAQ Pengecekan Plagiasi, AI Detector, Parafrase, & Sitasi:\n1. Pembeda layanan cek (SEMUA WAJIB LUNAS 100% DI AWAL, tanpa DP):\n   - Cek Plagiasi Turnitin: Rp10.000/dokumen (opsi paket lainnya Rp30.000).\n   - Cek Plagiasi iThenticate: Rp25.000/dokumen.\n   - Cek AI GPTZero: Rp12.000/dokumen (DrillBit belum tersedia).\n   - Ingatkan klien bahwa kesalahan kirim file menjadi tanggung jawab klien (pastikan file final).\n   - Estimasi: ikut antrean, paling cepat ±10 menit; perkiraan paling lama periode berikutnya (pagi→siang, siang→sore, sore→malam, malam→pagi berikutnya).\n2. Tarif parafrase Turnitin (DP atau lunas di awal):\n   - Di bawah 200 halaman: <20% Rp65.000, <15% Rp85.000, <10% Rp95.000.\n   - Mulai 200 halaman: <20% Rp95.000, <15% Rp110.000, <10% Rp125.000.\n   - Jika hasil kampus berbeda, selisihnya perkiraan sekitar 1–3 poin persentase.\n3. Paket penurunan AI detector sekaligus plagiasi Turnitin: minta file dokumen dan target persen terlebih dahulu agar dicek estimasi biayanya oleh tim.\n4. Pengerjaan & perapian dilakukan rapi secara manual sesuai panduan kampus (bukan asal tempel AI).\n5. Filter exclude quotes / daftar pustaka dapat disesuaikan. Untuk wajib no-repository, cek ketersediaan slot no-repo terlebih dahulu ke tim.\n6. Mendukung ketentuan referensi (mis. 5 tahun terakhir), gaya sitasi (APA/IEEE/dll.), serta manajemen referensi Mendeley/Zotero — cukup cantumkan di form pemesanan.',
    tags = ARRAY['turnitin','ithenticate','plagiat','plagiasi','gptzero','cek ai','ai detector','drillbit','no repo','non repo','repository','exclude','parafrase','manual','referensi','daftar pustaka','5 tahun','apa','ieee','mendeley','zotero','lunas','10 menit'],
    updated_at = NOW()
FROM ai_agents a
WHERE kb.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND LOWER(kb.title) = LOWER('FAQ Turnitin, Cek AI (GPTZero), Parafrase, & Ketentuan Referensi');

-- =============================================================================
-- 3. SKILL PEMBAYARAN (TAMBAH PENGECUALIAN WAJIB LUNAS JASA PENGECEKAN)
-- =============================================================================
UPDATE ai_skills s
SET instructions = E'1. KHUSUS jasa pengecekan (Cek Turnitin, Cek iThenticate, Cek AI GPTZero): WAJIB LUNAS 100% di awal (tanpa DP). JANGAN menawarkan atau menerima DP untuk jasa pengecekan. Proses dimulai setelah pelunasan terverifikasi.\n2. Untuk layanan selain pengecekan: hanya jelaskan DP setelah kebutuhan lengkap dan klien menyatakan cukup atas ringkasan terkini. Gunakan nominal DP bulat 20–30% sesuai angka yang ditetapkan sistem dan jelaskan sisanya dibayar setelah tugas selesai.\n3. Jangan kirim QRIS sebelum klien menyetujui nominal pembayaran.\n4. Saat klien mengabarkan sudah bayar, balas singkat "Terima kasih Kak, kami cek dulu pembayarannya ya." — jangan mengonfirmasi lunas sebelum ACC langsung pada notifikasi pembayaran.',
    trigger_keywords = ARRAY['dp','bayar','qris','transfer','tf','sudah bayar','lunas','harga','biaya','pelunasan','turnitin','ithenticate','gptzero','cek ai'],
    updated_at = NOW()
FROM ai_agents a
WHERE s.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND LOWER(s.name) = LOWER('Penjelasan DP 20–30% & Verifikasi Manual');

-- =============================================================================
-- 4. SINKRONISASI 4 Q&A LAMA + TAMBAH +10 Q&A SOP BIDANG JASA (sop_15_services)
-- =============================================================================
WITH sync_qa(user_message, ideal_reply) AS (
    VALUES
    ('Halo admin, mau cek plagiasi Turnitin bisa? Berapa per file?',
     'Bisa Kak, Turnitin Rp10.000/file (opsi lain Rp30.000), wajib lunas di awal. Pastikan kirim file final ya Kak.'),
    ('Kak bisa cek AI GPTZero nggak? Harganya berapa?',
     'Bisa Kak, GPTZero Rp12.000/file, wajib lunas di awal. Pastikan kirim file final ya Kak.'),
    ('Kak dokumen skripsi saya lebih dari 200 halaman mau diparafrase bisa?',
     'Bisa Kak, mulai 200 halaman: <20% Rp95.000, <15% Rp110.000, <10% Rp125.000. Kirim filenya dulu ya Kak.'),
    ('Kak bisa buat video animasi 2D durasi 2 menit? Kira-kira berapa?',
     'Bisa banget Kak, di bawah 3 menit Rp60.000/menit jadi Rp120.000 (hitung per detik). Sudah ada materinya Kak?')
)
UPDATE ai_training_examples ex
SET ideal_reply = q.ideal_reply,
    updated_at = NOW()
FROM ai_agents a, sync_qa q
WHERE ex.agent_id = a.id
  AND a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND LOWER(ex.user_message) = LOWER(q.user_message)
  AND ex.ideal_reply IS DISTINCT FROM q.ideal_reply;

WITH seed_sop_qa(key_slug, user_message, ideal_reply, notes) AS (
    VALUES
    ('sop_ithenticate',
     'Kak bisa cek plagiasi pakai iThenticate nggak? Berapa?',
     'Bisa Kak, cek iThenticate Rp25.000/file ya, wajib lunas di awal. Pastikan kirim file finalnya ya Kak soalnya salah kirim file jadi tanggung jawab klien.',
     'SOP 02: Cek iThenticate Rp25.000 wajib lunas + tanggung jawab file final'),
    ('sop_cek_plagiasi_pilih',
     'Kak mau cek plagiasi bisa?',
     'Bisa Kak. Mau cek pakai Turnitin (Rp10.000) atau iThenticate (Rp25.000)? Wajib lunas di awal ya Kak.',
     'SOP 02: Tawarkan pilihan Turnitin vs iThenticate'),
    ('sop_drillbit_tolak',
     'Kak bisa cek AI pakai DrillBit nggak?',
     'Maaf Kak, DrillBit belum tersedia. Untuk cek AI kami pakai GPTZero (Rp12.000, lunas di awal). Mau pakai GPTZero?',
     'SOP 03: Tolak sopan DrillBit dan arahkan ke GPTZero'),
    ('sop_cek_estimasi',
     'Cek plagiasi Turnitin berapa lama selesainya kak?',
     'Ikut antrean ya Kak, paling cepat sekitar 10 menit. Kalau pesan pagi estimasi siang, siang ke sore, sore ke malam, dan malam ke pagi berikutnya.',
     'SOP 02–03: Estimasi ±10 menit / periode berikutnya tanpa janji jam'),
    ('sop_cek_dp_tolak',
     'Cek Turnitin atau GPTZero boleh DP dulu nggak kak?',
     'Maaf Kak, semua jasa pengecekan (Turnitin, iThenticate, GPTZero) wajib lunas di awal ya, belum bisa DP. Begitu terkonfirmasi langsung kami proses.',
     'SOP 02–03: Jasa pengecekan wajib lunas 100% di awal tanpa DP'),
    ('sop_parafrase_selisih',
     'Kak kalau hasil Turnitin di kampus nanti beda sama hasil parafrase di sini gimana?',
     'Dari pengalaman kami selisihnya sekitar 1 sampai 3 poin persentase ya Kak. Hasil di kampus bisa beda, jadi selisih itu perkiraan saja.',
     'SOP 01: Penjelasan selisih kampus 1–3 poin persentase'),
    ('sop_parafrase_200_15',
     'Skripsi saya 220 halaman mau parafrase target di bawah 15% atau 10% berapa kak?',
     E'Untuk mulai 200 halaman tarifnya gini Kak:\n\n1. Di bawah 20%: Rp95.000\n2. Di bawah 15%: Rp110.000\n3. Di bawah 10%: Rp125.000\n\nKirim filenya dulu ya Kak biar kami cek.',
     'SOP 01: Tabel harga parafrase mulai 200 halaman'),
    ('sop_proposal_acc',
     'Kak saya mau buat proposal skripsi, langkah awalnya gimana?',
     'Judulnya sudah di-ACC dosen, Kak? Sudah ada mini proposal atau mini riset yang bisa dikirim? Sekalian panduan dari kampusnya ya.',
     'SOP 04: Cek status ACC judul, mini proposal, dan panduan kampus'),
    ('sop_bab4_rnd',
     'Kak mau pesan Bab 4 penelitian R&D bisa?',
     'Bisa Kak. Proposalnya sudah final, data sudah diolah, dan produk penelitian R&D-nya sudah ada belum Kak?',
     'SOP 05: Checklist Bab IV khusus penelitian R&D'),
    ('sop_animasi_3menit',
     'Kak video animasi durasi tepat 3 menit atau 1 menit 35 detik kena berapa ya?',
     'Mulai tepat 3 menit dapat tarif khusus Rp50.000/menit jadi Rp150.000 ya Kak. Kalau 1 menit 35 detik (95 detik) dihitung proporsional jadi Rp95.000.',
     'SOP 12: Batas >=180 detik Rp50k/menit & hitungan proporsional per detik')
)
INSERT INTO ai_training_examples (
    id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active
)
SELECT
    md5(a.id::text || ':sop15-qa:' || q.key_slug)::uuid,
    a.id,
    NULL,
    q.user_message,
    q.ideal_reply,
    q.notes,
    'sop_15_services',
    TRUE
FROM ai_agents a
CROSS JOIN seed_sop_qa q
WHERE a.brand_id = '00000000-0000-4000-8000-000000000101'::uuid
  AND a.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1 FROM ai_training_examples ex
      WHERE ex.agent_id = a.id AND LOWER(ex.user_message) = LOWER(q.user_message)
  )
ON CONFLICT DO NOTHING;
