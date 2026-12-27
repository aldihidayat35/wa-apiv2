# Intent: Pusat Pelatihan AI Multi-Brand (`Pelatihan AI` `/ai-training`)

## Tujuan
Memisahkan ruang kerja **Pelatihan AI** menjadi halaman tersendiri (`/ai-training`, grup **CRM** sidebar) bertema Mint Pop yang menerapkan **Arsitektur Multi-Brand AI Agent**:
- 1 API Key SumoPod terpusat (dikelola di `/automation`)
- **AI Agent Manager** yang me-route tiap **Sesi WhatsApp GOWA** ke **Brand AI Agent** miliknya
- Isolasi data permanen per `agent_id`: **Personality**, **Skills**, **Knowledge Base** (manual + upload `.txt`/`.md`/`.csv`/`.json`/`.docx`/`.pdf` + backup JSON), **Memory** per pelanggan (manual + preferensi otomatis aman), dan **Hasil Pelatihan** (*few-shot examples* + Simulator Multi-Turn transparan).

## Keputusan Produk (Terkonfirmasi)
1. **Pemisahan Halaman:** Tambah menu **`Pelatihan AI`** (`/ai-training`) di grup **CRM**; halaman **`AI & Otomasi`** (`/automation`) bersih untuk konfigurasi SumoPod, tes koneksi, toggle AI global, riwayat panggilan AI, dan jadwal pengingat.
2. **Brand Awal:** Brand #1 **`Akademik`** otomatis dibuat dari instruksi sapaan & KB `sapaan-awal` yang sudah aktif, lalu ditautkan ke sesi `wajoki2`. Kontak tes `089529537100` (`Aldi Hidayat`) tetap menjadi satu-satunya chat `auto` (kontak lain tetap `manual`).
3. **Smart Retrieval & Memory:** Backend memilih Skill Core + top skill & data KB relevan + memori pelanggan + contoh pelatihan terkait per pesan masuk. Tab Memory mendukung catatan manual maupun update otomatis preferensi ringan (menolak mutlak key keuangan/pembayaran/file).

## Batasan & Di Luar Ruang Lingkup
- Ringan untuk VPS 2 vCPU / 2 GB RAM (PostgreSQL scoring/keyword retrieval, tanpa vector DB eksternal).
- Tidak mencakup audit ulang `UPDATE_UI_Mint_Pop.md` atau fine-tuning bobot model LLM.
