-- name: GetUserByEmail :one
SELECT id, email, password_hash, full_name, phone, role, is_active, avatar_seed, created_at, updated_at
FROM users
WHERE lower(email) = lower($1)
LIMIT 1;

-- name: GetUserByID :one
SELECT id, email, password_hash, full_name, phone, role, is_active, avatar_seed, created_at, updated_at
FROM users
WHERE id = $1
LIMIT 1;

-- name: ListUsers :many
SELECT id, email, full_name, phone, role, is_active, avatar_seed, created_at, updated_at
FROM users
ORDER BY
  CASE role WHEN 'owner' THEN 0 WHEN 'worker' THEN 1 ELSE 2 END,
  full_name ASC;

-- name: CreateUser :one
INSERT INTO users (id, email, password_hash, full_name, phone, role, is_active, avatar_seed)
VALUES ($1, lower($2), $3, $4, $5, $6, $7, $8)
RETURNING id, email, full_name, phone, role, is_active, avatar_seed, created_at, updated_at;

-- name: UpdateUser :one
UPDATE users
SET full_name = $2,
    phone = $3,
    role = $4,
    is_active = $5,
    updated_at = NOW()
WHERE id = $1
RETURNING id, email, full_name, phone, role, is_active, avatar_seed, created_at, updated_at;

-- name: UpdateUserPassword :exec
UPDATE users
SET password_hash = $2,
    updated_at = NOW()
WHERE id = $1;

-- name: CreateSession :one
INSERT INTO sessions (id, user_id, token_hash, user_agent, expires_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, user_id, token_hash, expires_at, revoked_at, created_at;

-- name: GetActiveSessionByTokenHash :one
SELECT s.id, s.user_id, s.expires_at,
       u.email, u.full_name, u.phone, u.role, u.is_active, u.avatar_seed
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1
  AND s.revoked_at IS NULL
  AND s.expires_at > NOW()
  AND u.is_active = TRUE
LIMIT 1;

-- name: RevokeSessionByTokenHash :exec
UPDATE sessions
SET revoked_at = NOW()
WHERE token_hash = $1 AND revoked_at IS NULL;

-- name: RevokeAllUserSessions :exec
UPDATE sessions
SET revoked_at = NOW()
WHERE user_id = $1 AND revoked_at IS NULL;

-- name: ListWorkerSkillsByUser :many
SELECT skill_code
FROM worker_skills
WHERE user_id = $1
ORDER BY skill_code ASC;

-- name: DeleteWorkerSkillsByUser :exec
DELETE FROM worker_skills
WHERE user_id = $1;

-- name: InsertWorkerSkill :exec
INSERT INTO worker_skills (user_id, skill_code, approved_by)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, skill_code) DO NOTHING;

-- name: GetAffiliateAccountByUser :one
SELECT id, user_id, display_code, status, created_at, updated_at
FROM affiliate_accounts
WHERE user_id = $1
LIMIT 1;

-- name: CreateAuditEvent :exec
INSERT INTO audit_events (id, actor_id, actor_role, action, object_type, object_id, correlation_id, metadata)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);
