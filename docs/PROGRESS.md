# PROGRESS — Aplikasi Bisnis Jasa melalui WhatsApp ("Ping!" / Mint Pop)

**Terakhir diperbarui:** 2026-12-27  
**Acuan utama:** `PRD_Aplikasi_Bisnis_WhatsApp.md` (Versi 2.0 · 27 Desember 2026)  
**Acuan visual:** Gambar referensi `Ping! · 01 Mint Pop` (`1586×992`, `media_1798337706383_8059d051.jpg`)  
**Progres Keseluruhan:** **16 / 16 Fase selesai (100% implementasi lokal; 3 integrasi eksternal berstatus `[S]` menunggu kredensial produksi)**

## Legenda Status
- `[ ]` Belum dikerjakan
- `[~]` Sedang dikerjakan
- `[x]` Selesai dan terverifikasi
- `[!]` Terhambat
- `[S]` Lulus simulasi, menunggu integrasi nyata

---

## Ringkasan Fase (F00–F15)

| Fase | Nama | Status | Catatan |
|---|---|---|---|
| F00 | Audit dan rencana implementasi | [x] | Repositori, environment, peta modul, dan 8 dokumen awal selesai |
| F01 | Fondasi aplikasi dan lingkungan reproduktif | [x] | Toolchain portabel di `E:\`, Go+Chi, PostgreSQL 16/pgx/sqlc/River, Docker/Caddy, migrasi & seed 2× idempoten |
| F02 | Sistem desain dan dashboard Mint Pop | [x] | Token visual, banner pesawat, 4 KPI, grafik batang (`0–25`), 5 viewport tanpa overflow, mode offline live WS |
| F03 | Identitas, izin, dan data inti | [x] | Auth bcrypt+cookie, RBAC server-side, U16/V05 lulus, nonaktifkan user langsung cabut sesi & WS |
| F04 | GOWA, pesan dan inbox | [x] | **LIVE GOWA v10.9.0 (`127.0.0.1:3001`, sesi `ad`)** terhubung penuh: Manajemen Sesi (QR/Pairing/Webhook/Reconnect/Logout/Hapus), 2.259 chat asli + nama WA, filter Semua/Personal/Grup/Arsip (`status@broadcast` disembunyikan), media/reply/edit/revoke/reaksi/pin/arsip/mute, kontak WA live, default `ai_mode='manual'`, AI nonaktif di grup |
| F05 | Katalog, konteks multi-order dan penawaran | [x] | Price versions immutable V07, repeat order, approval harga, accept quote |
| F06 | AI customer service, lampiran dan brief | [S] | Adapter SumoPod GLM-5.3-Flash + simulator, U02/U03/V08 guardrails, KB berversi, brief |
| F07 | Checkout, DP dan rekonsiliasi | [S] | Invoice DP/lunas/sisa reuse, HMAC idempoten U01/U08/V09, rekonsiliasi underpaid/overpaid/expired |
| F08 | Bursa tugas, fee dan progres worker | [x] | Klaim atomik U04 (1 win/1 conflict/1 forbidden), reassign cabut akses V10 |
| F09 | File, kendali mutu dan revisi | [x] | Upload privat di luar web root, batas 1–20 file (21 ditolak), QC versi optimistik U05/U06/U07, revisi |
| F10 | Pelunasan dan pengiriman otomatis | [x] | Eligibility gate tunggal, kirim berurutan per file, rekonsiliasi tidak pasti U09, recovery offline U14 |
| F11 | Atribusi, diskon dan komisi afiliasi | [x] | Kode unik, atribusi permanen, 1 komisi/order, first/repeat atomik U11, refund reversal V11 |
| F12 | Dompet dan transfer manual | [x] | Wallet ledger 4 bucket, pencairan paralel terkunci U12, double-click succeed idempoten U13 |
| F13 | Dashboard operasional, jadwal dan laporan | [x] | Metrik riil, Perlu Tindakan, scheduler batal otomatis saat lunas U15, laporan WIB V12 |
| F14 | Uji menyeluruh, kapasitas dan pemulihan | [x] | 14/14 test Go lulus, U17 `pg_dump`/`pg_restore` 100% cocok (1.1s), RAM ~230 MB total, p50 11.78ms |
| F15 | Demonstrasi owner, rilis bertahap dan serah terima | [x] | Seluruh rute UI aktif tanpa placeholder, paket Docker/Caddy siap, panduan 6 demo & daftar keputusan Bagian 13 |

---

## Matriks Uji Lintas Modul (U01–U17)

- [x] `U01` Paket Rp500.000 DP 30% tanpa komisi → `TestPaymentIdempotencyAndReconciliation_U01_U08_V09`
- [x] `U02` Pelanggan 3 order menulis "yang tadi" → `TestMultiOrderAmbiguousAndAIBlurryPromptInjection_U02_U03_V08_V07`
- [x] `U03` Screenshot buram untuk tugas khusus → `TestMultiOrderAmbiguousAndAIBlurryPromptInjection_U02_U03_V08_V07`
- [x] `U04` Dua worker klaim paralel + 1 tanpa skill → `TestConcurrentJobClaimAndReassign_U04_V10`
- [x] `U05` Worker unggah hasil, pelanggan lunas awal → `TestSubmissionsQCRevisionsDeliveryLock_U05_U06_U07_U09_U14`
- [x] `U06` Owner minta revisi hasil pertama → `TestSubmissionsQCRevisionsDeliveryLock_U05_U06_U07_U09_U14`
- [x] `U07` Owner setuju sebelum lunas, blok semua jalur kirim → `TestSubmissionsQCRevisionsDeliveryLock_U05_U06_U07_U09_U14`
- [x] `U08` Callback pelunasan duplikat / mendahului DP terlambat → `TestPaymentIdempotencyAndReconciliation_U01_U08_V09`
- [x] `U09` File kedua dari tiga gagal / tidak pasti → `TestSubmissionsQCRevisionsDeliveryLock_U05_U06_U07_U09_U14`
- [x] `U10` Owner balas dari HP saat AI menyiapkan draf → `TestWebhookDedupAndPhoneTakeover_V06_U10`
- [x] `U11` Dua repeat order tanpa kode afiliasi → `TestAffiliateFirstRepeatAndRefund_U11_V11`
- [x] `U12` Dua pengajuan pencairan paralel melebihi saldo → `TestConcurrentWithdrawalsAndDoubleClickSucceed_U12_U13_U16`
- [x] `U13` Owner klik Berhasil pencairan dua kali → `TestConcurrentWithdrawalsAndDoubleClickSucceed_U12_U13_U16`
- [x] `U14` Pembayaran terverifikasi saat GOWA terputus → `TestSubmissionsQCRevisionsDeliveryLock_U05_U06_U07_U09_U14`
- [x] `U15` Pengingat pelunasan batal saat pelanggan membayar → `TestSchedulesCancelOnPaidAndReportsTimezone_U15_V12`
- [x] `U16` Akses silang URL order/file/WS antar peran → `TestRBACAndSessionRevocation_U16_V05` + `TestSubmissionsQC...`
- [x] `U17` Backup & restore ke lingkungan uji → `pg_dump`/`pg_restore` ke `gowa_biz_restore_test` (8 tabel 100% cocok, 1.112 ms)

## Matriks Uji Tambahan (V01–V12)

- [x] `V01` Render Owner 1586×992 banding referensi Mint Pop
- [x] `V02` Render 4 viewport lain (1366×768, 1024×768, 390×844, 360×800) — zero overflow
- [x] `V03` Navigasi keyboard & aksesibilitas fokus/grafik
- [x] `V04` Loading, kosong, gagal, coba lagi & gateway offline (live WS)
- [x] `V05` Ganti akun & blokir halaman/API/WS terlarang
- [x] `V06` Klik kartu, filter, chat pasca webhook duplikat
- [x] `V07` Ubah harga katalog & repeat order
- [x] `V08` Prompt injection di lampiran pelanggan (diperlakukan sebagai data)
- [x] `V09` Expired, underpaid, overpaid, callback invalid (401)
- [x] `V10` Alihkan tugas saat tab worker lama masih aktif (403)
- [x] `V11` Dua order pertama bersamaan + refund (komisi reversed)
- [x] `V12` Laporan pergantian hari (`Asia/Jakarta`)

## Penyempurnaan UI End-to-End PRD v2.0 (2026-12-27)

- [x] Perbaikan `LiveGOWAGateway.SendFile` menjadi upload `multipart/form-data` nyata (`/send/file` & `/send/image`).
- [x] Halaman Detail Pesanan Owner (`/orders/:id`): 3 status terpisah, editor Brief berversi, form harga/penawaran + accept quote, invoice (`dp`/`full`/`settlement`/`addon`) + pratinjau **Kirim ke WA**, **Konfirmasi Pembayaran Manual** (lewat pipeline idempoten PRD), **Kerjakan Sendiri** / **Terbitkan ke Bursa**, unggah file + pengajuan hasil + dialog konfirmasi **QC PRD 6.3**, panel **Pengiriman File ke WA** (kunci pelunasan + rekonsiliasi per file), revisi tambahan, refund, & pembatalan order.
- [x] Upgrade `/orders` & Katalog: pencarian, filter chip, modal **Buat Pesanan / Repeat Order**, tambah/edit lengkap layanan & riwayat versi harga.
- [x] Workspace Worker (`/worker` & `/worker/jobs/:id`): brief, unduh bahan, catatan revisi owner, update progres/kendala, unggah 1–20 file hasil, dan **Ajukan Pemeriksaan**.
- [x] Upgrade `/inbox`: selector mode AI (`Manual`/`Copilot`/`Otomatis`, default `Manual`, nonaktif di grup) + tombol **Ambil Alih**, form order lengkap di Panel 3, dan tautan langsung ke `/orders/:id`.
- [x] Upgrade Lapis 2 Admin: konfigurasi dinamis **AI SumoPod (`GLM-5.3-Flash`)** (API key ter-masking) & **Jadwal Pengingat** di `/automation`, **Aturan Komisi Berversi** & **Tambah Afiliasi** di `/affiliates`, **Manajemen Akun & Skill Worker + Reassign Spesifik** di `/workers`, dan 6 kartu KPI arus kas di `/finance`.
- [x] Pengujian otomatis backend: **16/16 test Go PASS** (termasuk `TestPRDUIEndpointsAndLiveMultipartDelivery`).
- [x] Build frontend: `tsc -b && vite build` lulus (0 error, `114.02 kB` gzip).

## Penyederhanaan Alur Owner Fast-Track (2026-12-27)

- [x] `POST /api/v1/orders` mendukung `auto_accept`, `auto_create_invoice`, `initial_payment_status` (`unpaid` / `dp_paid` / `paid_full`), dan `initial_transfer_ref` sehingga input Owner langsung deal, otomatis membuat Invoice, dan opsional langsung mengaktifkan order melalui ledger `payments`/`allocations` PRD yang sama.
- [x] Endpoint baru `POST /api/v1/orders/{id}/owner-complete` memungkinkan Owner mengunggah 1–20 file hasil dan menyelesaikannya dalam 1 langkah tanpa ajukan/QC ke diri sendiri (kunci pelunasan PRD tetap 100% ketat; lunas langsung kirim multipart ke WA & tutup order).
- [x] Redesign [OrderDetailPage.tsx](file:///e:/projekgowa/frontend/src/pages/OrderDetailPage.tsx): **Stepper 4 Langkah** + **1 Kartu "Aksi Berikutnya"** yang kontekstual + **3 tab ringkas** (`Pembayaran & Invoice`, `File & Pengiriman`, `Brief & Pengaturan`).
- [x] Form `+ Buat Pesanan` di [OrdersPage.tsx](file:///e:/projekgowa/frontend/src/pages/OrdersPage.tsx) dan `+ Order` di [InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx) disederhanakan dengan harga editable, skema DP/Lunas, dan status pembayaran awal.
- [x] Pengujian otomatis backend: **17/17 test Go PASS** (termasuk `TestOwnerFastTrackOrderAndSelfComplete`).
- [x] Build frontend: `tsc -b && vite build` lulus (0 error, `116.08 kB` gzip).

## Hub Manajemen Pesanan di Panel Kanan Chat, Alur Revisi & Audit Label (2026-12-27)

- [x] Perbaikan `POST /api/v1/orders/{id}/revisions` ([files_delivery.go](file:///e:/projekgowa/backend/internal/httpapi/files_delivery.go)): otomatis membuka kembali order ke `active` & mengosongkan `approved_submission_id`, menyimpan instruksi revisi di `assignments.hold_reason`, serta membuat `INV-ADD` jika `addon_fee > 0` (dipakai ulang otomatis tanpa duplikasi `INV-SET`).
- [x] `TestPostCloseRevisionsFreeAndPaid` lulus (**18/18 test Go PASS**): revisi gratis (`Rp0`) langsung kirim file ke WA & tutup order; revisi berbayar (`> Rp0`) terkunci sampai `INV-ADD` dilunasi lalu otomatis kirim & tutup order.
- [x] Komponen bersama [OrderControlPanel.tsx](file:///e:/projekgowa/frontend/src/components/orders/OrderControlPanel.tsx) dipakai di **Panel Kanan `/inbox`** (layout baru **3 : 5 : 4** dengan order switcher pills) dan halaman formalitas `/orders/:id`.
- [x] Audit `<label>` eksplisit di seluruh formulir: `/inbox`, `/orders`, `/orders/:id`, `/workers`, `/worker/jobs/:id`, `/affiliates`, dan `/automation`.
- [x] Build frontend: `tsc -b && vite build` lulus (0 error, `116.66 kB` gzip).

## Penyempurnaan UI Global: Sidebar 2 Mode + 4 Grup, Toast Atas-Tengah & PopSelect (2026-12-27)

- [x] Dokumen intent tersimpan di [ui-polish-sidebar-toast-combobox.md](file:///e:/projekgowa/docs/intent/ui-polish-sidebar-toast-combobox.md).
- [x] **Sidebar 2 Mode + 4 Grup + Auto-Hide `/inbox`** ([AppShell.tsx](file:///e:/projekgowa/frontend/src/components/mint/AppShell.tsx)):
  - Mode **Full** (`246px`) menampilkan 4 grup menu (**DASHBOARD**, **CRM**, **BISNIS**, **KONFIGURASI**).
  - Mode **Hide** (`76px`) menampilkan ikon terpusat, garis pemisah antar-grup, tooltip mengambang (`z-[60]`), dan kartu **WhatsApp API** ringkas (`WA` + titik status).
  - Tombol toggle **Hide/Full** tersedia di header sebelah logo `Ping!`; masuk ke `/inbox` otomatis beralih ke mode **Hide** dan keluar dari `/inbox` otomatis kembali ke mode **Full** (tetap bisa diubah manual kapan saja).
- [x] **Toast Notifikasi Atas-Tengah Maks 5 Detik** ([ToastContext.tsx](file:///e:/projekgowa/frontend/src/context/ToastContext.tsx), [tokens.css](file:///e:/projekgowa/frontend/src/styles/tokens.css)):
  - Menggantikan seluruh alert bar inline `notice`/`msg`/`err` di seluruh halaman & `OrderControlPanel` dengan toast Mint Pop melayang di atas-tengah (auto-dismiss default `4.5s`, batas maks `5s`, maks 3 tumpukan, tombol tutup manual), dengan tetap mempertahankan banner status permanen yang penting.
- [x] **Combobox Custom Mint Pop Global (`PopSelect`)** ([PopSelect.tsx](file:///e:/projekgowa/frontend/src/components/mint/PopSelect.tsx)):
  - Menggantikan seluruh **22 `<select>` native** di 11 file (`Remaining <select count: 0`) dengan `PopSelect` yang teksnya sejajar presisi di tengah vertikal, mendukung keyboard (`ArrowUp`/`ArrowDown`/`Enter`/`Escape`), auto-flip portal di dalam modal, dan highlight Mint Pop.
- [x] Build & Verifikasi Browser AGY (read-only, `1440×900`): `tsc -b && vite build` lulus (`119.47 kB` gzip, 0 error), 0 `<select>` native di DOM, 0 console error, 0 HTTP 4xx/5xx error (20 request), transisi Full `246px` ↔ Hide `76px` serta auto-hide `/inbox` dan auto-restore `/orders` terkonfirmasi.

## Panel Kanan Chat: Accordion Order Single-Open & Tracker Alur Lingkaran (2026-12-27)

- [x] Dokumen intent tersimpan di [chat-order-accordion-flow-tracker.md](file:///e:/projekgowa/docs/intent/chat-order-accordion-flow-tracker.md).
- [x] Backend read-only API enrichment ([gowa_bridge.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_bridge.go), [inbox.go](file:///e:/projekgowa/backend/internal/httpapi/inbox.go)): menambahkan `job_status` (dari `LEFT JOIN assignments`), `has_approved_submission`, dan `created_at` pada ringkasan order chat sehingga label status pintar (termasuk *Perlu Revisi*, *Menunggu QC*, *Menunggu Lunas*) akurat tanpa request tambahan.
- [x] **Accordion Order Single-Open** ([InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx)):
  - Saat membuka/pindah chat, seluruh order mulai dalam kondisi **tertutup** (`expandedOrderId = ''`).
  - Setiap baris list menampilkan ikon status bulat, **judul order**, **kode order · nominal**, dan pill label status pintar (*Sudah Selesai*, *Perlu Revisi*, *Menunggu QC*, *Menunggu DP*, *Menunggu Lunas*, *Dikerjakan*, *Dibatalkan*).
  - **Single-open:** membuka 1 order otomatis menutup order sebelumnya; klik ulang order yang terbuka menutupnya kembali; order baru dari `+ Order` **otomatis terbuka**.
  - Filter chip (`Semua`, `Aktif`, `Selesai`) otomatis tampil saat jumlah order klien `> 3`.
  - Perbaikan minor nama file lampiran panjang di bubble grup (`min-w-0 flex-1 truncate` → 0 overlap dengan tombol `Unduh`).
- [x] **Tracker Alur Lingkaran Horizontal** ([OrderControlPanel.tsx](file:///e:/projekgowa/frontend/src/components/orders/OrderControlPanel.tsx)):
  - Mengganti stepper kotak 4 tahap menjadi tracker alur 4 lingkaran terhubung garis (`Bayar Awal` → `Pengerjaan` → `Hasil & Lunas` → `Selesai`) di `/inbox` (mode `hideHeader` tanpa duplikasi kartu header) dan `/orders/:id`.
- [x] Build & Verifikasi: `go test ./...` PASS (`internal/httpapi` 11.4s), `tsc -b && vite build` lulus (`120.66 kB` gzip, 0 error), verifikasi read-only AGY Browser (`1440×900`) lulus dengan 0 console error, 0 HTTP 4xx/5xx error, 0 overlap filename media, serta transisi accordion & tracker terkonfirmasi.

## Media Inline Auto-WebP, Kartu File Mint Pop, Header Bersih & 36 Avatar (2026-12-27)

- [x] Dokumen intent tersimpan di [chat-media-webp-files-avatars.md](file:///e:/projekgowa/docs/intent/chat-media-webp-files-avatars.md).
- [x] **Endpoint Backend Auto-WebP + Cache 250 MB** ([gowa_media_cache.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_media_cache.go), [gowa_bridge.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_bridge.go), [server.go](file:///e:/projekgowa/backend/internal/httpapi/server.go)):
  - Route `GET /api/v1/gowa/messages/{message_id}/inline` dengan deduplikasi request konkuren (`mediaFlight`), konversi otomatis gambar ke **WebP** (`cwebp` / fallback `ffmpeg`, `q78`, downscale maks `1280px`), penyimpanan atomik di luar web root (`chat_media_cache`), dan auto-prune bergulir **250 MB** berdasarkan file tertua.
  - Perbaikan normalisasi path Windows (`statics\media\...` → `/statics/media/...`, preferensi `file_url`, penolakan traversal `..`) via `normalizeGowaStaticPath` (dipakai juga di endpoint download).
- [x] **36 Aset Avatar Karakter Komik SVG (A–Z & 0–9)** ([generate-avatars.mjs](file:///e:/projekgowa/frontend/scripts/generate-avatars.mjs), [CartoonAvatar.tsx](file:///e:/projekgowa/frontend/src/components/mint/CartoonAvatar.tsx)):
  - 36 file SVG karakter unik Mint Pop (`avatar-a.svg`–`avatar-z.svg` dan `avatar-0.svg`–`avatar-9.svg`) ter-generate di `frontend/public/avatars/` (dan ikut ter-bundle ke `frontend/dist/avatars/`), dipetakan otomatis dari huruf/angka awal nama atau nomor kontak (bukan avatar huruf/angka polos).
- [x] **Kartu File Mint Pop (`FileAttachmentCard`)** ([FileAttachmentCard.tsx](file:///e:/projekgowa/frontend/src/components/mint/FileAttachmentCard.tsx)):
  - Logo tipe file bertema Mint Pop (`PDF`, `DOC`, `XLS`, `PPT`, `ZIP`, `VID`, `AUD`, `IMG`, `FILE`) + tombol unduh ikon di bubble Chat ([InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx)) dan daftar file Panel 3 / Detail Pesanan ([OrderControlPanel.tsx](file:///e:/projekgowa/frontend/src/components/orders/OrderControlPanel.tsx)).
- [x] **Inline Gambar WebP, Lightbox & Stiker + Hapus Badge `SIMULASI`** ([InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx), [AppShell.tsx](file:///e:/projekgowa/frontend/src/components/mint/AppShell.tsx)):
  - Badge kuning `SIMULASI` dihapus dari header utama.
  - Stiker tampil langsung (`128×128`), gambar tampil langsung WebP dengan tombol unduh ikon di sudut + klik perbesar (**Mint Pop Lightbox**), dan fallback rapi ke `FileAttachmentCard` bila media tidak tersedia.
- [x] Build & Verifikasi:
  - Backend: `TestConvertImageToWebP`, `TestPruneMediaCacheEvictsOldest`, `TestNormalizeGowaStaticPath`, dan seluruh `go test ./...` **PASS**.
  - Frontend: `tsc -b && vite build` **PASS** (`123.09 kB` gzip, `dist avatars count: 36`).
  - AGY Browser (read-only, `1440×900`): **0** badge `SIMULASI`, **17** SVG avatar unik tanpa gambar rusak, kartu PDF/VID tampil di Chat & Panel 3 `File (2)`, **8/8** request `/inline` gambar & **4/4** stiker `Rispo` HTTP **200** (`Content-Type: image/webp`, `X-Media-Cache: miss-webp` / `coalesced` / `hit`), **Lightbox** buka & tutup dengan `Escape`, **0** console error, **0** HTTP error.

## Perbaikan Nama File Unduhan (`media-proxy`) & Audit Kompresi Gambar-Only (2026-12-27)

- [x] **Perbaikan Download Nama File Asli & Tanpa Tab Popup Kosong** ([gowa_bridge.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_bridge.go), [InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx)):
  - Menambahkan `sanitizeDownloadFilename` dan `formatContentDisposition` (RFC 6266 `attachment; filename="..."; filename*=UTF-8''...`) + `X-Content-Type-Options: nosniff` pada `handleGowaMediaProxy`.
  - `handleGowaMessageDownload` kini menyertakan `&download=1&filename=<nama_asli>` di `download_proxy_url`.
  - Frontend beralih dari `window.open(..., '_blank')` ke unduhan langsung melalui `<a download>` sementara sehingga tidak lagi membuka tab kosong `media-proxy`.
- [x] **Guard Ketat Kompresi Hanya Untuk Gambar** ([gowa_media_cache.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_media_cache.go)):
  - Menambahkan `isRasterImageMIME` di `convertImageToWebP` (hanya `image/jpeg`, `image/png`, `image/gif`, `image/bmp`, `image/tiff`; `image/webp` langsung pass-through tanpa re-kompresi).
  - Menolak parameter `type` selain `image`/`sticker` (`400 unsupported_media_type`) dan menolak payload non-gambar (`415 unsupported_media_type`) agar PDF, Word, Excel, PPT, ZIP, video, dan audio tidak pernah dikompres atau masuk cache.
- [x] **Verifikasi:**
  - Unit test Go baru `TestConvertImageToWebPRejectsNonImages` & `TestSanitizeDownloadFilenameAndHeader` serta seluruh `go test ./...` **PASS**.
  - Build frontend `tsc -b && vite build` **PASS** (`123.16 kB` gzip).
  - Audit folder `E:\projekgowa\.local\chat_media_cache`: **23/23 file** adalah `.webp` valid (`2.511,3 KB` / ~`2,45 MB`), **0** file non-gambar.
  - Uji live header (AGY Browser, read-only): `Content-Disposition: attachment; filename="uu-no-1-tahun-2024 (1).pdf"; filename*=UTF-8''uu-no-1-tahun-2024%20%281%29.pdf`, `X-Content-Type-Options: nosniff`, dan `/inline?type=document` ditolak **400 `unsupported_media_type`**.

## Revisi Chat UX: Bubble Gambar+Caption, Reaksi Persisten, Preview 1 Baris & Scroll Bawah (2026-12-27)

- [x] Dokumen intent tersimpan di [chat-bubbles-reactions-preview-scroll.md](file:///e:/projekgowa/docs/intent/chat-bubbles-reactions-preview-scroll.md).
- [x] **Migrasi DB** [0004_chat_reactions_previews.sql](file:///e:/projekgowa/backend/migrations/0004_chat_reactions_previews.sql): tabel `chat_message_reactions` (reaksi dua arah dari dashboard, WA HP/Web, dan klien) serta `chat_last_messages` (cache pesan terakhir untuk preview 1 baris cepat).
- [x] **Backend Reaksi, Webhook & Preview 1 Baris** ([gowa_reactions_preview.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_reactions_preview.go), [gowa_bridge.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_bridge.go), [inbox.go](file:///e:/projekgowa/backend/internal/httpapi/inbox.go), [server.go](file:///e:/projekgowa/backend/internal/httpapi/server.go)):
  - Endpoint `POST /api/v1/gowa/messages/{id}/reaction` meneruskan reaksi (termasuk hapus `emoji: ""`) ke GOWA, menyimpan ke `chat_message_reactions`, dan broadcast `gowa.event`.
  - Webhook `message.reaction` menangkap reaksi dari klien / WA HP/Web secara real-time.
  - `GET /api/v1/gowa/chats` menghidrasi `chat_last_messages` secara paralel (bounded 8 goroutine) dan mengembalikan `last_message_preview` (`Anda: ...`, teks klien, `Nama: ...` di grup, label media emoji) serta **`Anda bereaksi <emoji> pada: "..."`** hanya jika belum ada pesan baru setelah reaksi.
- [x] **Frontend Chat UX** ([InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx)):
  - Bubble gambar + caption dikunci lebarnya (`w-[272px] max-w-[84%]`) dengan `object-contain` agar tidak ada ruang kosong lebar di samping gambar portrait/QRIS.
  - Pill reaksi tersimpan di bawah bubble (klik untuk hapus reaksi sendiri), tombol reaksi di action bar menampilkan emoji aktif Anda, reaction picker cepat (`⏳ ✅ 👍 ❤️ 😂 🙏 ✈️`) + input emoji bebas (`+`) + tombol `Hapus`.
  - Preview pesan terakhir 1 baris (`truncate`) + italic untuk preview reaksi di Panel 1.
  - Auto-scroll ke pesan paling bawah saat membuka/pindah chat + tombol bulat mengambang `↓` (`aria-label="Ke pesan terbaru"`) saat scroll ke atas.
- [x] Build & Verifikasi:
  - Migrasi `0004_chat_reactions_previews.sql` berhasil diterapkan ke `gowa_biz_dev`.
  - `TestFormatChatListPreview`, `TestReactionsPersistenceAddChangeRemoveAndWebhook`, dan seluruh `go test ./...` **PASS**.
  - `tsc -b && vite build` **PASS** (`124.68 kB` gzip, 0 error).
  - AGY Browser (read-only, `1440×900`): **0** console error, **0** HTTP error, preview 1 baris Panel 1 terhidrasi ~`320 ms` (termasuk `Anda: ...` & live update `Rispo`), bubble gambar+caption `272×288 px` pas tanpa ruang kosong, auto-scroll bawah & tombol `↓` berfungsi, serta 7 emoji cepat + `+` di reaction picker tampil rapi.

## Revisi Template Chat: Gambar WebP, Paket per Sesi, CRUD Lengkap & Backup JSON (2026-12-27)

- [x] Dokumen intent tersimpan di [templates-packages-media-backup.md](file:///e:/projekgowa/docs/intent/templates-packages-media-backup.md).
- [x] **Migrasi DB** [0005_template_packages_and_media.sql](file:///e:/projekgowa/backend/migrations/0005_template_packages_and_media.sql): tabel `template_packages` (seed `Umum / Default`), kolom media/deskripsi/paket pada `templates`, serta tabel `session_template_packages`.
- [x] **Backend API Template & Paket** ([templates.go](file:///e:/projekgowa/backend/internal/httpapi/templates.go), [templates_test.go](file:///e:/projekgowa/backend/internal/httpapi/templates_test.go), [gowa_bridge.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_bridge.go), [inbox.go](file:///e:/projekgowa/backend/internal/httpapi/inbox.go), [server.go](file:///e:/projekgowa/backend/internal/httpapi/server.go)):
  - CRUD paket (`/api/v1/template-packages`), penetapan paket per sesi (`PUT /api/v1/gowa/devices/{device_id}/template-package`), serta enrichment `template_package_id`/`template_package_name` pada `GET /api/v1/gowa/devices`.
  - CRUD lengkap template dengan lampiran gambar raster otomatis dikonversi ke WebP (reuse `convertImageToWebP`, disimpan di `E:\projekgowa\.local\template_media\`, non-gambar ditolak, file lama dihapus saat diganti/dihapus).
  - Ekspor & Impor JSON v1.0 (`/api/v1/templates/export` & `/api/v1/templates/import`, didaftarkan sebelum `/templates/{id}`, mendukung `package_id` integer maupun UUID, `media_mimetype`, `is_active` `1`/`0`/boolean, auto-create `package_name`, dan upsert berdasarkan `UPPER(code)`).
  - Pengiriman langsung gambar + caption dari chat melalui `POST /api/v1/gowa/chats/{jid}/send-template`.
- [x] **Frontend UI** ([TemplatesPage.tsx](file:///e:/projekgowa/frontend/src/pages/TemplatesPage.tsx), [IntegrationsPage.tsx](file:///e:/projekgowa/frontend/src/pages/IntegrationsPage.tsx), [InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx)):
  - `/templates`: strip **Paket Aktif per Sesi WhatsApp**, chip filter paket, pencarian + filter status `PopSelect`, kartu thumbnail WebP, modal **Detail**, modal **Tambah/Edit** (upload, preview, hapus gambar), modal **Kelola Paket**, modal konfirmasi hapus, serta tombol **Impor JSON** & **Ekspor Cadangan**.
  - `/integrations`: dropdown `Paket Template Sesi` (`PopSelect`) langsung pada setiap kartu sesi WhatsApp.
  - `/inbox`: filter otomatis template aktif sesuai sesi WhatsApp, ikon gambar pada pill template bergambar, klik pill memuat teks + preview gambar ke composer (dengan tombol `×` lepas gambar), dan kirim langsung via `/send-template`.
- [x] **Migrasi Data Live:** 4 template dummy lama (`salam`, `payment`, `send`, `tanya-paket`) dihapus dari `gowa_biz_dev` (`seed.Run` tidak diubah agar `gowa_biz_test` tetap stabil). Seluruh **8 template asli** dari `chat-templates-backup-2026-12-27.json` (`ANIMASI`, `ARTIKEL`, `CEK`, `MAKALAH`, `PARAFRASE`, `PAY`, `PPT`, `PROJEK`) berhasil diimpor (`created: 8, skipped: 0, warnings: []`) menjadi 8 file `.webp` di `E:\projekgowa\.local\template_media\` (termasuk QRIS `PAY` terkompresi menjadi `80.994` byte).
- [x] **Verifikasi:**
  - `go test -v -run TestTemplatesPackagesMediaImportExportAndSessionAssign ./internal/httpapi` **PASS** (`0.44s`) dan `go test ./...` **PASS**.
  - `tsc --noEmit && npm run build` **PASS** (`130.81 kB` gzip).
  - AGY Browser (read-only, tanpa mengirim pesan nyata): **0** console error, **0** HTTP 4xx/5xx error; `/templates` (8 kartu + 8 `/media` WebP HTTP `200 OK`, strip sesi `Aldi Hidayat`, modal Detail `PAY` & `Kelola Paket`), `/integrations` (`Paket Template Sesi` `Umum / Default (8)`), dan `/inbox` (8 pill aktif + ikon gambar; klik `#pay` memuat preview QRIS & caption tanpa klik Kirim, lalu dilepas dan dibersihkan kembali).
- [x] **Hotfix Kirim Gambar WebP ke GOWA `/send/image` (2026-12-27):** Menambahkan `ensureGowaSendableImage` & `createMultipartFileWithMIME` di [gowa_media_cache.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_media_cache.go) (memakai `dwebp` dengan fallback `ffmpeg`, dan flatten ke JPEG `q88` bila PNG > `2 MB`), diterapkan pada `handleGowaSendTemplate` ([templates.go](file:///e:/projekgowa/backend/internal/httpapi/templates.go)) dan `handleGowaSendMedia` ([gowa_bridge.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_bridge.go)), serta mengeluarkan `.webp` dari cek `/send/image` di [gateway.go](file:///e:/projekgowa/backend/internal/gateway/gateway.go). Penyimpanan template di disk tetap `.webp`. Diverifikasi via `TestEnsureGowaSendableImageConvertsWebPToPNG`, mock GOWA ketat di `TestTemplatesPackagesMediaImportExportAndSessionAssign`, dan `go test ./...` **PASS**.

## Fitur QRIS Dinamis GoPay (EMVCo Nominal Otomatis) (2026-12-27)

- [x] **Library QRIS EMVCo** ([qris.go](file:///e:/projekgowa/backend/internal/qris/qris.go), [qris_test.go](file:///e:/projekgowa/backend/internal/qris/qris_test.go)):
  - Parser/validator TLV EMVCo + checksum `CRC-16/CCITT-FALSE` (`0x1021`, init `0xFFFF`).
  - Konversi QRIS statis (`010211`) → dinamis (`010212`) dengan Tag `54` nominal otomatis dan CRC ulang.
  - Decoder gambar (`gozxing`, fallback center-crop) mendukung JPG/PNG/GIF/WebP dan renderer kartu PNG Mint Pop (`720×940`, pixel integer tajam) dengan *error-correction fallback* + verifikasi round-trip otomatis agar **100% terbaca** (menemukan dan mengatasi quirk mask `skip2/go-qrcode` pada nominal `105000`).
- [x] **Backend API & Integrasi Tagihan/Chat** ([qris.go](file:///e:/projekgowa/backend/internal/httpapi/qris.go), [payments.go](file:///e:/projekgowa/backend/internal/httpapi/payments.go), [server.go](file:///e:/projekgowa/backend/internal/httpapi/server.go), [qris_test.go](file:///e:/projekgowa/backend/internal/httpapi/qris_test.go)):
  - `GET /api/v1/settings/qris` & `PUT /api/v1/settings/qris` (upload gambar QRIS otomatis didekode + disimpan di `app_settings` key `payment_qris`).
  - `GET /api/v1/qris/image?amount=...&label=...` & `GET /api/v1/orders/{id}/invoices/{invoice_id}/qris` (lossless `image/png`, mendukung `?download=1`).
  - `POST /api/v1/gowa/chats/{jid}/send-qris` mengirim kartu QRIS nominal bebas langsung ke WhatsApp via GOWA `/send/image`.
  - `POST /api/v1/orders/{id}/invoices/{invoice_id}/send-wa` otomatis melampirkan gambar QRIS dinamis sesuai nominal invoice saat QRIS aktif (tetap fallback ke teks bila QRIS nonaktif).
- [x] **Frontend UI** ([SettingsPage.tsx](file:///e:/projekgowa/frontend/src/pages/SettingsPage.tsx), [OrderControlPanel.tsx](file:///e:/projekgowa/frontend/src/components/orders/OrderControlPanel.tsx), [InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx)):
  - `/settings`: kartu **Pembayaran QRIS Dinamis (GoPay)** (upload gambar/string QRIS, caption default `{{amount}}`, toggle aktif, panel **Pratinjau & Tes Nominal** + unduh PNG).
  - `/inbox`: tombol ikon `QrCode` di samping lampiran membuka modal **Kirim QRIS Nominal Otomatis** dengan preset nominal (`25rb`–`250rb`), label kartu, caption otomatis, dan pratinjau langsung.
  - Modal **Kirim Invoice ke WA** menampilkan checkbox & pratinjau kartu QRIS dinamis sesuai nominal tagihan.
- [x] **Konfigurasi Live GoPay QRIS:**
  - QRIS GoPay asli pengguna berhasil didekode dan diaktifkan di `gowa_biz_dev`: `Payment  Digital & Kreati`, `NMID: ID1025410902270`, `SIMALUNGUN`, acquirer `COM.GO-JEK.WWW`.
- [x] **Verifikasi:**
  - `go test -v ./internal/qris` **PASS** (round-trip 10 nominal `1.000`–`1.500.000` identik byte-for-byte).
  - `go test -v -run TestQRIS ./internal/httpapi` **PASS** (`0.39s`) dan seluruh `go test ./...` **PASS**.
  - `tsc --noEmit && npm.cmd run build` **PASS** (`134.38 kB` gzip).
  - `curl` live `GET /api/v1/qris/image?amount=75000` → `HTTP 200 image/png` (`40.868` byte).
  - AGY Browser (read-only, 0 pesan dikirim): `/settings` menampilkan `QRIS Aktif` + metadata + pratinjau Rp50.000 (`HTTP 200 image/png`), `/inbox` modal QRIS Rp75.000 menampilkan pratinjau (`HTTP 200 image/png`) & caption `Rp75.000` lalu ditutup bersih. Catatan kecil di luar QRIS: satu gambar lama `3A25E23BAD614413E1DA` di device `wajoki2` mengembalikan HTTP `502` pada endpoint `/inline`.

## Pengembangan QRIS Dinamis: Trigger `#pay-<nominal>` & 1-Klik Kirim DP/Pelunasan (2026-12-27)

- [x] Dokumen intent tersimpan di [qris-pay-trigger-and-order-autosend.md](file:///e:/projekgowa/docs/intent/qris-pay-trigger-and-order-autosend.md).
- [x] **Backend Polish & Validasi MIME** ([qris.go](file:///e:/projekgowa/backend/internal/httpapi/qris.go), [payments.go](file:///e:/projekgowa/backend/internal/httpapi/payments.go), [qris_test.go](file:///e:/projekgowa/backend/internal/httpapi/qris_test.go)):
  - Menambahkan `resolveLiveSendDevice` agar pengiriman QRIS & tagihan WA selalu memakai `device_id` sesi aktif.
  - Menggunakan `createMultipartFileWithMIME(..., "image", filename, "image/png")` pada `/send-qris` dan `/invoices/{id}/send-wa`.
  - Memperketat mock GOWA `/send/image` di `qris_test.go` untuk memvalidasi header `Content-Type: image/png`, ekstensi `.png`, magic bytes PNG, dan `X-Device-Id`.
- [x] **Frontend Trigger `#pay-<nominal>` & Auto-Send Order** ([InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx)):
  - Menambahkan `parsePayTrigger` (mendukung `#pay-50`, `#pay-50.000`, `#pay-50k`, `#pay-50rb`, `#pay-1.5jt`, serta catatan opsional setelah spasi).
  - Klik pill `#pay` mengisi `#pay-` di composer siap ketik nominal; pratinjau kartu QRIS dinamis + caption default Pengaturan QRIS (`{{amount}}` terisi) muncul otomatis di atas composer (debounced `250 ms`, bisa diperbesar lewat lightbox atau dibatalkan `×`), lalu Enter/Kirim langsung mengirim via `POST /api/v1/gowa/chats/{jid}/send-qris`.
  - Menambahkan centang opsional **Langsung kirim QRIS tagihan awal ke WhatsApp** pada form `+ Order` (dan meneruskan `deviceId` ke `OrderControlPanel`).
- [x] **Frontend 1-Klik Kirim QRIS DP / Pelunasan** ([OrderControlPanel.tsx](file:///e:/projekgowa/frontend/src/components/orders/OrderControlPanel.tsx)):
  - Menambahkan `sendInvoiceDirect` dan `createAndSendInvoice` untuk 1-klik **Tagih DP + QRIS**, **Tagih Lunas + QRIS**, **Tagih Pelunasan + QRIS**, dan **Buat & Kirim QRIS** di Tab `Bayar` tanpa modal tambahan (dilengkapi tombol ikon edit pesan `Edit3` opsional).
- [x] **Verifikasi & Live Test ke Kontak Aldi (`6289529537100@s.whatsapp.net` dari `wajoki2`):**
  - `go test -v ./internal/qris` **PASS**, `TestQRISSettingsRenderChatSendAndInvoiceWA` **PASS** (`0.41s`), `go test ./...` **PASS**, dan `tsc --noEmit && npm.cmd run build` **PASS** (`135.99 kB` gzip).
  - **Test A (`#pay-50`):** `GET /api/v1/qris/image?amount=50` → `200 OK` (`image/png`), `POST /send-qris` → `200 OK` (`3EB0C2AF243E17A79A4594`), bubble QRIS Rp50 tampil di chat Aldi.
  - **Test B (1-Klik Order DP Rp50 & Pelunasan Rp50):** order `ORD-2026-006-1D5` (`Tes QRIS Rp50`, Rp100, DP 50%) → `201 Created`, auto-kirim QRIS DP Rp50 (`INV-DP-874FA2`) → `200 OK` (`with_qris: true`, `3EB09D795D48506B32E410`), tandai DP lunas → `200 OK` (`dp_paid`, sisa Rp50), Tab `Bayar` 1-klik **Buat & Kirim QRIS** Pelunasan Rp50 (`INV-SETTLEMENT-FF3C13`) → `201` + `200 OK` (`with_qris: true`, `3EB008903BDD747762951F`).
  - **Cleanup:** Order tes `ORD-2026-006-1D5` dibatalkan via UI (`POST .../cancel` → `200 OK`, alasan `Selesai pengujian QRIS Rp50`).
  - **0** console error & **0** HTTP 4xx/5xx pada seluruh endpoint QRIS/order (1 catatan lama di luar fitur QRIS: media historis `3A25E23BAD614413E1DA` mengembalikan HTTP `502` pada `/inline`).

## Revisi Visual QRIS Dinamis: Template Resmi Standee GoPay (2026-12-27)

- [x] Dokumen intent tersimpan di [qris-official-gopay-template-visual.md](file:///e:/projekgowa/docs/intent/qris-official-gopay-template-visual.md).
- [x] **Renderer Template Standee Resmi** ([qris.go](file:///e:/projekgowa/backend/internal/qris/qris.go), [qris_test.go](file:///e:/projekgowa/backend/internal/qris/qris_test.go)):
  - Ekstrak `renderVerifiedQRMatrix` bersama untuk generasi matriks QR pixel integer + verifikasi round-trip `gozxing` (`High`/`Medium`/`Highest`/`Low`).
  - Menambahkan `DetectQRBoundingBox` (mendeteksi tepat kotak `(92,233)-(508,649)`, `416×416` pada standee resmi GoPay `600×845`).
  - Menambahkan `RenderTemplateCardPNG`: mempertahankan 100% elemen resmi GoPay (`QRIS`, `GPN`, nama merchant, `NMID`, `SATU QRIS UNTUK SEMUA`, `Dicetak oleh`, `Versi cetak`, sudut merah), mengganti hanya matriks QR dengan QR dinamis sesuai nominal, dan menyisipkan strip putih rapi tepat di bawah kotak QR berisi **nominal saja** (`Rp 50.000`, `gobold.TTF`) dengan *anti-aliased straight continuation* pada diagonal merah kanan agar tanpa gerigi/celah.
- [x] **Penyimpanan Template Background di Pengaturan** ([qris.go](file:///e:/projekgowa/backend/internal/httpapi/qris.go), [qris_test.go](file:///e:/projekgowa/backend/internal/httpapi/qris_test.go)):
  - Menyimpan gambar QRIS yang diunggah di `E:\projekgowa\.local\qris_template\` (`template_image_key` di `app_settings`, flag `has_template_image` pada API), otomatis menghapus template lama saat diganti atau bila paste string NMID berbeda, dan fallback ke kartu standar bila tidak ada gambar template.
  - `generateDynamicQRISCard` otomatis memakai `RenderTemplateCardPNG` untuk `/settings`, pratinjau `#pay-<nominal>`, `/send-qris`, dan `/invoices/{id}/send-wa`.
- [x] **Template Live Aktif:** Standee resmi GoPay yang dilampirkan pengguna (`600×845`) telah diunggah via `PUT /api/v1/settings/qris` → tersimpan di `E:\projekgowa\.local\qris_template\03b27367-fee5-4889-9a20-41a3f8585f2c.jpg`.
- [x] **Verifikasi:**
  - `TestRenderOfficialGoPayTemplateWithAmount` **PASS** (6 nominal: `50`, `1.000`, `50.000`, `75.000`, `105.000`, `1.500.000`), `TestQRISSettingsRenderChatSendAndInvoiceWA` **PASS** (`height > 845`, round-trip exact Tag `54`), dan `go test ./...` **PASS**.
  - Inspeksi visual PNG [qris-gopay-template-50000.png](file:///C:/Users/USER/.gemini/antigravity/brain/1fa40ce9-14b4-4b21-acc2-4ab5dff881ac/scratch/qris-gopay-template-50000.png): logo `QRIS`/`GPN`, nama merchant, `NMID`, **`Rp 50.000`**, `SATU QRIS UNTUK SEMUA`, footer, dan garis diagonal merah tampil tajam & mulus tanpa artefak.
  - AGY Browser (read-only, 0 pesan dikirim): `/settings` & lightbox `#pay-50000` di `/inbox` memuat `HTTP 200 image/png` (`195.379` byte) dengan visual standee GoPay resmi, **0** console error & **0** HTTP 4xx/5xx pada endpoint QRIS.

## Setup Penyedia AI SumoPod (`glm-5.3-flash`) & Fitur Tes Koneksi (2026-12-27)

- [x] **Inspeksi Dashboard SumoPod (read-only di browser):**
  - Base URL: `https://ai.sumopod.com/v1` (Chat Completions `POST /v1/chat/completions`, saldo `GET /v2/user/info`, protokol OpenAI-compatible `Authorization: Bearer sk-...`).
  - Model ID exact lowercase: **`glm-5.3-flash`** (50% Off, `$0.015` input / `$0.25` output per 1M token, `1.000.000` context, `ZDR`). Varian lain: `glm-5.3-flash:fast`, `glm-5.3`, `glm-5.2`.
  - Saldo AI terdeteksi: `$3.00`. Key aktif `Chatbotwa` (`sk-...B-...B-4w`) ter-masking di UI SumoPod — menunggu pengguna menempel full key `sk-...`.
- [x] **Backend AI Provider & Tes Koneksi** ([ai.go](file:///e:/projekgowa/backend/internal/ai/ai.go), [ai_test.go](file:///e:/projekgowa/backend/internal/ai/ai_test.go), [httpapi/ai.go](file:///e:/projekgowa/backend/internal/httpapi/ai.go), [httpapi/ai_test.go](file:///e:/projekgowa/backend/internal/httpapi/ai_test.go), [server.go](file:///e:/projekgowa/backend/internal/httpapi/server.go)):
  - Normalisasi otomatis Base URL (`normalizeSumoPodBaseURL`), strip markdown code fences (`stripCodeFences`), estimasi biaya IDR sesuai tarif SumoPod (`estimateCostIDR`), dan method `SumoPodProvider.TestConnection` (latensi, model resolved, balasan, token, dan saldo USD via `/v2/user/info`).
  - Endpoint `POST /api/v1/ai/test-connection` (audit tanpa pernah mencatat API key) mendukung pengujian dengan key baru (sebelum disimpan) maupun key yang sudah tersimpan di `app_settings`.
- [x] **Frontend `/automation`** ([AutomationPage.tsx](file:///e:/projekgowa/frontend/src/pages/AutomationPage.tsx)):
  - Default `https://ai.sumopod.com/v1` & `glm-5.3-flash`, preset chips model GLM, tombol **Tes Koneksi SumoPod**, serta kartu hasil tes koneksi (Status, Model, Latensi, Token/Estimasi Rp, Saldo USD, Balasan).
- [x] **Prakonfigurasi Live DB (`gowa_biz_dev`):** `ai_base_url = https://ai.sumopod.com/v1`, `ai_model = glm-5.3-flash` (`ai_mode` tetap `simulator` dan `ai_global_enabled = false` hingga pengguna menempel API Key `sk-...`).
- [x] **Verifikasi:**
  - `go test -v ./internal/ai` **PASS**, `TestAIConnectionEndpoint` **PASS** (`0.27s`), `go test ./...` **PASS**, `tsc --noEmit && npm.cmd run build` **PASS** (`137.22 kB` gzip).
  - AGY Browser `/automation`: Base URL, `glm-5.3-flash`, 4 preset chips, tombol **Tes Koneksi SumoPod**, dan kartu validasi HTTP `400` (`API Key SumoPod belum diisi...`) tampil bersih, **0** console error.

## Pelatihan AI Tahap 1 (Sapaan) Live dengan SumoPod `glm-5.3-flash` (2026-12-27)

- [x] **Provider AI & Reasoning Headroom** ([ai.go](file:///e:/projekgowa/backend/internal/ai/ai.go), [ai_test.go](file:///e:/projekgowa/backend/internal/ai/ai_test.go)):
  - Menambahkan `DefaultGreetingSystemPrompt` berbahasa Indonesia natural (2–4 kalimat, wajib jawab salam `Waalaikumsalam`, sapa `Kak`, tawarkan bantuan & contoh layanan dari katalog/KB, tanpa markdown rumit, guardrail keamanan ketat).
  - Menambahkan `SystemPrompt`, `ServiceCatalog`, `max_tokens: 512` pada `TestConnection` (agar model reasoning seperti `glm-5.3-flash` mengembalikan `reply: "OK"`), serta `max_tokens: 1024`, timeout `45s`, dan fallback retry tanpa `response_format`.
- [x] **Pipeline Auto-Reply Debounced & Playground** ([ai_auto.go](file:///e:/projekgowa/backend/internal/httpapi/ai_auto.go), [httpapi/ai.go](file:///e:/projekgowa/backend/internal/httpapi/ai.go), [inbox.go](file:///e:/projekgowa/backend/internal/httpapi/inbox.go), [server.go](file:///e:/projekgowa/backend/internal/httpapi/server.go), [httpapi/ai_test.go](file:///e:/projekgowa/backend/internal/httpapi/ai_test.go), [AutomationPage.tsx](file:///e:/projekgowa/frontend/src/pages/AutomationPage.tsx)):
  - Menambahkan `scheduleInboundAI` & `runInboundAutoAI` (debounce per percakapan, menggabungkan pesan masuk berurutan, re-check `ai_mode` & `chat_version` sebelum kirim, menyimpan `gateway_message_id` dengan `origin='ai'` agar echo webhook tidak memicu takeover manual).
  - Menambahkan dukungan `ai_system_prompt` yang dapat diedit di `/automation` serta endpoint/playground `POST /api/v1/ai/test-reply` (uji balasan tanpa kirim WA).
- [x] **Konfigurasi Live Aman (Khusus Nomor Tes `089529537100`):**
  - KB awal `sapaan-awal` (`Panduan Sapaan & Layanan Utama`) telah **published**.
  - AI aktif di mode **`live`** (`glm-5.3-flash`, `debounce: 3 detik`, `ai_global_enabled: true`, API key `sk-••••-4w`).
  - **Scope Keamanan:** `15` percakapan lain tetap **`manual`**; **hanya `Aldi Hidayat` (`6289529537100@s.whatsapp.net`)** yang diset ke **`auto`**.
  - GOWA `wajoki2` (`admin 2`) terhubung & `webhook_synced: True`.
- [x] **Verifikasi:**
  - `go test -v ./internal/ai` **PASS**, `TestAIConnectionEndpoint` **PASS** (`0.24s`), `TestInboundWebhookAutoReplyAndTakeoverGuard` **PASS** (`1.31s`), `go test ./...` **PASS**, dan `tsc --noEmit && npm.cmd run build` **PASS** (`138.15 kB` gzip).
  - Live `POST /api/v1/ai/test-connection` → `ok: true`, **`reply: "OK"`**, saldo `$2.99998`.
  - Live dry-run `POST /api/v1/ai/test-reply` (`"Halo kak, permisi"` → `1512 ms`, `Rp2`; `"Assalamualaikum kak"` → `2023 ms`, `Rp1`) menghasilkan sapaan ramah & natural berbahasa Indonesia.

## Pusat Pelatihan AI Multi-Brand (`/ai-training`) & Pemisahan dari `/automation` (2026-12-27)

- [x] Dokumen intent tersimpan di [multi-brand-ai-training-center.md](file:///e:/projekgowa/docs/intent/multi-brand-ai-training-center.md).
- [x] **Migrasi DB** [0006_multi_brand_ai_agents.sql](file:///e:/projekgowa/backend/migrations/0006_multi_brand_ai_agents.sql): menambahkan `ai_agents` (bootstrap Brand #1 **`Akademik`** `00000000-0000-4000-8000-000000000101`), `ai_skills`, `ai_knowledge_items`, `ai_agent_memories`, `ai_training_examples`, `session_ai_agents`, serta kolom `agent_id` pada `ai_runs`.
- [x] **Backend Multi-Brand AI & Smart Retrieval:**
  - [ai.go](file:///e:/projekgowa/backend/internal/ai/ai.go): menambahkan `TrainingPair`, `MemoryUpdate`, `SkillSnips`, `CustomerMemories`, `TrainingExamples`, `Temperature`, `MaxTokens`, dan schema `memory_updates`.
  - [ai_retrieval.go](file:///e:/projekgowa/backend/internal/httpapi/ai_retrieval.go): *weighted token/keyword scoring* ringan di PostgreSQL (`retrieveAgentContext`) + guard `isSafeMemoryKey` (memblokir otomatis kunci pembayaran/saldo/harga/status order pada `applyAutoMemories`).
  - [ai_agents.go](file:///e:/projekgowa/backend/internal/httpapi/ai_agents.go): Agent Manager CRUD, `ensureDefaultAIAgent` (bootstrap otomatis skill `Sapaan Awal` & migrasi KB `Panduan Sapaan & Layanan Utama`), `resolveAgentForDevice`, CRUD Skills/Knowledge (upload `.txt/.md/.csv/.json/.docx/.pdf`)/Memory/Training Examples, Ekspor/Impor JSON, serta Simulator Multi-Turn (`POST /api/v1/ai/agents/{id}/simulate`).
  - [ai_auto.go](file:///e:/projekgowa/backend/internal/httpapi/ai_auto.go), [gowa_bridge.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_bridge.go), [server.go](file:///e:/projekgowa/backend/internal/httpapi/server.go): webhook WA live diarahkan melalui `resolveAgentForDevice` + `retrieveAgentContext` + pencatatan `agent_id`, serta enrichment `ai_agent_id`/`ai_agent_name` pada `GET /api/v1/gowa/devices`.
- [x] **Frontend UI Mint Pop:**
  - [AITrainingPage.tsx](file:///e:/projekgowa/frontend/src/pages/AITrainingPage.tsx): halaman khusus **`/ai-training`** (grup menu **CRM** di [AppShell.tsx](file:///e:/projekgowa/frontend/src/components/mint/AppShell.tsx) & rute di [App.tsx](file:///e:/projekgowa/frontend/src/App.tsx)) dengan daftar Brand Agent, strip routing sesi → brand, Ekspor/Impor Backup JSON, dan **5 tab** (`Personality`, `Skills`, `Knowledge Base`, `Memory`, `Hasil Pelatihan & Simulator` dengan badge transparansi konteks & tombol **Koreksi → Simpan ke Hasil Pelatihan**).
  - [AutomationPage.tsx](file:///e:/projekgowa/frontend/src/pages/AutomationPage.tsx): dirapikan khusus konfigurasi teknis SumoPod, **Tes Koneksi**, toggle AI Global, riwayat panggilan AI, dan jadwal pengingat (+ banner shortcut ke `/ai-training`).
  - [IntegrationsPage.tsx](file:///e:/projekgowa/frontend/src/pages/IntegrationsPage.tsx): menambahkan dropdown **`Brand AI Agent`** (`PopSelect`) di samping `Paket Template Sesi` pada setiap kartu sesi WhatsApp.
- [x] **Binding Live & Scope Keamanan:**
  - `wajoki2` (`admin 2`) diikat ke Brand #1 **`Akademik`** (`00000000-0000-4000-8000-000000000101`).
  - Verifikasi DB: **15** percakapan tetap `manual` dan **hanya `Aldi Hidayat` (`6289529537100@s.whatsapp.net`)** yang berstatus `ai_mode='auto'`.
- [x] **Verifikasi:**
  - Backend: migrasi `0006_multi_brand_ai_agents.sql` diterapkan, `TestMultiBrandAIAgentsIsolationUploadAndRouting` (`0.41s`), `TestAIConnectionEndpoint` (`0.24s`), `TestInboundWebhookAutoReplyAndTakeoverGuard` (`1.30s`), dan seluruh `go test ./...` (`14.78s`) **PASS**.
  - Frontend: `npx.cmd tsc --noEmit && npm.cmd run build` **PASS** (`146.26 kB` gzip, 0 error).
  - AGY Browser (read-only, 0 pesan WA dikirim): **0** console error & **0** HTTP 4xx/5xx error (47 request). `/ai-training` (5 tab + simulator `"Halo kak"` → balasan natural `glm-5.3-flash`, `1863 ms`, `1420 tok`, `Rp2`, badge `Skill: Sapaan Awal` & `KB: Panduan Sapaan & Layanan Utama`), `/automation`, dan `/integrations` (`Paket Template Sesi` + `Brand AI Agent: Akademik` di kartu `admin 2 / wajoki2`) terverifikasi bersih.

## Pembaruan Multi-Brand PRD v2 (17 Modul + Eskalasi AI ke WA Owner) (2026-12-28)

- [x] **Keputusan Produk Terkunci (Dikonfirmasi Product Owner):**
  1. **Keuangan (Halaman 5):** Pendapatan & beban langsung per brand saja (`cost_allocation_mode: "direct_only"`, tanpa pembagian overhead bersama).
  2. **Eskalasi AI ke WA Owner (Halaman 4–5):** Eskalasi otomatis untuk `nego`/`complaint`/`refund`/`payment_dispute`/`out_of_policy`/`fallback_owner` + retry otomatis 1× lalu peringatan notifikasi di aplikasi bila gagal atau nomor WA owner kosong (tanpa mengalihkan ke kontak lain dan idempoten tanpa pesan ganda).
  3. **Migrasi Data Lama:** `Akademik` (`00000000-0000-4000-8000-000000000101`, default) & `Undangan Digital` (`e5d6d379-2e6f-4543-a2cf-e1c7321e5ae6`) menjadi 2 Brand awal; seluruh data lama (8 template termasuk `Jokiin35`, 4 layanan, 6 order, 16 pelanggan/chat, sesi `wajoki2`) dipetakan ke `Akademik`.
  4. **3 Peran Sistem:** Hanya `owner`, `worker`, `affiliate` (peran `manager` ditolak `400`).
- [x] **Backup, Migrasi & Rekonsiliasi:**
  - Backup `pg_dump -Fc` tersimpan di [pre_multibrand_0007.dump](file:///e:/projekgowa/.local/backups/pre_multibrand_0007.dump) (`197.267` byte) & lulus uji `pg_restore` ke DB sementara `gowa_biz_restore_test` (lalu dihapus bersih).
  - Migrasi [0007_multi_brand_core.sql](file:///e:/projekgowa/backend/migrations/0007_multi_brand_core.sql) diterapkan ke `gowa_biz_dev` (`brands`, `user_brand_assignments`, `brand_devices`, `brand_id` + unique index komposit pada tabel operasional, `broadcasts`, `broadcast_recipients`, `brand_automations`, `ai_escalations`).
  - Rekonsiliasi sebelum vs sesudah **100% cocok**: `orders` 6 (`Rp1.370.101`), `payments` 12 (`Rp1.265.051`), `allocations` 12 (`Rp1.265.051`), `commissions` 0, `templates` 8, `services` 4 (`Rp1.900.000`), `customers` 16, `conversations` 16 (`manual: 16`), `ai_agents` 2.
- [x] **Backend Multi-Brand (Modul 01–17 + Eskalasi AI):**
  - File baru: [brands.go](file:///e:/projekgowa/backend/internal/httpapi/brands.go), [broadcasts.go](file:///e:/projekgowa/backend/internal/httpapi/broadcasts.go), [automations.go](file:///e:/projekgowa/backend/internal/httpapi/automations.go), [ai_escalation.go](file:///e:/projekgowa/backend/internal/httpapi/ai_escalation.go).
  - Retrofit modul inti: [server.go](file:///e:/projekgowa/backend/internal/httpapi/server.go), [ai.go](file:///e:/projekgowa/backend/internal/ai/ai.go), [ai_agents.go](file:///e:/projekgowa/backend/internal/httpapi/ai_agents.go), [ai_auto.go](file:///e:/projekgowa/backend/internal/httpapi/ai_auto.go), [catalog_orders.go](file:///e:/projekgowa/backend/internal/httpapi/catalog_orders.go), [templates.go](file:///e:/projekgowa/backend/internal/httpapi/templates.go), [affiliates.go](file:///e:/projekgowa/backend/internal/httpapi/affiliates.go), [payments.go](file:///e:/projekgowa/backend/internal/httpapi/payments.go), [jobs.go](file:///e:/projekgowa/backend/internal/httpapi/jobs.go), [files_delivery.go](file:///e:/projekgowa/backend/internal/httpapi/files_delivery.go), [inbox.go](file:///e:/projekgowa/backend/internal/httpapi/inbox.go), [gowa_bridge.go](file:///e:/projekgowa/backend/internal/httpapi/gowa_bridge.go), [ops_reports.go](file:///e:/projekgowa/backend/internal/httpapi/ops_reports.go) (+ ekspor CSV `/api/v1/reports/export`), [qris.go](file:///e:/projekgowa/backend/internal/httpapi/qris.go) (QRIS per brand).
- [x] **Frontend Mint Pop Multi-Brand:**
  - Baru: [BrandContext.tsx](file:///e:/projekgowa/frontend/src/context/BrandContext.tsx) (Brand Switcher, `BrandBadge`, unsaved-changes guard modal, `BrandPickerModal`), [BrandsPage.tsx](file:///e:/projekgowa/frontend/src/pages/BrandsPage.tsx) (`/brands`), [BroadcastPage.tsx](file:///e:/projekgowa/frontend/src/pages/BroadcastPage.tsx) (`/broadcast`).
  - Diperbarui: [AppShell.tsx](file:///e:/projekgowa/frontend/src/components/mint/AppShell.tsx) (dropdown Brand Switcher header menggantikan pill statis, menu `Broadcast` & `Manajemen Brand`, gate kosong bila non-owner belum ditugaskan), [App.tsx](file:///e:/projekgowa/frontend/src/App.tsx), [api.ts](file:///e:/projekgowa/frontend/src/lib/api.ts), [OwnerDashboard.tsx](file:///e:/projekgowa/frontend/src/pages/OwnerDashboard.tsx), [CustomersPage.tsx](file:///e:/projekgowa/frontend/src/pages/CustomersPage.tsx), [ActionsPage.tsx](file:///e:/projekgowa/frontend/src/pages/ActionsPage.tsx), [ReportsPage.tsx](file:///e:/projekgowa/frontend/src/pages/ReportsPage.tsx), [FinancePage.tsx](file:///e:/projekgowa/frontend/src/pages/FinancePage.tsx), [WorkerDashboard.tsx](file:///e:/projekgowa/frontend/src/pages/WorkerDashboard.tsx), [WorkersPage.tsx](file:///e:/projekgowa/frontend/src/pages/WorkersPage.tsx), [IntegrationsPage.tsx](file:///e:/projekgowa/frontend/src/pages/IntegrationsPage.tsx), [AutomationPage.tsx](file:///e:/projekgowa/frontend/src/pages/AutomationPage.tsx), [SettingsPage.tsx](file:///e:/projekgowa/frontend/src/pages/SettingsPage.tsx), [AffiliateDashboard.tsx](file:///e:/projekgowa/frontend/src/pages/AffiliateDashboard.tsx), [AffiliatesAdminPage.tsx](file:///e:/projekgowa/frontend/src/pages/AffiliatesAdminPage.tsx), [OrdersPage.tsx](file:///e:/projekgowa/frontend/src/pages/OrdersPage.tsx), [TemplatesPage.tsx](file:///e:/projekgowa/frontend/src/pages/TemplatesPage.tsx), [AITrainingPage.tsx](file:///e:/projekgowa/frontend/src/pages/AITrainingPage.tsx), [InboxPage.tsx](file:///e:/projekgowa/frontend/src/pages/InboxPage.tsx).
- [x] **Verifikasi & Pengujian:**
  - Backend: [multibrand_prd_test.go](file:///e:/projekgowa/backend/internal/httpapi/multibrand_prd_test.go) (`TestMultiBrandPRD17ModulesAndEscalations`, `0.72s`), `TestTemplatesPackagesMediaImportExportAndSessionAssign` (`0.45s`), dan seluruh `go test ./...` (`15.062s`) **PASS**.
  - Frontend: `npx.cmd tsc --noEmit && npm.cmd run build` **PASS** (`158.45 kB` gzip, `3.80s`).
  - AGY Browser (read-only, tanpa kirim WA nyata): seluruh **16 halaman** + Header Brand Switcher (`Semua Brand` ↔ `Akademik` ↔ `Undangan Digital`) **PASS** dengan **`0` console error** dan **`0` HTTP 4xx/5xx error**.
