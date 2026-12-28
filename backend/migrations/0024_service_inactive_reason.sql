-- 0024_service_inactive_reason.sql
-- Tambahkan kolom opsional inactive_reason pada tabel services
-- agar admin dapat mencatat alasan layanan dinonaktifkan / stok kosong.
ALTER TABLE services
    ADD COLUMN IF NOT EXISTS inactive_reason TEXT NOT NULL DEFAULT '';
