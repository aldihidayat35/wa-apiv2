# Intent: Centralisasi 100% Pelatihan & Koreksi AI ke Halaman `/ai-training`

- **Outcome:** Menghapus seluruh prompt & kalimat pelatihan AI yang di-hardcode di kode backend Go, lalu memindahkan 100% kendali pelatihan (Kepribadian, Skills, Knowledge Base, Contoh Q&A) ke halaman **Pelatihan AI (`/ai-training`)** agar semua balasan chat dihasilkan langsung oleh LLM (`glm-5.3-flash`) dari materi yang dikelola Owner di UI.
- **User:** Owner yang mengelola perilaku AI per brand dan melakukan koreksi cepat dari hasil chat live.
- **Why now:** Agar saat tes chat live Owner dapat langsung melihat, mengubah, mematikan, atau mengoreksi cara AI membalas dari dashboard Ping! tanpa menyentuh kode backend.
- **Success:**
  1. Tidak ada lagi prompt/kalimat pelatihan bisnis yang di-hardcode di kode backend (`ai.go` / `agent_stage1.go`); backend hanya menjaga **aksi sistem & pagar keras** (validasi kolom wajib form, gerbang `GALI_KEBUTUHAN` sebelum DP, aturan nominal bulat DP 20–30%, generate/kirim gambar QRIS dinamis, notifikasi WA Owner & verifikasi **Reply `ACC`** → **Diproses**, isolasi riwayat klien/brand, serta sapaan tanpa nama profil/nomor owner).
  2. Seluruh panduan Tahap 1 & Tahap 2 untuk brand **Akademik** dipindahkan ke entri yang bisa diedit/dinonaktifkan/dihapus di `/ai-training` (Kepribadian, 5 Skills modular, 2 Knowledge Base, dan Contoh Pelatihan Q&A).
  3. Setiap giliran percakapan (termasuk alur Tahap 1 & Tahap 2) menggunakan LLM (`glm-5.3-flash` saat mode live) dengan konteks dari `/ai-training` + status tahap & riwayat order untuk menyusun balasan natural, sementara aksi DP/QRIS/verifikasi tetap dikunci gerbang backend.
  4. Di halaman **Chat (`/inbox`)**, bubble balasan AI/outbound teks memiliki tombol ringkas **“Koreksi AI”** untuk menyimpan pasangan `(pesan klien → balasan ideal)` langsung ke **Contoh Pelatihan** di `/ai-training`.
- **Constraint:** Alur Tahap 1 (brainstorming, DP 20–30%, QRIS dinamis, Reply `ACC` owner → Diproses) dan Tahap 2 (riwayat chat & order terisolasi) tetap lulus seluruh pengujian tanpa regresi; 6 pesanan lama tetap utuh.
- **Out of scope:** Perubahan alur setelah status **Diproses** (penyerahan hasil / revisi pasca-lunas), perubahan skema pembayaran, dan pelatihan otomatis untuk brand **Undangan Digital** (tetap kosong agar diisi sendiri oleh Owner).
