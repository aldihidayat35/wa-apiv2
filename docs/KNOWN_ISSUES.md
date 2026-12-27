# KNOWN ISSUES — Keterbatasan & Hambatan Terbuka

| ID | Status | Deskripsi | Dampak / Rencana |
|---|---|---|---|
| KI-01 | Info | Docker Engine / Docker Desktop tidak terpasang di host Windows ini | Pengembangan & pengujian lokal dijalankan native via Go + PostgreSQL 16 portabel di `E:\`. File `docker-compose.yml`, `Dockerfile`, dan `deploy/Caddyfile` tetap disiapkan untuk deployment VPS. |
| KI-02 | Info | Drive `C:` hanya tersisa ~3.62 GB | Seluruh dependency, cache Go/npm, dan PostgreSQL cluster disimpan di `E:\projekgowa\.tools\` dan `E:\projekgowa\.local\`. |
| KI-03 | `[S]` | Kredensial SumoPod (`GLM-5.3-Flash`) belum tersedia | F06 akan diuji melalui simulator terstruktur; adapter HTTP nyata siap menerima API key melalui `.env`. |
| KI-04 | `[S]` | Kredensial & kontrak Payment Gateway produksi belum tersedia | F07 akan diuji melalui simulator webhook/invoice; adapter nyata menunggu penunjukan provider (Midtrans/Xendit/Tripay/dll.). |
| KI-05 | Info | GOWA live (`whatsapp.exe` port `3001`) terhubung ke device `ad` milik pengguna | Sesuai aturan keselamatan produksi, pengembangan memakai simulator GOWA dan tidak menyentuh device `ad`. |
| KI-06 | Info | PowerShell ExecutionPolicy memblokir `npm.ps1` | Gunakan `npm.cmd` dan `npx.cmd`. |
