package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// NewSignInLink records a sign-in link and returns its token, shown once. The link works
// once, until ttl has passed.
func (s *Store) NewSignInLink(ctx context.Context, ttl time.Duration) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	at := time.Now().UTC()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		// Links nobody opened are swept here rather than on every request.
		if _, err := tx.ExecContext(ctx, `DELETE FROM sign_in_links WHERE expires_at <= ?`,
			at.Format(time.RFC3339)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sign_in_links (token_hash, expires_at) VALUES (?, ?)`,
			hashKey(token), at.Add(ttl).Format(time.RFC3339))
		return err
	})
	return token, err
}

// SignIn uses up a sign-in link and starts a session, returning the session's token: the
// cookie value, shown once. An unknown, used or expired link is ErrNotFound. The link is
// deleted and the session made in one transaction, so a link can never start two.
func (s *Store) SignIn(ctx context.Context, linkToken string, ttl time.Duration) (string, error) {
	if linkToken == "" {
		return "", ErrNotFound
	}
	session, err := randomToken()
	if err != nil {
		return "", err
	}
	at := time.Now().UTC()
	ts := at.Format(time.RFC3339)
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var taken int
		err := tx.QueryRowContext(ctx, `DELETE FROM sign_in_links WHERE token_hash = ? AND expires_at > ? RETURNING 1`,
			hashKey(linkToken), ts).Scan(&taken)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// Expired sessions are swept here rather than on every request.
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, ts); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO sessions (id_hash, created_at, expires_at) VALUES (?, ?, ?)`,
			hashKey(session), ts, at.Add(ttl).Format(time.RFC3339))
		return err
	})
	if err != nil {
		return "", err
	}
	return session, nil
}

// SessionLive reports whether a cookie value is a live session. It writes nothing.
func (s *Store) SessionLive(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE id_hash = ? AND expires_at > ?`,
		hashKey(token), now()).Scan(&n)
	return n > 0, err
}

// SignedIn reports whether the owner is signed in anywhere.
func (s *Store) SignedIn(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE expires_at > ?`, now()).Scan(&n)
	return n > 0, err
}

// SignOut ends one session.
func (s *Store) SignOut(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, hashKey(token))
	return err
}

// SignOutEverywhere ends every session, voids every unused sign-in link and disconnects
// every app the owner allowed (their codes and tokens go with them), for a lost laptop.
// It returns how many sessions it ended.
func (s *Store) SignOutEverywhere(ctx context.Context) (int, error) {
	var n int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sign_in_links`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_grants`); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM sessions`)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return nil
	})
	return int(n), err
}
