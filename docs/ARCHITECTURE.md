# ARCHITECTURE — Aplikasi Bisnis Jasa melalui WhatsApp ("Ping!")

## 1. Gaya Arsitektur
**Modular Monolith** (Go + Chi) + **SPA Frontend** (React + TypeScript + Vite + Tailwind + shadcn/ui) + **PostgreSQL** (`pgx/v5`, `sqlc`, `River`) + **GOWA** (service independen) + **Caddy** (reverse proxy & TLS).

Dioptimalkan untuk VPS **2 vCPU · RAM 2 GB · Storage 50 GB** yang juga melayani landing page statis.

```
[Internet / HTTPS]
        │
     [Caddy] ──> / (landing page statis jika dipasang)
        │    ──> /api/*, /ws, /hooks/*, /healthz, /readyz ──> [Backend Go+Chi :8080]
        │    ──> /app/* (atau subdomain app.*)            ──> [Static React Build]
        │
  ┌─────┴─────────────────────────────────────────┐
  │            Internal Docker Network            │
  │                                               │
  │  [Backend Go+Chi] ──> [PostgreSQL 16 + River] │
  │         │  ▲              (512 MB limit)      │
  │   HTTP  │  │ Webhook                          │
  │         ▼  │                                  │
  │       [GOWA :3000]  (independent, 256 MB)     │
  │         │                                     │
  │   Volume: gowa_storages   Volume: app_uploads │
  └───────────────────────────────────────────────┘
```

## 2. Batas Modul Backend (`backend/internal/`)
| Modul | Tanggung jawab |
|---|---|
| `config` | Parsing & validasi env saat startup; menolak `SIMULATION_MODE=true` pada `APP_ENV=production` |
| `clock` | Abstraksi waktu (`RealClock` / `TestClock`) untuk pengujian jadwal, deadline, dan ETA |
| `db` | Pool `pgx/v5`, helper transaksi (`WithTx`), kode generated `sqlc` |
| `queue` | Setup River job queue di PostgreSQL yang sama (atomik bersama mutasi bisnis) |
| `ws` | Hub WebSocket berbasis peran & `user_id` dengan pencabutan koneksi saat logout/nonaktif |
| `auth` | Hashing bcrypt, sesi cookie `HttpOnly`, bearer token opsional, pemulihan sandi, middleware RBAC |
| `identity` | Manajemen user, skill worker, rekening pencairan afiliasi, audit log |
| `customers` | Identitas pelanggan WA, percakapan, pesan, relasi `order_messages` |
| `dashboard` | Agregasi metrik operasional periode & pembanding (`Asia/Jakarta`), antrean `Perlu Tindakan` |
| `gateway` | Interface `WhatsAppGateway` + `SimulatorGateway` (toggle online/offline) + `GOWAGateway` (HTTP/webhook nyata) |
| `catalog` | (F05) Layanan, `price_versions`, `policy_versions`, template |
| `orders` | (F05–F07) Order, `quote_versions`, `approvals`, `order_briefs` |
| `ai` | (F06) Adapter SumoPod (`GLM-5.3-Flash`) + simulator, ekstraksi lampiran, mode Manual/Copilot/Auto |
| `payments` | (F07) Adapter gateway + simulator, invoice, alokasi idempoten, rekonsiliasi |
| `jobs` | (F08) Bursa tugas, klaim atomik, progres, reassignment |
| `files` | (F09) Upload privat di luar public web root, versi submission, QC owner, revisi |
| `delivery` | (F10) Single eligibility gate, pengiriman berurutan per file, rekonsiliasi |
| `affiliates` | (F11–F12) Kode unik, atribusi, komisi atomik, wallet ledger, pencairan manual |
| `scheduler` | (F13) Pengingat terjadwal sekali/berulang + re-check status sebelum kirim |

## 3. Target Anggaran Memori (VPS 2 GB)
| Service | Estimasi Idle | `mem_limit` |
|---|---|---|
| PostgreSQL 16 (`shared_buffers=256MB`) | 120–220 MB | 512 MB |
| Backend Go + Chi + River (embedded SPA) | 30–90 MB | 384 MB |
| GOWA (independent WA gateway) | 60–110 MB | 256 MB |
| Caddy (reverse proxy + TLS) | 20–40 MB | 128 MB |
| OS & Landing page headroom | ~400–600 MB | — |
| **Total batas container** | — | **1.280 MB** |

## 4. Isolasi Gangguan
- Backend membedakan **`/healthz`** (proses hidup), **`/readyz`** (DB siap), dan status **`gateway_connected`** (GOWA online/offline).
- Saat GOWA putus, dashboard owner, pembayaran, pemeriksaan hasil, dan seluruh transaksi tetap berfungsi; pengiriman keluar ditahan di antrean River.


## Pembaruan Multi-Brand PRD (2026-12-28)
- Sistem mendukung banyak Brand independen dari satu akun **Owner** dengan pemilih global di topbar (`Semua Brand` atau 1 Brand spesifik), sementara **Worker** (opsional `can_cs`) dan **Affiliate** dibatasi ketat ke brand penugasan melalui `user_brand_assignments`. Peran `manager` dihapus dari sistem.
- Laporan keuangan memakai mode biaya langsung per brand (`direct_only`) tanpa pembagian overhead bersama.
- Eskalasi AI dikirim ke nomor internal `owner_wa_number` secara idempoten dengan retry otomatis 1× dan peringatan in-app saat gagal/kosong; nomor owner tidak pernah muncul di balasan AI pelanggan maupun daftar penerima broadcast.
