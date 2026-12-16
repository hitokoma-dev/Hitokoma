-- Whether a shared page's visitors see what its owner did on it (usePageState): the ticks,
-- the picks, what was typed into its forms. It's the owner's choice, made in the Share
-- dialog, and a new link starts with it off.
--   * share_state is that choice. Stopping sharing clears it, so sharing again starts hidden.
--   * share_state_legacy marks a link shared before the choice existed: visitors saw the
--     owner's state then, so it stays shown, and the dialog says so, until the owner sets
--     the choice or stops sharing.
--   * share_rev rises with every change to the page's sharing. The dialog sends the one it
--     showed, so a dialog left open can't change a link that another tab replaced or a
--     choice another tab made.
--   * visitor_state_rev is the state's revision as visitors are told it. It rises when the
--     choice changes, and when the state changes while it's shown; while it's hidden it
--     stays still, so visitors learn nothing of when or how often the owner acts. On a
--     shared page it starts at the state's own revision, so a visitor's tab left open
--     across the upgrade never sees it fall; on any other it starts at 0, so a link made
--     later says nothing of how often the owner saved before it.
ALTER TABLE pages ADD COLUMN share_state INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pages ADD COLUMN share_state_legacy INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pages ADD COLUMN share_rev INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pages ADD COLUMN visitor_state_rev INTEGER NOT NULL DEFAULT 0;
UPDATE pages SET share_state = 1, share_state_legacy = 1 WHERE share_token IS NOT NULL;
UPDATE pages SET visitor_state_rev = coalesce((SELECT revision FROM page_state WHERE page_id = pages.id), 0)
  WHERE share_token IS NOT NULL;
