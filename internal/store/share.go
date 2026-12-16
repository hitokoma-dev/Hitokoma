package store

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
)

// A page is shared by a link that carries a secret token. The token is kept as it is, not
// as a hash: the owner copies the link again whenever they like, and it opens no more than
// the page's data, which sits beside it in the same database. The cost is that a stolen
// copy of the database holds working links until they're replaced.

// ErrNotShared means a page's link was to be replaced and the page has none.
var ErrNotShared = errors.New("the page isn't shared")

// Shared says the page can be opened with its share link.
func (p Page) Shared() bool { return p.shareToken != "" }

// ShareToken is the secret in the page's share link, or "" when it isn't shared. It's for
// the owner's screen alone: no answer to an agent or a visitor carries it.
func (p Page) ShareToken() string { return p.shareToken }

// OpensWith reports whether token is this page's share token. A page that isn't shared
// opens with nothing. Because the token travels with the page, in the one read that found
// it, a caller that checks this has checked the very page it's about to show.
func (p Page) OpensWith(token string) bool {
	return p.shareToken != "" && subtle.ConstantTimeCompare([]byte(p.shareToken), []byte(token)) == 1
}

// ErrShareChanged means a page's sharing changed after the screen that asked for a change
// looked at it: another tab replaced its link, stopped it, or made the choice it shows.
var ErrShareChanged = errors.New("the page's sharing changed")

// Share turns sharing on for a page and returns the page as it left it. A page that isn't
// shared gets a link, and its visitors see what its owner did on it only if showState says
// so. A page already shared keeps its link and its choice, and showState is ignored: a
// "Create link" pressed on a screen left open changes nothing. With renew, a shared page
// gets a new link and keeps its choice, and its old link stops working at once; a page that
// isn't shared is ErrNotShared then, so a "new link" pressed on a screen left open can't
// turn sharing back on after it was stopped.
func (s *Store) Share(ctx context.Context, pageID string, renew, showState bool) (Page, error) {
	var p Page
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var current sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT share_token FROM pages WHERE id = ?`, pageID).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		switch {
		case renew && !current.Valid:
			return ErrNotShared
		case current.Valid && !renew:
			// Shared already: nothing changes.
		case renew:
			token, err := randomToken()
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE pages SET share_token = ?, share_rev = share_rev + 1
				WHERE id = ?`, token, pageID); err != nil {
				return err
			}
		default:
			token, err := randomToken()
			if err != nil {
				return err
			}
			// Stopping sharing cleared the choice, so showing the state is a change visitors
			// are told of.
			if _, err := tx.ExecContext(ctx, `UPDATE pages SET share_token = ?, share_state = ?,
				share_state_legacy = 0, share_rev = share_rev + 1, visitor_state_rev = visitor_state_rev + ?
				WHERE id = ?`, token, showState, showState, pageID); err != nil {
				return err
			}
		}
		p, err = scanPage(tx.QueryRowContext(ctx, `SELECT `+pageCols+` FROM pages WHERE id = ?`, pageID))
		return err
	})
	if err != nil {
		return Page{}, err
	}
	return p, nil
}

// ShowState sets whether a shared page's visitors see what its owner did on it, and returns
// the page as it left it. rev is the ShareRev the owner's screen showed: if the page's
// sharing changed since, it's ErrShareChanged and nothing changes, so a dialog left open
// never undoes a choice made in another tab or acts on a link that was replaced. A page
// that isn't shared is ErrNotShared. Visitors are told of a change, and see the state, or
// stop seeing it, at once.
func (s *Store) ShowState(ctx context.Context, pageID string, show bool, rev int64) (Page, error) {
	var p Page
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var shared bool
		var current int64
		err := tx.QueryRowContext(ctx, `SELECT share_token IS NOT NULL, share_rev FROM pages WHERE id = ?`, pageID).
			Scan(&shared, &current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !shared {
			return ErrNotShared
		}
		if current != rev {
			return ErrShareChanged
		}
		// The right side of SET reads each column as it was, so visitors' revision moves
		// only if the choice did.
		if _, err := tx.ExecContext(ctx, `UPDATE pages SET share_state = ?, share_state_legacy = 0,
			share_rev = share_rev + 1, visitor_state_rev = visitor_state_rev + (share_state <> ?)
			WHERE id = ?`, show, show, pageID); err != nil {
			return err
		}
		p, err = scanPage(tx.QueryRowContext(ctx, `SELECT `+pageCols+` FROM pages WHERE id = ?`, pageID))
		return err
	})
	if err != nil {
		return Page{}, err
	}
	return p, nil
}

// Unshare turns sharing off and returns the page as it left it: the page's link stops
// working at once, and its choice goes with it, so sharing it again starts with the owner's
// state hidden.
func (s *Store) Unshare(ctx context.Context, pageID string) (Page, error) {
	var p Page
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE pages SET share_token = NULL, share_state = 0,
			share_state_legacy = 0, share_rev = share_rev + 1, visitor_state_rev = visitor_state_rev + share_state
			WHERE id = ?`, pageID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		p, err = scanPage(tx.QueryRowContext(ctx, `SELECT `+pageCols+` FROM pages WHERE id = ?`, pageID))
		return err
	})
	if err != nil {
		return Page{}, err
	}
	return p, nil
}
