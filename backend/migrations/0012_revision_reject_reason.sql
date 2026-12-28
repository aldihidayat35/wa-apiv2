ALTER TABLE revision_approval_requests ADD COLUMN IF NOT EXISTS reject_reason TEXT NOT NULL DEFAULT '';
