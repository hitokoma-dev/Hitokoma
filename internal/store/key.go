package store

import (
	"context"
	"database/sql"
	"strings"
)

// KeyPrefix starts every agent key, so secret scanners can recognize leaked keys.
const KeyPrefix = "hk_"

// The hub has one key, which every agent and assistant presents.
const keyName = "default"

func newKey() (string, error) {
	t, err := randomToken()
	return KeyPrefix + t, err
}

// EnsureKey makes the hub's key if it has none, and returns it only then: a key is shown
// once. Two hubs starting on one new database both call this; the second finds the first's
// key in place and gets "".
func (s *Store) EnsureKey(ctx context.Context) (string, error) {
	key, err := newKey()
	if err != nil {
		return "", err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO keys (name, key_hash, created_at) VALUES (?, ?, ?)
		ON CONFLICT (name) DO NOTHING`, keyName, hashKey(key), now())
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", nil
	}
	return key, nil
}

// ReplaceKey gives the hub a new key and returns it. The old key stops working on the next
// request, because every request looks its key up afresh.
func (s *Store) ReplaceKey(ctx context.Context) (string, error) {
	return s.ReplaceKeyAnd(ctx, func(string) error { return nil })
}

// ReplaceKeyAnd is ReplaceKey for a caller that keeps the key somewhere too. keep is given
// the new key while the database is still held, before the change is committed: if it
// fails the old key stays, and two replacements at once keep theirs in the order the
// database takes them, so what's kept is always the key the hub ends up with.
func (s *Store) ReplaceKeyAnd(ctx context.Context, keep func(key string) error) (string, error) {
	key, err := newKey()
	if err != nil {
		return "", err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO keys (name, key_hash, created_at) VALUES (?, ?, ?)
			ON CONFLICT (name) DO UPDATE SET key_hash = excluded.key_hash, created_at = excluded.created_at`,
			keyName, hashKey(key), now()); err != nil {
			return err
		}
		return keep(key)
	})
	if err != nil {
		return "", err
	}
	return key, nil
}

// KeyValid reports whether key is the hub's key.
func (s *Store) KeyValid(ctx context.Context, key string) (bool, error) {
	if !strings.HasPrefix(key, KeyPrefix) {
		return false, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM keys WHERE key_hash = ?`, hashKey(key)).Scan(&n)
	return n > 0, err
}
