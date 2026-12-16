package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// PageState is what a page's code keeps for its owner (usePageState in the kit): the ticks
// on a list, the items added to it, a game's guesses. The page writes it through the hub's
// page, never an agent. A page has it with or without data.
type PageState struct {
	State    json.RawMessage // nil while nothing is kept, or after an edit cleared it
	Revision int64           // rises with every save and every clearing
	SavedAt  time.Time
}

// PutState keeps a page's state, saved by a frame running the page's layout at layoutRev.
// If the layout changed since, it's ErrConflict: that frame ran code the page no longer
// has, and an edit may have cleared the state it would overwrite. It returns the state's
// new revision.
func (s *Store) PutState(ctx context.Context, pageID string, layoutRev int, state json.RawMessage) (int64, error) {
	var rev int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var current int
		err := tx.QueryRowContext(ctx, `SELECT layout_rev FROM pages WHERE id = ?`, pageID).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != layoutRev {
			return ErrConflict
		}
		return tx.QueryRowContext(ctx, `INSERT INTO page_state (page_id, state, revision, saved_at)
			VALUES (?, ?, 1, ?)
			ON CONFLICT (page_id) DO UPDATE SET state = excluded.state, revision = page_state.revision + 1,
				saved_at = excluded.saved_at
			RETURNING revision`, pageID, string(state), now()).Scan(&rev)
	})
	if err != nil {
		return 0, err
	}
	return rev, nil
}

// clearState empties a page's state in an edit's transaction. The row stays, with its
// revision raised, so revisions only rise and an open page sees the clearing.
func clearState(ctx context.Context, tx *sql.Tx, pageID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE page_state SET state = NULL, revision = revision + 1, saved_at = ?
		WHERE page_id = ?`, now(), pageID)
	return err
}
