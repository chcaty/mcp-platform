CREATE SCHEMA IF NOT EXISTS mcp_platform;

CREATE TABLE mcp_platform.management_accounts (
  id            text        PRIMARY KEY,
  username      text        NOT NULL UNIQUE,
  display_name  text        NOT NULL DEFAULT '',
  password_hash text        NOT NULL,
  role          text        NOT NULL,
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
