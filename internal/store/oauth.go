package store

// Assistants that run in the cloud connect to /mcp by OAuth: the owner allows an app on the
// hub, and the app trades the code it was given for tokens. The app's registration isn't
// kept here (the hub signs it into the client id), only what the owner allowed: a grant,
// and its codes and tokens, hashed.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// Prefixes of what the hub hands an app, so a leaked one is recognizable, and so /mcp can
// tell an access token from the hub's key.
const (
	OAuthCodePrefix    = "hkc_"
	OAuthAccessPrefix  = "hko_"
	OAuthRefreshPrefix = "hkr_"
)

// ErrInvalidGrant is a code or refresh token that is unknown, expired, used, or doesn't
// match what it was issued for. OAuth asks for one answer to all of these.
var ErrInvalidGrant = errors.New("invalid grant")

// settingOAuthSecret signs the client ids and Allow requests the hub hands out.
const settingOAuthSecret = "oauth_secret"

// OAuthSecret returns the hub's signing secret, made the first time it's asked for.
func (s *Store) OAuthSecret(ctx context.Context) ([]byte, error) {
	made, err := randomToken()
	if err != nil {
		return nil, err
	}
	// Two first requests at once both insert; the database keeps the first.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO settings (name, value) VALUES (?, ?)
		ON CONFLICT (name) DO NOTHING`, settingOAuthSecret, made); err != nil {
		return nil, err
	}
	v, err := s.Setting(ctx, settingOAuthSecret)
	if err != nil {
		return nil, err
	}
	return base64.RawURLEncoding.DecodeString(v)
}

// OAuthGrant is one app the owner allowed.
type OAuthGrant struct {
	ID           string
	ClientID     string
	ClientName   string
	RedirectHost string
	Resource     string
	CreatedAt    time.Time
	RefreshedAt  time.Time // zero until the app first renews its access
}

// OAuthTokens is what an app gets for a code or a refresh token.
type OAuthTokens struct {
	Access, Refresh string
	AccessExpires   time.Time
}

// Grant records that the owner allowed an app, and returns a code for it: the app trades
// the code, once and within ttl, for tokens. challenge is the app's PKCE S256 challenge,
// and redirectURI the address the code is sent to; both are checked at the trade.
//
// session is the cookie of the owner who pressed Allow. It must still be live, checked in
// the same transaction, so an Allow under way when the owner signs out everywhere makes
// nothing: that is ErrNotFound.
func (s *Store) Grant(ctx context.Context, session string, g OAuthGrant, challenge, redirectURI string,
	ttl time.Duration,
) (string, error) {
	code, err := randomToken()
	if err != nil {
		return "", err
	}
	code = OAuthCodePrefix + code
	at := time.Now().UTC()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var live int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE id_hash = ? AND expires_at > ?`,
			hashKey(session), at.Format(time.RFC3339)).Scan(&live); err != nil {
			return err
		}
		if live == 0 {
			return ErrNotFound
		}
		if err := sweepOAuth(ctx, tx, at); err != nil {
			return err
		}
		id := randomID("g_")
		if _, err := tx.ExecContext(ctx, `INSERT INTO oauth_grants
			(id, client_id, client_name, redirect_host, resource, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			id, g.ClientID, g.ClientName, g.RedirectHost, g.Resource, at.Format(time.RFC3339)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO oauth_tokens (hash, grant_id, kind, challenge, redirect_uri, expires_at)
			VALUES (?, ?, 'code', ?, ?, ?)`, hashKey(code), id, challenge, redirectURI, at.Add(ttl).Format(time.RFC3339))
		return err
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// sweepOAuth deletes codes and tokens past their expiry, here rather than on every request.
// A used refresh token's expiry moves to a full refresh lifetime after its use, so a copy
// presented later, even after the original would have expired, still ends the grant.
func sweepOAuth(ctx context.Context, tx *sql.Tx, at time.Time) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE expires_at <= ?`, at.Format(time.RFC3339))
	return err
}

// ExchangeCode trades a code for tokens. Everything is checked before the code is used up,
// so a wrong guess doesn't spend it: that it is a live code for this client, sent to this
// redirect URI ("" when the app didn't repeat it: PKCE still binds the code to it), for
// this resource ("" means the one the grant was for), and that verifier hashes to its
// challenge. A code used again, with everything else right, ends its grant: its first use
// may have been a thief's. A copy of a used code without the verifier ends nothing.
func (s *Store) ExchangeCode(ctx context.Context, code, clientID, redirectURI, verifier, resource string,
	accessTTL, refreshTTL time.Duration,
) (OAuthTokens, error) {
	var out OAuthTokens
	replayed := false
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var grantID, gClient, gResource, challenge, sentTo, expires string
		var used sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT t.grant_id, g.client_id, g.resource, t.challenge, t.redirect_uri,
			t.expires_at, t.used_at FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id
			WHERE t.hash = ? AND t.kind = 'code'`, hashKey(code)).
			Scan(&grantID, &gClient, &gResource, &challenge, &sentTo, &expires, &used)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidGrant
		}
		if err != nil {
			return err
		}
		if gClient != clientID || (redirectURI != "" && sentTo != redirectURI) ||
			(resource != "" && resource != gResource) || !pkceMatches(verifier, challenge) {
			return ErrInvalidGrant
		}
		if used.Valid {
			// Ended in this transaction, which commits: the error comes after.
			replayed = true
			_, err := tx.ExecContext(ctx, `DELETE FROM oauth_grants WHERE id = ?`, grantID)
			return err
		}
		at := time.Now().UTC()
		if !parseTime(expires).After(at) {
			return ErrInvalidGrant
		}
		if _, err := tx.ExecContext(ctx, `UPDATE oauth_tokens SET used_at = ? WHERE hash = ?`,
			at.Format(time.RFC3339), hashKey(code)); err != nil {
			return err
		}
		out, err = issueTokens(ctx, tx, grantID, at, accessTTL, refreshTTL)
		return err
	})
	if err == nil && replayed {
		return OAuthTokens{}, ErrInvalidGrant
	}
	return out, err
}

// ExchangeRefresh trades a refresh token for new tokens, using it up: each refresh token
// works once. One that was already used ends its grant, as a copy of it got out.
func (s *Store) ExchangeRefresh(ctx context.Context, refresh, clientID, resource string,
	accessTTL, refreshTTL time.Duration,
) (OAuthTokens, error) {
	var out OAuthTokens
	replayed := false
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var grantID, gClient, gResource, expires string
		var used sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT t.grant_id, g.client_id, g.resource, t.expires_at, t.used_at
			FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id
			WHERE t.hash = ? AND t.kind = 'refresh'`, hashKey(refresh)).
			Scan(&grantID, &gClient, &gResource, &expires, &used)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidGrant
		}
		if err != nil {
			return err
		}
		if used.Valid {
			// Ended in this transaction, which commits: the error comes after.
			replayed = true
			_, err := tx.ExecContext(ctx, `DELETE FROM oauth_grants WHERE id = ?`, grantID)
			return err
		}
		at := time.Now().UTC()
		if !parseTime(expires).After(at) || gClient != clientID || (resource != "" && resource != gResource) {
			return ErrInvalidGrant
		}
		ts := at.Format(time.RFC3339)
		// Kept a refresh lifetime past its use (sweepOAuth), to catch a copy.
		if _, err := tx.ExecContext(ctx, `UPDATE oauth_tokens SET used_at = ?, expires_at = ? WHERE hash = ?`,
			ts, at.Add(refreshTTL).Format(time.RFC3339), hashKey(refresh)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE oauth_grants SET refreshed_at = ? WHERE id = ?`, ts, grantID); err != nil {
			return err
		}
		out, err = issueTokens(ctx, tx, grantID, at, accessTTL, refreshTTL)
		return err
	})
	if err == nil && replayed {
		return OAuthTokens{}, ErrInvalidGrant
	}
	return out, err
}

func issueTokens(ctx context.Context, tx *sql.Tx, grantID string, at time.Time, accessTTL, refreshTTL time.Duration) (OAuthTokens, error) {
	access, err := randomToken()
	if err != nil {
		return OAuthTokens{}, err
	}
	refresh, err := randomToken()
	if err != nil {
		return OAuthTokens{}, err
	}
	out := OAuthTokens{
		Access: OAuthAccessPrefix + access, Refresh: OAuthRefreshPrefix + refresh,
		AccessExpires: at.Add(accessTTL),
	}
	for _, t := range []struct {
		token, kind string
		expires     time.Time
	}{{out.Access, "access", out.AccessExpires}, {out.Refresh, "refresh", at.Add(refreshTTL)}} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO oauth_tokens (hash, grant_id, kind, expires_at) VALUES (?, ?, ?, ?)`,
			hashKey(t.token), grantID, t.kind, t.expires.Format(time.RFC3339)); err != nil {
			return OAuthTokens{}, err
		}
	}
	return out, nil
}

const verifierChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~"

// pkceMatches reports whether verifier hashes to challenge, as PKCE's S256 method has it:
// base64url(SHA-256(verifier)), without padding. A verifier is 43 to 128 of the characters
// RFC 7636 allows, so a short one can't be guessed.
func pkceMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 || challenge == "" ||
		strings.ContainsFunc(verifier, func(c rune) bool { return !strings.ContainsRune(verifierChars, c) }) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

// AccessLive returns the grant a live access token belongs to, and when the token expires,
// if it was issued for resource. It writes nothing: /mcp asks on every request.
func (s *Store) AccessLive(ctx context.Context, token, resource string) (grantID string, expires time.Time, err error) {
	var exp string
	err = s.db.QueryRowContext(ctx, `SELECT t.grant_id, t.expires_at FROM oauth_tokens t
		JOIN oauth_grants g ON g.id = t.grant_id
		WHERE t.hash = ? AND t.kind = 'access' AND t.expires_at > ? AND g.resource = ?`,
		hashKey(token), now(), resource).Scan(&grantID, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, err
	}
	return grantID, parseTime(exp), nil
}

// Grants lists the apps the owner has allowed, newest first.
func (s *Store) Grants(ctx context.Context) ([]OAuthGrant, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, client_id, client_name, redirect_host, resource, created_at,
		refreshed_at FROM oauth_grants ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []OAuthGrant
	for rows.Next() {
		var g OAuthGrant
		var created string
		var refreshed sql.NullString
		if err := rows.Scan(&g.ID, &g.ClientID, &g.ClientName, &g.RedirectHost, &g.Resource, &created, &refreshed); err != nil {
			return nil, err
		}
		g.CreatedAt = parseTime(created)
		if refreshed.Valid {
			g.RefreshedAt = parseTime(refreshed.String)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// RevokeGrant ends one app's access: its tokens stop working on their next use. An unknown
// grant is ErrNotFound.
func (s *Store) RevokeGrant(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM oauth_grants WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
