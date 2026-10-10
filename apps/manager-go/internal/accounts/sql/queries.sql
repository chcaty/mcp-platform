-- name: CountAccounts :one
SELECT count(*) FROM mcp_platform.management_accounts;

-- name: ListAccounts :many
SELECT a.id, a.username, a.display_name, a.password_hash, a.role, a.enabled,
       a.created_at, a.updated_at,
       COALESCE(array_agg(m.mcp_id ORDER BY m.mcp_id) FILTER (WHERE m.mcp_id IS NOT NULL), ARRAY[]::text[])::text[] AS mcp_ids
FROM mcp_platform.management_accounts a
LEFT JOIN mcp_platform.management_account_mcps m ON m.account_id = a.id
GROUP BY a.id
ORDER BY a.username;

-- name: GetAccountByID :one
SELECT a.id, a.username, a.display_name, a.password_hash, a.role, a.enabled,
       a.created_at, a.updated_at,
       COALESCE(array_agg(m.mcp_id ORDER BY m.mcp_id) FILTER (WHERE m.mcp_id IS NOT NULL), ARRAY[]::text[])::text[] AS mcp_ids
FROM mcp_platform.management_accounts a
LEFT JOIN mcp_platform.management_account_mcps m ON m.account_id = a.id
WHERE a.id = $1
GROUP BY a.id;

-- name: GetAccountByUsername :one
SELECT a.id, a.username, a.display_name, a.password_hash, a.role, a.enabled,
       a.created_at, a.updated_at,
       COALESCE(array_agg(m.mcp_id ORDER BY m.mcp_id) FILTER (WHERE m.mcp_id IS NOT NULL), ARRAY[]::text[])::text[] AS mcp_ids
FROM mcp_platform.management_accounts a
LEFT JOIN mcp_platform.management_account_mcps m ON m.account_id = a.id
WHERE a.username = $1
GROUP BY a.id;

-- name: InsertAccount :exec
INSERT INTO mcp_platform.management_accounts
  (id, username, display_name, password_hash, role, enabled, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: UpdateAccount :exec
UPDATE mcp_platform.management_accounts
SET username = $2, display_name = $3, password_hash = $4, role = $5,
    enabled = $6, updated_at = $7
WHERE id = $1;

-- name: DeleteAccount :exec
DELETE FROM mcp_platform.management_accounts WHERE id = $1;

-- name: CountEnabledAdminsExcluding :one
SELECT count(*) FROM mcp_platform.management_accounts
WHERE role = 'admin' AND enabled = true AND id <> $1;

-- name: DeleteAccountMCPs :exec
DELETE FROM mcp_platform.management_account_mcps WHERE account_id = $1;

-- name: InsertAccountMCP :exec
INSERT INTO mcp_platform.management_account_mcps (account_id, mcp_id) VALUES ($1, $2);

-- name: DeleteExpiredSessions :exec
DELETE FROM mcp_platform.management_sessions WHERE expires_at <= $1;

-- name: InsertSession :exec
INSERT INTO mcp_platform.management_sessions (token_hash, account_id, expires_at, created_at)
VALUES ($1, $2, $3, $4);

-- name: GetSessionAccount :one
SELECT a.id, a.username, a.display_name, a.password_hash, a.role, a.enabled,
       a.created_at, a.updated_at,
       COALESCE(array_agg(m.mcp_id ORDER BY m.mcp_id) FILTER (WHERE m.mcp_id IS NOT NULL), ARRAY[]::text[])::text[] AS mcp_ids
FROM mcp_platform.management_sessions s
JOIN mcp_platform.management_accounts a ON a.id = s.account_id
LEFT JOIN mcp_platform.management_account_mcps m ON m.account_id = a.id
WHERE s.token_hash = $1 AND s.expires_at > $2
GROUP BY a.id;

-- name: DeleteSession :exec
DELETE FROM mcp_platform.management_sessions WHERE token_hash = $1;

-- name: DeleteAccountSessions :exec
DELETE FROM mcp_platform.management_sessions WHERE account_id = $1;
