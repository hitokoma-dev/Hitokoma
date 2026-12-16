-- Assistants that run in the cloud (ChatGPT, Claude.ai, Grok Bot) connect to /mcp by
-- signing in: the owner presses Allow on the hub, and the app gets a grant. A grant is one
-- app's access, revoked on its own by deleting it, which takes its tokens along.
CREATE TABLE oauth_grants (
  id            TEXT PRIMARY KEY,  -- the hidden id the owner's screen names it by
  client_id     TEXT NOT NULL,     -- the id the hub gave the app when it registered
  client_name   TEXT NOT NULL,
  redirect_host TEXT NOT NULL,
  resource      TEXT NOT NULL,     -- the audience: the hub's /mcp address when granted
  created_at    TEXT NOT NULL,
  refreshed_at  TEXT
);

-- A grant's codes and tokens; only their hashes are kept. A code works once, and so does
-- a refresh token. A used one stays until it expires, so a second use, which means a copy
-- got out, ends the grant.
CREATE TABLE oauth_tokens (
  hash         BLOB PRIMARY KEY,
  grant_id     TEXT NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
  kind         TEXT NOT NULL CHECK (kind IN ('code', 'access', 'refresh')),
  challenge    TEXT,  -- a code's PKCE challenge (S256)
  redirect_uri TEXT,  -- the address a code was sent to
  expires_at   TEXT NOT NULL,
  used_at      TEXT
);
CREATE INDEX oauth_tokens_grant ON oauth_tokens (grant_id);
