package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// A page has one conversation: what its owner sends to the agent that made it, and the
// agent's reply to each. The owner sends typed text, or a button's answer (an action and
// perhaps the item it's about). An agent collects what has no answer yet, holds each
// message for a while so that two collectors don't answer the same one, and replies once.

// ErrKeyReplaced means the credential a caller waited with stopped working meanwhile: the
// hub's key changed, or an app's access token expired or was revoked.
var ErrKeyReplaced = errors.New("the hub's key was replaced, or an app's access ended")

// ErrAnswered means a message already has its reply, and it isn't the one being sent.
var ErrAnswered = errors.New("the message was already answered")

// Message is one line of a page's conversation.
type Message struct {
	ID        int64
	PageID    string
	FromAgent bool
	Text      string
	// Action and Item are a button's answer; both are empty on typed text and on replies.
	Action string
	Item   string
	// ReplyTo is the owner's message an agent's reply answers; 0 on the owner's own.
	ReplyTo int64
	At      time.Time
}

const msgCols = `id, page_id, role = 'agent', body, coalesce(action, ''), coalesce(item, ''),
	coalesce(reply_to, 0), created_at`

func scanMessage(row scanner) (Message, error) {
	var m Message
	var at string
	err := row.Scan(&m.ID, &m.PageID, &m.FromAgent, &m.Text, &m.Action, &m.Item, &m.ReplyTo, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	m.At = parseTime(at)
	return m, err
}

func scanMessages(rows *sql.Rows) ([]Message, error) {
	defer func() { _ = rows.Close() }()
	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// NewMessage is what a page's owner sends: Text, or a button's Action and Item. Key names
// this send, so that sending it again stores nothing new.
type NewMessage struct {
	Text   string
	Action string
	Item   string
	Key    string
}

// AddOwnerMessage stores a message from a page's owner.
//
// A key already used on the page returns the message it stored then, and nothing is
// checked: a retry succeeds whatever has changed since. Otherwise check sees the page's
// data as it stands (nil when it has none) and may refuse; it runs in the transaction that
// stores the message, so the data it approved is the data the page had.
func (s *Store) AddOwnerMessage(ctx context.Context, pageID string, n NewMessage, check func(data json.RawMessage) error) (m Message, repeat bool, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		m, err = scanMessage(tx.QueryRowContext(ctx, `SELECT `+msgCols+` FROM messages
			WHERE page_id = ? AND role = 'owner' AND client_key = ?`, pageID, n.Key))
		if err == nil {
			repeat = true
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		var data sql.NullString
		err = tx.QueryRowContext(ctx, `SELECT d.data FROM pages p LEFT JOIN page_data d ON d.page_id = p.id
			WHERE p.id = ?`, pageID).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var current json.RawMessage
		if data.Valid {
			current = json.RawMessage(data.String)
		}
		if err := check(current); err != nil {
			return err
		}
		body := n.Text
		if n.Action != "" {
			body = strings.TrimSpace(n.Action + " " + n.Item)
		}
		ts := now()
		res, err := tx.ExecContext(ctx, `INSERT INTO messages (page_id, role, body, action, item, created_at, client_key)
			VALUES (?, 'owner', ?, ?, ?, ?, ?)`, pageID, body, textOrNull(n.Action), textOrNull(n.Item), ts, textOrNull(n.Key))
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		m = Message{ID: id, PageID: pageID, Text: body, Action: n.Action, Item: n.Item, At: parseTime(ts)}
		return err
	})
	if err != nil {
		return Message{}, false, err
	}
	return m, repeat, nil
}

// Conversation returns a page's messages after the one with id after, oldest first: the
// latest limit of them, so a page left closed for a long time doesn't fetch everything.
func (s *Store) Conversation(ctx context.Context, pageID string, after int64, limit int) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT * FROM (SELECT `+msgCols+` FROM messages
		WHERE page_id = ? AND id > ? ORDER BY id DESC LIMIT ?) ORDER BY id`, pageID, after, limit)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

// Unanswered says how the owner's messages stand: how many have no reply yet, and whether
// an agent holds a typed one now. A button's answer held by the code that handles it isn't
// someone writing an answer.
func (s *Store) Unanswered(ctx context.Context, pageID string) (waiting int, held bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(max(action IS NULL AND claimed_until > ?), 0)
		FROM messages WHERE page_id = ? AND role = 'owner' AND answered_at IS NULL`, now(), pageID).Scan(&waiting, &held)
	return waiting, held, err
}

// Mark is when one of the owner's typed messages was sent, and nothing of what it says:
// what an agent is told to wake it, before it collects the message itself.
type Mark struct {
	ID int64
	At time.Time
}

// TypedAfter returns the owner's typed messages with ids after after and up to upTo, sent
// at from or later, oldest first, limit at most. A zero from leaves none out.
func (s *Store) TypedAfter(ctx context.Context, pageID string, after, upTo int64, from time.Time, limit int) ([]Mark, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, created_at FROM messages
		WHERE page_id = ? AND id > ? AND id <= ? AND role = 'owner' AND action IS NULL AND created_at >= ?
		ORDER BY id LIMIT ?`, pageID, after, upTo, formatTime(from), limit)
	if err != nil {
		return nil, err
	}
	return scanMarks(rows)
}

// HoldRanOut finds the last of the owner's typed messages that are still unanswered and
// whose collector's hold ran out after since and by until: a message handed out to a
// collector that never replied, waiting again. At is when the hold ran out. The last, so
// that a client restarting from an older cursor is told of a hold it hasn't seen run out.
// ok is false when there is none.
func (s *Store) HoldRanOut(ctx context.Context, pageID string, since, until time.Time) (m Mark, ok bool, err error) {
	var at string
	err = s.db.QueryRowContext(ctx, `SELECT id, claimed_until FROM messages
		WHERE page_id = ? AND role = 'owner' AND action IS NULL AND answered_at IS NULL
			AND claimed_until > ? AND claimed_until <= ?
		ORDER BY claimed_until DESC, id DESC LIMIT 1`, pageID, formatTime(since), formatTime(until)).Scan(&m.ID, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Mark{}, false, nil
	}
	if err != nil {
		return Mark{}, false, err
	}
	m.At = parseTime(at)
	return m, true, nil
}

// TypedBefore says whether any of the owner's typed messages with ids after after and up to
// upTo was sent before before.
func (s *Store) TypedBefore(ctx context.Context, pageID string, after, upTo int64, before time.Time) (bool, error) {
	var some bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM messages
		WHERE page_id = ? AND id > ? AND id <= ? AND role = 'owner' AND action IS NULL AND created_at < ?)`,
		pageID, after, upTo, formatTime(before)).Scan(&some)
	return some, err
}

// LastMessageID is the id of a page's newest message, either side's; 0 when it has none.
func (s *Store) LastMessageID(ctx context.Context, pageID string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM messages WHERE page_id = ?`, pageID).Scan(&id)
	return id, err
}

func scanMarks(rows *sql.Rows) ([]Mark, error) {
	defer func() { _ = rows.Close() }()
	var out []Mark
	for rows.Next() {
		var m Mark
		var at string
		if err := rows.Scan(&m.ID, &at); err != nil {
			return nil, err
		}
		m.At = parseTime(at)
		out = append(out, m)
	}
	return out, rows.Err()
}

// Claim hands out a page's oldest messages that have no reply and that nobody holds: the
// typed ones when action is empty, else that button's answers. Each is then held for hold,
// so another collector doesn't get it too; a message whose holder never replies is handed
// out again after that. A message that's held doesn't keep back the ones after it.
//
// key is the credential the caller presented, the hub's key or an app's access token,
// checked here, in the transaction that hands the messages out: a caller that waited while
// the key was replaced, or its app's access expired or was revoked, gets ErrKeyReplaced
// and holds nothing. The first typed collect marks the page as one an agent
// answers.
func (s *Store) Claim(ctx context.Context, key, pageID, action string, limit int, hold time.Duration) ([]Message, error) {
	var out []Message
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var known, exists int
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM keys WHERE key_hash = ?)
				+ (SELECT count(*) FROM oauth_tokens WHERE hash = ? AND kind = 'access' AND expires_at > ?),
			(SELECT count(*) FROM pages WHERE id = ?)`, hashKey(key), hashKey(key), now(), pageID).Scan(&known, &exists); err != nil {
			return err
		}
		if known == 0 {
			return ErrKeyReplaced
		}
		if exists == 0 {
			return ErrNotFound
		}
		ts := time.Now().UTC()
		rows, err := tx.QueryContext(ctx, `SELECT `+msgCols+` FROM messages
			WHERE page_id = ? AND role = 'owner' AND answered_at IS NULL
				AND ((? = '' AND action IS NULL) OR action = ?)
				AND (claimed_until IS NULL OR claimed_until <= ?)
			ORDER BY id LIMIT ?`, pageID, action, action, formatTime(ts), limit)
		if err != nil {
			return err
		}
		if out, err = scanMessages(rows); err != nil {
			return err
		}
		until := formatTime(ts.Add(hold))
		for _, m := range out {
			if _, err := tx.ExecContext(ctx, `UPDATE messages SET claimed_until = ? WHERE id = ?`, until, m.ID); err != nil {
				return err
			}
		}
		if action == "" {
			_, err = tx.ExecContext(ctx, `UPDATE pages SET collected_at = ? WHERE id = ? AND collected_at IS NULL`,
				formatTime(ts), pageID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// History returns the n messages of a page's conversation before the one with id before,
// oldest first.
func (s *Store) History(ctx context.Context, pageID string, before int64, n int) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT * FROM (SELECT `+msgCols+` FROM messages
		WHERE page_id = ? AND id < ? ORDER BY id DESC LIMIT ?) ORDER BY id`, pageID, before, n)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

// Reply stores an agent's reply to one of the owner's messages and marks that message
// answered, at once. A message takes one reply: the first to arrive.
//
// Sending a reply again, after an answer that got lost on the way, returns the reply
// stored the first time (repeat) and stores nothing. It's the same reply when it carries
// the same key, or, for a caller with no key, such as a model's tool call, the same text.
// A message answered by another reply is ErrAnswered. An id that isn't one of the owner's
// messages is ErrNotFound.
func (s *Store) Reply(ctx context.Context, messageID int64, text, key string) (reply Message, repeat bool, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var pageID string
		var answered bool
		err := tx.QueryRowContext(ctx, `SELECT page_id, answered_at IS NOT NULL FROM messages
			WHERE id = ? AND role = 'owner'`, messageID).Scan(&pageID, &answered)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if answered {
			var stored string
			row := tx.QueryRowContext(ctx, `SELECT `+msgCols+`, coalesce(reply_key, '') FROM messages
				WHERE reply_to = ? AND role = 'agent'`, messageID)
			var at string
			if err := row.Scan(&reply.ID, &reply.PageID, &reply.FromAgent, &reply.Text, &reply.Action, &reply.Item,
				&reply.ReplyTo, &at, &stored); err != nil {
				return err
			}
			reply.At = parseTime(at)
			if (key == "" || key != stored) && text != reply.Text {
				return ErrAnswered
			}
			repeat = true
			return nil
		}
		ts := now()
		res, err := tx.ExecContext(ctx, `INSERT INTO messages (page_id, role, body, reply_to, reply_key, created_at)
			VALUES (?, 'agent', ?, ?, ?, ?)`, pageID, text, messageID, textOrNull(key), ts)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		reply = Message{ID: id, PageID: pageID, FromAgent: true, Text: text, ReplyTo: messageID, At: parseTime(ts)}
		_, err = tx.ExecContext(ctx, `UPDATE messages SET answered_at = ?, claimed_until = NULL WHERE id = ?`, ts, messageID)
		return err
	})
	if err != nil {
		return Message{}, false, err
	}
	return reply, repeat, nil
}
