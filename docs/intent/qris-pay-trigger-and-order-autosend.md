# Intent: Trigger `#pay-<nominal>` QRIS Dinamis & 1-Klik Kirim QRIS DP/Pelunasan

## Tujuan
Mengintegrasikan QRIS dinamis GoPay langsung ke alur kerja penagihan harian di halaman Chat (`/inbox`) dan panel pesanan (`OrderControlPanel`):
1. Trigger `#pay-<nominal>` di kolom chat otomatis memunculkan pratinjau kartu QRIS dinamis + caption default Pengaturan QRIS (`{{amount}}` terisi), lalu dikirim saat Enter/Kirim. Klik pill `#pay` mengisi `#pay-` di kolom chat siap ketik nominal.
2. Tombol **Tagih DP** / **Tagih Pelunasan** (dan **Tagih Lunas**) pada pesanan menjadi **1-klik buat invoice + langsung kirim kartu QRIS dinamis** ke sesi WhatsApp aktif (tanpa modal tambahan, dengan ikon edit pesan opsional), plus centang opsional *"Langsung kirim QRIS tagihan awal ke WhatsApp"* saat membuat pesanan baru.

## Pengujian Live (Disetujui Pengguna)
- Pengirim: sesi `wajoki2` (`admin 2`).
- Target tes satu-satunya: kontak **Aldi** (`6289529537100@s.whatsapp.net`).
- Skenario Rp50:
  - Test A: `#pay-50` → pratinjau Rp50 → kirim QRIS Rp50 ke Aldi.
  - Test B: buat order tes `Tes QRIS Rp50` (Rp100, DP 50%, centang kirim QRIS awal) → tandai DP Rp50 lunas → Tab `Bayar` 1-klik **Buat & Kirim QRIS** Pelunasan Rp50 → batalkan/bersihkan order tes setelah selesai.

## Batasan & Di Luar Ruang Lingkup
- Tetap fallback ke template statis `#pay` / invoice teks jika QRIS dinonaktifkan di Pengaturan.
- Header multipart GOWA `/send/image` selalu menggunakan `Content-Type: image/png` yang eksplisit dan `device_id` sesi aktif.
- Di luar ruang lingkup: verifikasi mutasi bank/GoPay otomatis, perubahan desain kartu QRIS PNG, atau broadcast massal QRIS.
