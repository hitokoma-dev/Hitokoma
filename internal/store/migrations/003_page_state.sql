-- What a page's code keeps for its owner (usePageState): the ticks on a list, the items
-- added to it, a game's guesses. The page writes it through the hub's page; an agent
-- reads it and can clear it with an edit. One row per page, which a delete takes along.
-- state is NULL once an edit cleared it; revision only rises, so an open page can tell.
CREATE TABLE page_state (
  page_id    TEXT PRIMARY KEY REFERENCES pages (id) ON DELETE CASCADE,
  state      TEXT,
  revision   INTEGER NOT NULL,
  saved_at   TEXT NOT NULL
);
