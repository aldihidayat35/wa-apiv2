# DEPLOYMENT — Docker Compose, Caddy & Runbook VPS

Target produksi: **VPS 2 vCPU · RAM 2 GB · Storage 50 GB** (mendukung koeksistensi dengan landing page).

## 1. Persiapan Environment Produksi
1. Salin `.env.example` menjadi `.env.prod`.
2. Pastikan:
   - `APP_ENV=production`
   - `SIMULATION_MODE=false` (backend menolak start jika masih `true` di produksi!)
   - `GOWA_MODE=live`
   - `SESSION_SECRET` acak minimal 32 byte (`openssl rand -hex 32`)
   - `POSTGRES_PASSWORD` kuat
   - `APP_TIMEZONE=Asia/Jakarta`
3. Isi kredensial eksternal yang sudah disahkan owner (GOWA, SumoPod, Payment Gateway).

## 2. Menjalankan dengan Docker Compose
```bash
docker compose --env-file .env.prod up -d --build
```
Service yang berjalan:
- `postgres` (`postgres:16-alpine`, `mem_limit: 512m`, jaringan internal saja)
- `gowa` (service independen, `mem_limit: 256m`, volume `gowa_storages`)
- `backend` (Go + Chi + River + SPA statis, `mem_limit: 384m`, volume `app_uploads`)
- `caddy` (HTTPS otomatis, `mem_limit: 128m`, meneruskan `/api/*`, `/ws`, `/hooks/*` ke backend dan mempertahankan landing page)

## 3. Backup & Restore
- Database: `pg_dump -Fc` harian ke penyimpanan di luar VPS.
- Volume file: sinkronisasi `app_uploads` dan `gowa_storages` (terenkripsi).
- Sebelum aktivasi produksi, lakukan restore uji ke lingkungan terisolasi dengan pengiriman eksternal mati (U17).

## 4. Rollback
- Simpan tag image versi sebelumnya.
- Jangan menimpa database produksi saat rollback aplikasi kecuali migrasi destruktif telah direncanakan & dibackup.
