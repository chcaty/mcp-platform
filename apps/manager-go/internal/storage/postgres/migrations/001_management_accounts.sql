CREATE TABLE mcp_platform.management_accounts (
  id            text        PRIMARY KEY,
  username      text        NOT NULL UNIQUE,
  display_name  text        NOT NULL DEFAULT '',
  password_hash text        NOT NULL,
  role          text        NOT NULL CHECK (role IN ('admin', 'project')),
  enabled       boolean     NOT NULL DEFAULT true,
  created_at    timestamptz NOT NULL,
  updated_at    timestamptz NOT NULL
);

CREATE TABLE mcp_platform.management_account_mcps (
  account_id text NOT NULL REFERENCES mcp_platform.management_accounts(id) ON DELETE CASCADE,
  mcp_id     text NOT NULL,
  PRIMARY KEY (account_id, mcp_id)
);

CREATE TABLE mcp_platform.management_sessions (
  token_hash text        PRIMARY KEY,
  account_id text        NOT NULL REFERENCES mcp_platform.management_accounts(id) ON DELETE CASCADE,
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL
);

CREATE INDEX management_sessions_account_idx ON mcp_platform.management_sessions (account_id);
CREATE INDEX management_sessions_expiry_idx ON mcp_platform.management_sessions (expires_at);

-- Import the transitional v1 document table when it exists. Dynamic SQL is
-- required because a fresh database has no such relation to resolve.
DO $migration$
BEGIN
  IF to_regclass('mcp_platform.platform_accounts') IS NOT NULL THEN
    EXECUTE $sql$
      INSERT INTO mcp_platform.management_accounts
        (id, username, display_name, password_hash, role, enabled, created_at, updated_at)
      SELECT payload->'account'->>'id', payload->'account'->>'username',
             COALESCE(payload->'account'->>'displayName', ''),
             payload->'account'->>'passwordHash', payload->'account'->>'role',
             COALESCE((payload->'account'->>'enabled')::boolean, true),
             (payload->'account'->>'createdAt')::timestamptz,
             (payload->'account'->>'updatedAt')::timestamptz
      FROM mcp_platform.platform_accounts
      WHERE payload->>'kind' = 'account'
      ON CONFLICT (id) DO NOTHING
    $sql$;

    EXECUTE $sql$
      INSERT INTO mcp_platform.management_account_mcps (account_id, mcp_id)
      SELECT payload->'account'->>'id', jsonb_array_elements_text(
        COALESCE(payload->'account'->'mcpIds', '[]'::jsonb)
      )
      FROM mcp_platform.platform_accounts
      WHERE payload->>'kind' = 'account'
      ON CONFLICT DO NOTHING
    $sql$;

    EXECUTE $sql$
      INSERT INTO mcp_platform.management_sessions (token_hash, account_id, expires_at, created_at)
      SELECT regexp_replace(id, '^session:', ''), payload->'session'->>'accountId',
             (payload->'session'->>'expiresAt')::timestamptz, now()
      FROM mcp_platform.platform_accounts
      WHERE payload->>'kind' = 'session'
      ON CONFLICT (token_hash) DO NOTHING
    $sql$;
  END IF;
END
$migration$;

---- create above / drop below ----

DROP TABLE mcp_platform.management_sessions;
DROP TABLE mcp_platform.management_account_mcps;
DROP TABLE mcp_platform.management_accounts;
