// Package store keeps Hitokoma's state in a SQLite database in the data directory.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNotFound is returned when a row doesn't exist.
var ErrNotFound = errors.New("not found")

// ErrConflict means the page changed under the caller: another edit landed first.
var ErrConflict = errors.New("conflict")

// ErrNoDatabase means a command other than the hub found no database in the data
// directory. Only the hub makes one, so a command run in the wrong place says so instead
// of quietly starting an empty hub's database.
var ErrNoDatabase = errors.New("there is no Hitokoma database here")

// ErrOlderDatabase means a command other than the hub found a database an older Hitokoma
// made. Only starting the hub upgrades it, so a command can't change the database under
// an older hub that's still running.
var ErrOlderDatabase = errors.New("this database is from an older version of Hitokoma: " +
	"start the hub once (hitokoma) to upgrade it, then run this again")

// ErrNewerDatabase means the database is from a newer Hitokoma than this one, for example
// after going back to an older binary.
var ErrNewerDatabase = errors.New("this database is from a newer version of Hitokoma: " +
	"run that version, or restore a backup made before the upgrade")

// File is the database's name inside the data directory.
const File = "hitokoma.db"

// Store wraps the database.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the database in dataDir and brings it up to date. The
// hub uses it when it starts.
func Open(ctx context.Context, dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create the data directory: %w", err)
	}
	return openDB(ctx, dataDir, true)
}

// OpenForCommand opens the database for a command run beside the hub, such as login. It
// never makes a database (ErrNoDatabase) and never upgrades one (ErrOlderDatabase): both
// are the hub's to do.
func OpenForCommand(ctx context.Context, dataDir string) (*Store, error) {
	if _, err := os.Stat(filepath.Join(dataDir, File)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoDatabase
		}
		return nil, err
	}
	return openDB(ctx, dataDir, false)
}

// dsn is how the hub, or a command run beside it, opens the database.
func dsn(dataDir string, hub bool) string {
	// A command opens the file only if it's there (mode=rw): were the file to vanish
	// after a check that it is, SQLite would otherwise make a new one.
	// It also sets no journal mode: the hub's database already has it, and asking for it
	// writes a header to a file that isn't one.
	mode, journal := "rwc", "&_pragma=journal_mode(WAL)"
	if !hub {
		mode, journal = "rw", ""
	}
	// Transactions take the write lock when they start (_txlock=immediate). A transaction
	// that reads first and writes later can't wait for the lock: if the hub and a command
	// write at once, SQLite fails it at once with "database is locked". Started this way,
	// it waits its turn, up to busy_timeout.
	return "file:" + filepath.Join(dataDir, File) +
		"?mode=" + mode + journal + "&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"
}

func openDB(ctx context.Context, dataDir string, hub bool) (*Store, error) {
	db, err := sql.Open("sqlite", dsn(dataDir, hub))
	if err != nil {
		return nil, err
	}
	// One connection: SQLite serializes writes anyway, and this rules out SQLITE_BUSY
	// between our own connections. A command and the hub still share the file safely.
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(ctx, hub); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// migrate applies migrations/*.sql in name order, each once, each in a transaction. Only
// the hub applies them; a command finds every one applied or refuses.
func (s *Store) migrate(ctx context.Context, hub bool) error {
	if hub {
		if _, err := s.db.ExecContext(ctx,
			`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
			return fmt.Errorf("create schema_migrations: %w", err)
		}
	} else {
		// A command changes nothing about the schema, not even to look: a file the hub
		// never set up isn't its database.
		var n int
		err := s.db.QueryRowContext(ctx,
			`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&n)
		if err != nil || n == 0 {
			return ErrNoDatabase
		}
	}
	entries, err := fs.ReadDir(migrations, "migrations") // sorted by name
	if err != nil {
		return err
	}
	applied := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM schema_migrations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		applied[name] = true
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	known := map[string]bool{}
	pending := 0
	for _, e := range entries {
		known[e.Name()] = true
		if !applied[e.Name()] {
			pending++
		}
	}
	for name := range applied {
		if !known[name] {
			return ErrNewerDatabase
		}
	}
	if pending > 0 && !hub {
		return ErrOlderDatabase
	}
	for _, e := range entries {
		if applied[e.Name()] {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + e.Name())
		if err != nil {
			return err
		}
		if err := s.inTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, string(body)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`,
				e.Name(), now())
			return err
		}); err != nil {
			return fmt.Errorf("migration %s: %w", e.Name(), err)
		}
	}
	return nil
}

func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Setting returns something the hub remembers about itself, or "" when it was never set.
func (s *Store) Setting(ctx context.Context, name string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE name = ?`, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetSetting records it.
func (s *Store) SetSetting(ctx context.Context, name, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (name, value) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET value = excluded.value`, name, value)
	return err
}

// SettingPublicURL is the address people open the hub at, recorded each time it starts.
const SettingPublicURL = "public_url"

// LastPublicURL is the address the hub in dataDir last started with, read without opening
// the store: it answers for a database this program's hub hasn't upgraded yet, as after an
// update. No database is ErrNoDatabase.
func LastPublicURL(ctx context.Context, dataDir string) (string, error) {
	if _, err := os.Stat(filepath.Join(dataDir, File)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrNoDatabase
		}
		return "", err
	}
	db, err := sql.Open("sqlite", dsn(dataDir, false))
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()
	return (&Store{db: db}).Setting(ctx, SettingPublicURL)
}

type scanner interface{ Scan(dest ...any) error }

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// randomID returns prefix + 16 random URL-safe characters.
func randomID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// randomToken returns 32 random bytes, URL-safe: the strength of every secret the hub
// hands out.
func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashKey(key string) []byte {
	sum := sha256.Sum256([]byte(key))
	return sum[:]
}
