# DATABASE — Skema Data & Invarian ("Ping!")

**Engine:** PostgreSQL 16 (`pgx/v5` + `sqlc` + `River`)  
**Konvensi waktu:** seluruh timestamp disimpan sebagai `TIMESTAMPTZ` (UTC) dan ditampilkan ke pengguna dalam zona waktu bisnis (`APP_TIMEZONE=Asia/Jakarta`).  
**Konvensi uang:** seluruh nominal rupiah disimpan sebagai `BIGINT` (bilangan bulat rupiah, tanpa float).  
**Migrasi:** `backend/migrations/0001..0003_*.sql` + tabel migrasi River (`rivermigrate`).

## Kelompok Tabel

### 1. Identitas & Pelanggan (`0001_identity_customers.sql`)
- `users`: akun internal (`owner`, `worker`, `affiliate`), `is_active`, `avatar_seed`.
- `sessions`: sesi login berbasis `token_hash` (SHA-256), `expires_at`, `revoked_at`.
- `password_reset_tokens`: token pemulihan sandi sekali pakai.
- `worker_skills`: relasi many-to-many skill worker yang disetujui owner.
- `affiliate_accounts`: profil afiliasi (1:1 ke `users`).
- `payout_accounts`: rekening tujuan pencairan afiliasi.
- `customers`: identitas WA (`wa_jid UNIQUE`), `latest_source`, `referred_by_affiliate_id`, `first_paid_order_id`.
- `conversations`: `ai_mode` (`manual`/`copilot`/`auto`), `unread_count`, `active_order_id`, `chat_version`.
- `messages`: `UNIQUE(gateway_account, gateway_message_id)` untuk deduplikasi event gateway; kolom `origin` memisahkan `customer`, `owner_phone`, `owner_ui`, `ai`, `scheduler`, `system`.
- `audit_events`: jejak audit tindakan berisiko tanpa menyalin data sensitif mentah.

### 2. Katalog, Order & Penugasan (`0002_catalog_orders_jobs.sql`)
- `services`, `price_versions`, `policy_versions`, `templates`.
- `orders`: memisahkan `status` (`draft`, `awaiting_initial_payment`, `active`, `closed`, `cancelled`) dari `payment_status` (`unpaid`, `dp_paid`, `paid_full`, `refunded`).
- `order_messages`: relasi eksplisit pesan ↔ order (mendukung pesan yang menyebut >1 order).
- `quote_versions`, `approvals`, `order_briefs`.
- `assignments`: `UNIQUE(order_id)`, memisahkan `worker_fee` dari harga jual pelanggan.
- `claims`: **partial unique index** `uq_claims_active_assignment ON claims(assignment_id) WHERE status = 'active'`.
- `ai_runs`, `ai_feedback`: histori token, versi prompt, draf, dan koreksi owner.

### 3. File, Pembayaran, Afiliasi & Operasional (`0003_files_payments_affiliates_ops.sql`)
- `assets`: metadata file privat di luar direktori publik (`sha256`, `storage_key`, `is_worker_visible`, `retention_hold`).
- `submissions`, `submission_files`, `reviews`.
- `deliveries`: `UNIQUE(order_id, submission_id, submission_file_id, recipient_jid)`.
- `invoices`, `provider_events` (`UNIQUE(provider, provider_event_id)`), `payments` (`UNIQUE(provider, provider_tx_ref)`), `allocations` (`UNIQUE(payment_id)`), `refunds`.
- `referral_codes`, `commission_rules`, `customer_attributions` (`UNIQUE(customer_id)`), `commissions` (`UNIQUE(order_id)`).
- `wallet_entries`: ledger mutasi untuk `pending`, `available`, `locked`, `paid_out`.
- `withdrawals`: `UNIQUE(idempotency_key)` + snapshot rekening saat pengajuan.
- `schedules`, `notifications`, `app_settings`.

## Invarian Data Utama
1. Tepat **1 klaim aktif** per `assignment_id`.
2. Tepat **1 pemrosesan** per `(provider, provider_event_id)` dan `(gateway_account, gateway_message_id)`.
3. Tepat **1 alokasi** per `payment_id`.
4. Tepat **1 hak komisi** per `order_id`.
5. Tepat **1 pengiriman logis** per `(order_id, submission_id, submission_file_id, recipient_jid)`.
6. Saldo tersedia afiliasi tidak boleh menjadi negatif; reservasi pencairan dilakukan dalam transaksi dengan `SELECT ... FOR UPDATE`.


## Pembaruan Multi-Brand PRD (Migrasi `0007_multi_brand_core.sql` · 2026-12-28)
- Tabel baru: `brands`, `user_brand_assignments` (`can_cs` untuk akses CS chat worker), `brand_devices`, `broadcasts`, `broadcast_recipients`, `brand_automations`, `ai_escalations`.
- Kolom `brand_id` ditambahkan ke: `ai_agents`, `templates`, `services`, `customers` (+ `internal_notes`), `conversations` (+ `gateway_device_id`), `orders`, `assignments`, `invoices`, `payments`, `allocations`, `refunds`, `commissions`, `wallet_entries`, `withdrawals`, `schedules`, `notifications`, `ai_runs`, `commission_rules`, `referral_codes`.
- Unique index komposit: `uq_templates_brand_code`, `uq_services_brand_code`, `uq_customers_brand_wa_jid`, `uq_commission_rules_brand_version`, `uq_ai_agents_brand`.
- Backup pra-migrasi: `.local/backups/pre_multibrand_0007.dump` (lulus uji restore & rekonsiliasi 100% cocok).
