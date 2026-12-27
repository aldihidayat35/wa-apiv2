# API & WebSocket Contract — "Ping!"

Base URL lokal (dev): `http://127.0.0.1:8080`  
Autentikasi: Cookie `ping_session` (`HttpOnly; SameSite=Lax`) atau header `Authorization: Bearer <token>`.

## 1. Kesehatan Sistem (Publik / Minimum)
| Method | Path | Deskripsi |
|---|---|---|
| `GET` | `/healthz` | Liveness backend (HTTP 200 jika proses hidup) |
| `GET` | `/readyz` | Readiness DB + status terpisah `gateway_connected` |
| `GET` | `/api/v1/system/health` | Status aplikasi, mode simulasi, status gateway GOWA & waktu sinkron terakhir |

## 2. Autentikasi & Sesi
| Method | Path | Akses | Deskripsi |
|---|---|---|---|
| `POST` | `/api/v1/auth/login` | Publik | Login email & password → set cookie + kembalikan profil user |
| `POST` | `/api/v1/auth/logout` | Auth | Cabut sesi di DB & putus WebSocket aktif |
| `GET` | `/api/v1/auth/me` | Auth | Profil user aktif, role, skill (worker), info mode simulasi |
| `POST` | `/api/v1/auth/recover` | Publik | Buat token pemulihan sandi (preview link hanya saat `SIMULATION_MODE=true`) |
| `POST` | `/api/v1/auth/reset-password` | Publik | Ganti sandi menggunakan token sekali pakai |

## 3. Identitas, RBAC & Data Inti (F03)
| Method | Path | Akses | Deskripsi |
|---|---|---|---|
| `GET` | `/api/v1/dashboard/summary?period=7d\|1d\|30d` | Owner | Ringkasan operasional, grafik aktivitas, chat terbaru, koneksi, perlu tindakan |
| `GET` | `/api/v1/users` | Owner | Daftar semua user beserta skill worker & info akun afiliasi |
| `POST` | `/api/v1/users` | Owner | Buat akun internal baru (`owner`/`worker`/`affiliate`) |
| `PATCH` | `/api/v1/users/{id}` | Owner | Update nama, role, atau `is_active` (menonaktifkan user langsung mencabut semua sesi & WS) |
| `PUT` | `/api/v1/users/{id}/skills` | Owner | Atur daftar skill worker |
| `GET` | `/api/v1/customers` | Owner | Daftar pelanggan & jumlah order aktif |
| `GET` | `/api/v1/customers/{id}` | Owner | Detail pelanggan beserta order & percakapan |
| `GET` | `/api/v1/worker/overview` | Worker / Owner | Ringkasan bursa sesuai skill & pekerjaan milik worker |
| `GET` | `/api/v1/affiliate/overview` | Affiliate / Owner | Kode referral, saldo (tertunda/tersedia/terkunci/dicairkan), riwayat tersamarkan |
| `GET` | `/api/v1/affiliate/payout-account` | Affiliate / Owner | Baca rekening tujuan sendiri |
| `PUT` | `/api/v1/affiliate/payout-account` | Affiliate / Owner | Simpan/ubah rekening tujuan sendiri |
| `GET` | `/api/v1/notifications` | Auth | Notifikasi milik user aktif |
| `POST` | `/api/v1/notifications/{id}/read` | Auth | Tandai notifikasi dibaca |
| `GET` | `/api/v1/audit-events` | Owner | Log audit aktivitas terbaru |

## 4. Simulator Dev (Hanya aktif jika `SIMULATION_MODE=true`)
| Method | Path | Akses | Deskripsi |
|---|---|---|---|
| `POST` | `/api/v1/simulator/gateway/status` | Owner | Toggle status GOWA simulator (`online`: true/false) + broadcast WS |

## 5. Kontrak Integrasi Mendatang (F04–F12)
- `POST /hooks/whatsapp` — Webhook event GOWA (F04)
- `POST /hooks/payments` — Webhook payment gateway (F07)
- `POST /jobs/{id}/claim` — Klaim tugas atomik worker (F08)
- `POST /orders/{id}/submissions` — Ajukan pemeriksaan hasil (F09)
- `POST /orders/{id}/reviews` — Persetujuan/revisi owner (F09)
- `POST /withdrawals` — Pengajuan pencairan saldo afiliasi (F12)

## 6. WebSocket (`GET /ws`)
- Memerlukan sesi aktif (`ping_session` atau `?token=...` hanya untuk klien non-browser terotorisasi).
- Setiap event difilter berdasarkan `role` dan `user_id`.
- Ketika user `logout` atau dinonaktifkan (`is_active=false`), hub langsung menutup koneksi WebSocket user tersebut.


## Endpoint Multi-Brand PRD (2026-12-28)
- Brands & Penugasan: `GET/POST /api/v1/brands`, `PUT /api/v1/brands/{id}`, `GET/PUT /api/v1/brands/{id}/assignments`, `PUT /api/v1/users/{id}/brands`, `PUT /api/v1/gowa/devices/{device_id}/brand`.
- Pengaturan Global: `GET/PUT /api/v1/settings/global` (`owner_wa_number`, `default_dp_percent`, `default_working_hours`, `escalation_triggers`, `escalation_max_retries`).
- Broadcast (Modul 10): `GET/POST /api/v1/broadcasts`, `GET/DELETE /api/v1/broadcasts/{id}`, `POST /api/v1/broadcasts/{id}/send`, `POST /api/v1/broadcasts/{id}/cancel`, `POST /api/v1/broadcasts/run-due`.
- Automasi Brand (Modul 11): `GET/POST /api/v1/automations`, `PUT/DELETE /api/v1/automations/{id}`, `POST /api/v1/automations/{id}/copy`.
- Eskalasi AI ke WA Owner: `GET /api/v1/ai/escalations`, `POST /api/v1/ai/escalations/{id}/retry`, `POST /api/v1/ai/escalations/{id}/resolve`.
- Pelanggan & Laporan: `PATCH /api/v1/customers/{id}/notes`, `GET /api/v1/reports/export` (CSV sesuai filter brand & tanggal), `GET /api/v1/finance/summary`.
- Seluruh endpoint daftar/detail menerima filter `?brand_id=` (atau header `X-Brand-Id`/`X-Brand-Scope`) dengan verifikasi `user_brand_assignments` live di server.
