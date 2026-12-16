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

// Share turns sharing on for a page and returns its token; a page already shared keeps
// the one it has. With renew, a shared page gets a new token and its old link stops
// working at once; a page that isn't shared is ErrNotShared then, so a "new link" pressed
// on a screen left open can't turn sharing back on after it was stopped.
func (s *Store) Share(ctx context.Context, pageID string, renew bool) (string, error) {
	var token string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var current sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT share_token FROM pages WHERE id = ?`, pageID).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if renew && !current.Valid {
			return ErrNotShared
		}
		if current.Valid && !renew {
			token = current.String
			return nil
		}
		if token, err = randomToken(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE pages SET share_token = ? WHERE id = ?`, token, pageID)
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// Unshare turns sharing off: the page's link stops working at once.
func (s *Store) Unshare(ctx context.Context, pageID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE pages SET share_token = NULL WHERE id = ?`, pageID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
