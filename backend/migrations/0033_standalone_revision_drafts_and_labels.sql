-- 0033_standalone_revision_drafts_and_labels.sql
-- Support orderless revision drafts (e.g. legacy WA chats without prior Ping! order),
-- formal structured revision details, mandatory reject reasons, completed state,
-- and fast purple "Revisi" badge lookups.

ALTER TABLE revision_approval_requests
  ALTER COLUMN order_id DROP NOT NULL;

ALTER TABLE revision_approval_requests
  DROP CONSTRAINT IF EXISTS revision_approval_requests_status_check;

ALTER TABLE revision_approval_requests
  ADD CONSTRAINT revision_approval_requests_status_check
  CHECK (status IN ('pending', 'approved', 'rejected', 'failed', 'completed'));

ALTER TABLE revision_approval_requests
  ADD COLUMN IF NOT EXISTS title TEXT NOT NULL DEFAULT 'Revisi Pesanan';

ALTER TABLE revision_approval_requests
  ADD COLUMN IF NOT EXISTS deadline_note TEXT NOT NULL DEFAULT '';

ALTER TABLE revision_approval_requests
  ADD COLUMN IF NOT EXISTS attached_filename TEXT NOT NULL DEFAULT '';

ALTER TABLE revision_approval_requests
  ADD COLUMN IF NOT EXISTS reject_reason TEXT NOT NULL DEFAULT '';

ALTER TABLE revision_approval_requests
  ADD COLUMN IF NOT EXISTS completed_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_rev_approval_conv_status
  ON revision_approval_requests (conversation_id, status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_rev_approval_brand_approved
  ON revision_approval_requests (brand_id, status)
  WHERE status = 'approved';
