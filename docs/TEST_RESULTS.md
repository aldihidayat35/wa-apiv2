# TEST RESULTS — "Ping!"

Catatan hasil pengujian aktual yang benar-benar dijalankan selama pengembangan.

| Tanggal | Fase | Perintah / Skenario | Hasil | Catatan |
|---|---|---|---|---|
| 2026-12-27 | F00 | Audit environment (`node`, `npm.cmd`, `git`, disk, ports) | PASS | `E:` 40.22 GB free, `C:` 3.62 GB free, GOWA real port 3001 aktif (tidak disentuh) |

_(Akan diperbarui otomatis setelah setiap fase F01–F15 selesai diuji.)_
| 2026-12-27 | F01–F03 | `migrate.exe` 2×, `seed.exe` 2×, `go test -v ./...` (`TestConfig*`, `TestHealthAndGatewaySeparation`, `TestRBACAndSessionRevocation_U16_V05`) | PASS | Idempoten 0 baru di run ke-2; 401/403/no PII leak/revokasi sesi & WS lulus |
| 2026-12-27 | F02 | Chrome DevTools MCP 5 viewport (`1586×992`, `1366×768`, `1024×768`, `390×844`, `360×800`) + gateway offline toggle | PASS | Zero horizontal overflow di semua viewport; `Nunito Sans` loaded; WS offline banner muncul real-time |
| 2026-12-27 | F04–F08 | `go test -v ./...` (`TestWebhookDedupAndPhoneTakeover_V06_U10`, `TestMultiOrderAmbiguousAndAIBlurryPromptInjection_U02_U03_V08_V07`, `TestPaymentIdempotencyAndReconciliation_U01_U08_V09`, `TestConcurrentJobClaimAndReassign_U04_V10`) | PASS | Seluruh 10 test suite lulus 100% |
| 2026-12-27 | F04–F08 | `npx.cmd tsc --noEmit && npm.cmd run build` | PASS | dist selesai 2.87s, JS 86.74 kB gzip, 0 error TypeScript |
| 2026-12-27 | F09–F14 | `go test -v ./...` (14 test: config, RBAC, WS revocation, inbox/takeover, AI guardrails, payments/idempotency, job claim race, QC/delivery gate, affiliates/refund, parallel withdrawals/double-click, schedules/reports) | PASS | 14/14 lulus 100% (9.21s) |
| 2026-12-27 | F14 | `U17` Backup & Restore (`pg_dump -Fc` → `pg_restore` → `gowa_biz_restore_test`) | PASS | 8/8 tabel cocok tepat (`users=6`, `customers=4`, `messages=248`, `orders=5`, `assignments=3`, `commissions=1`, `wallet_entries=1`, `templates=4`) dalam 1.112 ms |
| 2026-12-27 | F14 | Live RAM & Latency (30 reqs `/api/v1/system/health`) | PASS | `server.exe`: **13.7 MB**, `whatsapp.exe`: **55.5 MB**, `postgres.exe`: **160.7 MB** (total ~230 MB / 2 GB VPS); `p50=11.78ms`, `p95=12.52ms` |
| 2026-12-27 | F15 | `npx.cmd tsc --noEmit && npm.cmd run build` + final UI screenshots (`Dashboard`, `Inbox 3-panel`, `Orders`) | PASS | JS 88.45 kB gzip, zero placeholder routes, zero horizontal overflow |
| 2026-12-27 | F04-Live | `go test -v ./...` (`TestGowaLiveBridgeMocked` + 14 existing tests) | PASS | 15/15 lulus 100% (9.36s): device/webhook sync, strip `status@broadcast`, DM/group filter, QR proxy, path traversal 400, default `manual`, group AI 409 |
| 2026-12-27 | F04-Live | Live GOWA sync (`POST /api/v1/gowa/devices/ad/webhook/sync` + read-only checks) | PASS | Webhook `ad` terhubung (`HTTP 200`, secret set), 2.259 chat asli & kontak terbaca, 0 pesan uji dikirim ke kontak nyata |
| 2026-12-27 | F04-Live | `npx.cmd tsc --noEmit && npm.cmd run build` + screenshot `/integrations`, `/inbox`, `/dashboard` (`1586×992`) | PASS | JS 95.05 kB gzip, 0 error TS, tampilan Mint Pop live bersih |


## Uji PRD Multi-Brand (17 Modul + Eskalasi AI) (2026-12-28)
- `TestMultiBrandPRD17ModulesAndEscalations` — **PASS** (`0.72s`): role `manager` ditolak (`400`), Brand CRUD/rename/new zero-state, AI Agent auto-sync, isolasi katalog & harga, template A ditolak (`403`) di sesi B, kontak sama beda brand terpisah + catatan internal terisolasi, balasan ke nomor kedua Brand A memakai device kedua, pencabutan akses Worker AB menolak tab lama Brand A (`403`) tanpa memutus Brand B, komisi A (10% = Rp10.000) vs B (15% = Rp15.000) idempoten, Worker A ditolak (`403`) di Job B, ekspor CSV terisolasi per brand, broadcast A mengecualikan kontak B & nomor WA owner, salin automasi A→B independen, eskalasi AI ke WA owner (kosong → `failed` aman, transient error → retry 1× sukses, idempoten tanpa pesan ganda, sanitasi nomor owner).
- `TestTemplatesPackagesMediaImportExportAndSessionAssign` — **PASS** (`0.45s`).
- `go test ./...` — **PASS** (`internal/httpapi` `15.062s`, `internal/ai`, `internal/config`, `internal/qris`).
- Frontend `npx.cmd tsc --noEmit && npm.cmd run build` — **PASS** (`158.45 kB` gzip, `3.80s`).
- Uji `pg_restore` backup `pre_multibrand_0007.dump` — **PASS** (100% cocok dengan baseline sebelum migrasi).
- AGY Browser (read-only) — **16/16 halaman PASS**, `0` console error, `0` HTTP 4xx/5xx.
