# Intent: Template Chat dengan Gambar WebP, Paket per Sesi, CRUD Lengkap & Backup JSON

## Konteks & Tujuan
Pemilik bisnis membutuhkan halaman `/templates` yang mampu menampung template balasan cepat dengan lampiran gambar (seperti QRIS pembayaran dan banner layanan), mengelompokkannya ke dalam **paket template** per sesi WhatsApp, melakukan manajemen penuh (detail, tambah, edit, aktif/nonaktif, hapus), serta mencadangkan/memulihkan seluruh template melalui file JSON v1.0 (`chat-templates-backup-2026-12-27.json`).

## Keputusan Produk (Terkonfirmasi)
1. **Integrasi Chat (`/inbox`):** Quick template pill otomatis memfilter template aktif sesuai paket yang ditetapkan pada sesi WhatsApp aktif. Mengklik pill memuat **teks + preview gambar** ke composer (dapat dilepas dengan tombol `×`), lalu tombol **Kirim** langsung mengirim gambar + caption ke WhatsApp melalui `POST /api/v1/gowa/chats/{jid}/send-template`.
2. **Data Awal:** Di database live `gowa_biz_dev`, hapus 4 template dummy lama (`salam`, `tanya`, `payment`, `send`) dan impor seluruh 8 template asli dari `chat-templates-backup-2026-12-27.json` (`ANIMASI`, `ARTIKEL`, `CEK`, `MAKALAH`, `PARAFRASE`, `PAY`, `PPT`, `PROJEK`). Jangan mengubah `seed.Run` agar pengujian otomatis `gowa_biz_test` tetap stabil.
3. **Pengaturan Paket Sesi & Impor:** Paket template untuk setiap sesi WhatsApp dapat diubah dari **kedua tempat**: halaman `/templates` dan kartu sesi di `/integrations`. Impor JSON membuat paket baru secara otomatis jika `package_name` belum ada, serta memperbarui (upsert) template bila `code` sudah ada.

## Penyimpanan Media & Keamanan
- Gambar template dikonversi otomatis ke **WebP** (`convertImageToWebP`, reuse helper media chat) dan disimpan di disk (`E:\projekgowa\.local\template_media\`), **bukan** sebagai base64 di PostgreSQL.
- Hanya gambar raster (`image/jpeg`, `image/png`, `image/gif`, `image/webp`, dll.) yang diterima; file non-gambar ditolak.
- File lama dihapus dari disk saat gambar diganti atau template dihapus.
- Endpoint `/templates/export` dan `/templates/import` didaftarkan sebelum `/templates/{id}` di router Chi.

## Kriteria Sukses
- Migrasi `0005_template_packages_and_media.sql` berjalan idempoten.
- Pengujian Go (`TestTemplatesPackagesMediaImportExportAndSessionAssign` + `go test ./...`) dan build frontend (`tsc --noEmit && npm run build`) lulus.
- `gowa_biz_dev` memiliki tepat 8 template aktif + 8 file `.webp` di `template_media/` (0 template dummy lama).
- Verifikasi read-only di AGY Browser pada `/templates`, `/integrations`, dan `/inbox` (tanpa klik Kirim ke kontak nyata) bebas error console dan HTTP 4xx/5xx.
