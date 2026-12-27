# Intent: Visual QRIS Dinamis Menggunakan Template Resmi Standee GoPay

## Tujuan
Mengubah hasil gambar QRIS dinamis agar menggunakan **template resmi standee GoPay** secara utuh (logo QRIS, logo GPN, nama merchant, NMID, `SATU QRIS UNTUK SEMUA`, `Dicetak oleh`, `Versi cetak`, dan sudut merah asli), mengganti hanya matriks QR dengan QR dinamis sesuai nominal, serta menyisipkan ruang putih bersih tepat di bawah kotak QR untuk menampilkan **jumlah nominalnya saja** (mis. **`Rp 50.000`**).

## Keputusan Produk (Terkonfirmasi)
1. **Posisi Nominal:** Menyisipkan celah putih bersih tepat di bawah kotak QR sehingga tinggi gambar bertambah ~70 px (pada lebar 600 px) tanpa menghapus atau menimpa teks *"SATU QRIS UNTUK SEMUA"* maupun footer resmi GoPay.
2. **Isi Teks:** Hanya menampilkan **jumlah nominal saja** (mis. `Rp 50.000`) dengan tipografi tegas gelap senada desain GoPay, tanpa kode invoice atau kotak warna mencolok.
3. **Pembaruan Template:** Setiap upload gambar QRIS baru di `/settings` otomatis menyimpan gambar tersebut di `E:\projekgowa\.local\qris_template\` sebagai template background baru dengan deteksi bounding box kotak QR otomatis (fallback ke kartu standar bila hanya input teks string QRIS tanpa gambar).

## Kriteria Sukses
- Standee GoPay yang dilampirkan pengguna (`600×845`) aktif di `gowa_biz_dev` dan tersimpan di `E:\projekgowa\.local\qris_template\`.
- Round-trip decode `gozxing` cocok persis dengan payload EMVCo dinamis (Tag `54`) pada seluruh nominal uji.
- Inspeksi visual PNG hasil render bersih tanpa potongan/garis sambung janggal.
- Pratinjau `/settings` & `#pay-<nominal>` di `/inbox` (read-only, tanpa kirim WA nyata) bebas console error dan HTTP 4xx/5xx pada endpoint QRIS.
