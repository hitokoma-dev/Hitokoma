-- A shared page's link carries a secret token. It's kept as it is and not as a hash, so
-- the page's owner can copy the link again; 001 had a column for a hash, which nothing
-- ever wrote, and one for when sharing began, which nothing read. A column an index uses
-- can't be dropped, so the index goes first.
DROP INDEX pages_share;
ALTER TABLE pages DROP COLUMN share_token_hash;
ALTER TABLE pages DROP COLUMN shared_at;
ALTER TABLE pages ADD COLUMN share_token TEXT;
CREATE UNIQUE INDEX pages_share ON pages (share_token) WHERE share_token IS NOT NULL;
