-- Hitokoma's whole schema. Migrations are numbered and only ever added: once a release
-- has shipped this file, a change is a new file.

-- What the hub remembers about itself, such as its public address, so a command run
-- beside it prints links that work.
CREATE TABLE settings (
  name  TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

-- The keys agents present. There is one, named "default"; only its hash is kept.
CREATE TABLE keys (
  name       TEXT PRIMARY KEY,
  key_hash   BLOB NOT NULL UNIQUE,
  created_at TEXT NOT NULL
);

-- A page: its address, its layout, and who may open it.
--   * id is hidden and never reused. name is the address (/p/{name}) and can be taken
--     again after a delete, so an open tab tells the two pages apart by id.
--   * layout_rev rises with every edit. An edit names the one it was built on.
--   * share_token_hash is set while the page is shared by a secret link.
--   * collected_at is when an agent first collected this page's messages.
CREATE TABLE pages (
  id               TEXT PRIMARY KEY,
  name             TEXT NOT NULL UNIQUE,
  agent            TEXT NOT NULL,
  title            TEXT NOT NULL,
  style            TEXT NOT NULL,
  source           TEXT NOT NULL,
  compiled_js      TEXT NOT NULL,
  kit_hash         TEXT NOT NULL,
  data_schema      TEXT NOT NULL,
  sample_data      TEXT NOT NULL,
  layout_rev       INTEGER NOT NULL DEFAULT 1,
  compile_error    TEXT,
  share_token_hash BLOB,
  shared_at        TEXT,
  collected_at     TEXT,
  created_at       TEXT NOT NULL,
  updated_at       TEXT NOT NULL
);
CREATE UNIQUE INDEX pages_share ON pages (share_token_hash) WHERE share_token_hash IS NOT NULL;

-- A page's latest data and how its last run went.
--   * A failed run keeps the last good data, so data and data_as_of are empty only until
--     the first good push, or after an edit cleared data that no longer fit.
--   * cleared_at_rev records that clearing, so the page can say why it waits.
--   * revision rises with every push and every clearing, so an open page can tell its
--     data changed. The time a push arrived can't tell: two can land in one second.
CREATE TABLE page_data (
  page_id         TEXT PRIMARY KEY REFERENCES pages (id) ON DELETE CASCADE,
  data            TEXT,
  data_as_of      TEXT,
  run_status      TEXT NOT NULL CHECK (run_status IN ('complete', 'partial', 'failed')),
  received_at     TEXT NOT NULL,
  next_update_due TEXT,
  change_note     TEXT,
  cleared_at_rev  INTEGER,
  revision        INTEGER NOT NULL DEFAULT 0
);

-- The owner's messages to a page's agent, and the agent's replies: one conversation per
-- page.
--   * AUTOINCREMENT: an id never comes back. Without it, deleting a page whose messages
--     had the highest ids would let the next message take one, and an agent's late reply
--     to a deleted message would land in another page's conversation.
--   * client_key: the browser makes one per message and sends it again with a retry, so a
--     send whose answer was lost isn't stored twice.
--   * A message has at most one reply, so a retried reply can't be stored twice either.
CREATE TABLE messages (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  page_id       TEXT NOT NULL REFERENCES pages (id) ON DELETE CASCADE,
  role          TEXT NOT NULL CHECK (role IN ('owner', 'agent')),
  body          TEXT NOT NULL,
  action        TEXT,
  item          TEXT,
  reply_to      INTEGER REFERENCES messages (id) ON DELETE CASCADE,
  reply_key     TEXT,
  answered_at   TEXT,
  claimed_until TEXT,
  created_at    TEXT NOT NULL,
  client_key    TEXT
);
CREATE INDEX messages_conversation ON messages (page_id, id);
CREATE INDEX messages_waiting ON messages (page_id, id) WHERE role = 'owner' AND answered_at IS NULL;
CREATE UNIQUE INDEX messages_client_key ON messages (page_id, client_key)
  WHERE role = 'owner' AND client_key IS NOT NULL;
CREATE UNIQUE INDEX messages_one_reply ON messages (reply_to) WHERE role = 'agent';

-- The owner's sign-ins. The cookie holds 32 random bytes; only their hash is kept.
CREATE TABLE sessions (
  id_hash    BLOB PRIMARY KEY,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);

-- Sign-in links printed by `hitokoma login`. Each works once, for a few minutes.
CREATE TABLE sign_in_links (
  token_hash BLOB PRIMARY KEY,
  expires_at TEXT NOT NULL
);
