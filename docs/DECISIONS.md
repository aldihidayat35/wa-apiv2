# DECISIONS — Keputusan Arsitektur & Bisnis

## Keputusan Teknis (Terkonfirmasi)
| ID | Keputusan | Alasan |
|---|---|---|
| D-01 | Toolchain portabel (`Go 1.27.5`, `sqlc v1.32.0`, `PostgreSQL 16.16`) di `E:\projekgowa\.tools\` | Drive `C:` hanya tersisa 3.62 GB; menjaga host bersih dan reproducible |
| D-02 | Pisahkan aplikasi bisnis (port `8080`) dari GOWA live eksisting (`whatsapp.exe` port `3001`) | Melindungi nomor WhatsApp aktif milik owner selama pengembangan & pengujian |
| D-03 | Gunakan `SIMULATION_MODE=true` untuk GOWA, AI SumoPod, dan Payment Gateway selama dev | Menghindari pengiriman pesan nyata & transaksi uang nyata sebelum otorisasi |
| D-04 | River + PostgreSQL 16 untuk antrean pekerjaan | Menghindari service Redis tambahan demi hemat RAM pada VPS 2 GB |
| D-05 | Nominal uang `BIGINT` rupiah, waktu `TIMESTAMPTZ` UTC, tampilan `Asia/Jakarta` | Bebas error pembulatan floating-point & konsisten lintas zona waktu |
| D-06 | `npm.cmd` / `npx.cmd` pada Windows PowerShell | ExecutionPolicy memblokir `npm.ps1` |
| D-07 | Nama sementara ruang kerja: **Ping!** (`01 Mint Pop` hanya penanda tema pada referensi) | Sesuai PRD 6.2 sampai owner mengatur branding final |

## Keputusan Bisnis Menunggu Pengesahan Owner (PRD Bagian 13)
| Parameter | Nilai Simulasi Sementara | Dampak |
|---|---|---|
| Daftar layanan, tarif tetap, batas paket, SLA, jam kerja | Paket video Rp500rb, Makalah Rp250rb, PPT Rp150rb, Web Landing Rp1jt | Harga yang boleh ditawarkan otomatis |
| Tarif & batas komisi pertama/ulang | Pertama 10% (maks Rp50rb), Ulang 5% (maks Rp25rb), dasar setelah diskon | Perhitungan komisi afiliasi |
| Minimum pencairan & ETA transfer manual | Min Rp50.000, estimasi 2 hari kerja | Pengajuan pencairan afiliasi |
| Konversi poin afiliasi | 1 poin = Rp1 (bisa diatur) | Tampilan saldo poin |
| Waktu komisi tersedia & perlakuan refund | Pending saat DP, Available saat lunas & semua file terkirim | Risiko chargeback/pembatalan |
| Identitas Payment Gateway produksi | Simulator lokal | Integrasi pembayaran nyata |
| Kredensial & kuota biaya SumoPod (`GLM-5.3-Flash`) | Simulator lokal | AI CS nyata & pembacaan media |
| Nomor WhatsApp bisnis produksi | Simulator lokal (device `ad` port `3001` tidak disentuh) | Pengiriman pesan nyata |
