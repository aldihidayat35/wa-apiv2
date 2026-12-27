ALTER TABLE services
  ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '';

ALTER TABLE orders
  DROP CONSTRAINT IF EXISTS orders_service_id_fkey;
ALTER TABLE orders
  ADD CONSTRAINT orders_service_id_fkey
  FOREIGN KEY (service_id) REFERENCES services(id) ON DELETE SET NULL;

ALTER TABLE quote_versions
  DROP CONSTRAINT IF EXISTS quote_versions_service_price_version_id_fkey;
ALTER TABLE quote_versions
  ADD CONSTRAINT quote_versions_service_price_version_id_fkey
  FOREIGN KEY (service_price_version_id) REFERENCES price_versions(id) ON DELETE SET NULL;
