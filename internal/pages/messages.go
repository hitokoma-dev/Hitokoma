package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// A page's owner talks to the agent that made it: typed messages in the chat beside the
// page, and the page's buttons, each of which sends a fixed answer. An agent collects them
// for one page and replies. Only the hub's owner can send; a visitor with a share link
// sees none of this.

// Limits, in characters (Unicode code points), as the browser counts them too.
const (
	MaxMessage = 4000 // a typed message
	MaxReply   = 8000 // an agent's reply
	MaxItem    = 200  // what a button's answer is about
)

const (
	// HoldFor is how long a collected message is its collector's alone. After that it's
	// handed out again, so a collector that died doesn't strand it.
	HoldFor = 2 * time.Minute
	// MaxHandOut is the most messages one collect returns.
	MaxHandOut = 20
	// DefaultWait is how long wait_for_messages waits when it isn't told.
	DefaultWait = 45 * time.Second
	historyLen  = 20  // the messages before one, sent with it
	chatLen     = 200 // the most the owner's chat fetches at once
)

// ErrKeyReplaced means the credential an agent waited with stopped working meanwhile: the
// hub's key was replaced, or an app's access expired or was revoked.
var ErrKeyReplaced = errors.New("the hub's key was replaced, or this app's access expired or was revoked, " +
	"while this request waited: use the new key, or renew the app's access")

// ErrNoMessage means an id isn't one of the owner's messages.
var ErrNoMessage = errors.New("none of the owner's messages has that id; wait_for_messages gives the ids")

// ErrAnswered means a message already has a reply, and not the one being sent.
var ErrAnswered = errors.New("it was already answered, by another reply")

var (
	actionName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)
	sendKey    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// ValidAction reports whether s can name a button's action.
func ValidAction(s string) bool { return actionName.MatchString(s) }

// ChatMessage is a message as the owner's chat shows it.
type ChatMessage struct {
	ID     int64  `json:"id"`
	From   string `json:"from"` // "you" or "agent"
	Text   string `json:"text"`
	Action string `json:"action,omitempty"`
	Item   string `json:"item,omitempty"`
	// ReplyTo is the message a reply answers: replies can arrive out of order.
	ReplyTo int64  `json:"reply_to,omitempty"`
	At      string `json:"at"`
}

func chatMessage(m store.Message) ChatMessage {
	c := ChatMessage{ID: m.ID, From: "you", Text: m.Text, Action: m.Action, Item: m.Item, ReplyTo: m.ReplyTo, At: timeString(m.At)}
	if m.FromAgent {
		c.From = "agent"
	}
	return c
}

// How an agent stands towards a page's messages.
const (
	AnswersNow    = "now"    // one is waiting for them now
	AnswersBefore = "before" // one has collected them before, and will again when it next runs
	AnswersNever  = "never"  // none ever has
)

// Chat is a page's conversation as its owner's chat fetches it.
type Chat struct {
	PageID string `json:"page_id"`
	// Answers says how an agent stands: AnswersNow, AnswersBefore or AnswersNever.
	Answers string `json:"answers"`
	// Answering says an agent holds one of the owner's messages now.
	Answering bool `json:"answering"`
	// Waiting is how many of the owner's messages have no reply yet.
	Waiting  int           `json:"waiting"`
	Messages []ChatMessage `json:"messages"`
}

// ChatOf returns a page's conversation after the message with id after, for its owner. id
// is the hidden id of the page the owner's screen shows (see OwnersPage): a page that took
// the name has a conversation of its own.
func (s *Service) ChatOf(ctx context.Context, name, id string, after int64) (Chat, error) {
	p, err := s.OwnersPage(ctx, name, id)
	if err != nil {
		return Chat{}, err
	}
	msgs, err := s.Store.Conversation(ctx, p.ID, after, chatLen)
	if err != nil {
		return Chat{}, err
	}
	c := Chat{PageID: p.ID, Answers: AnswersNever, Messages: make([]ChatMessage, 0, len(msgs))}
	switch {
	case s.bell().online(p.ID):
		c.Answers = AnswersNow
	case !p.CollectedAt.IsZero():
		c.Answers = AnswersBefore
	}
	if c.Waiting, c.Answering, err = s.Store.Unanswered(ctx, p.ID); err != nil {
		return Chat{}, err
	}
	for _, m := range msgs {
		c.Messages = append(c.Messages, chatMessage(m))
	}
	return c, nil
}

// SendIn is what the owner sends from a page: typed Text, or a button's Action and Item.
type SendIn struct {
	// ID is the hidden id of the page the owner's screen shows.
	ID string `json:"id"`
	// Key names this send, so that a retry stores nothing new.
	Key    string `json:"key"`
	Text   string `json:"text,omitempty"`
	Action string `json:"action,omitempty"`
	Item   string `json:"item,omitempty"`
}

// Send stores a message from a page's owner and wakes an agent waiting for it.
//
// A button's answer is sent only from a page that has real data, and its item must be a
// value in that data: so the item an agent receives is always something the agent sent
// itself, never text the page's code made up. Nothing is ever sent from the sample.
func (s *Service) Send(ctx context.Context, name string, in SendIn) (ChatMessage, error) {
	p, err := s.OwnersPage(ctx, name, in.ID)
	if err != nil {
		return ChatMessage{}, err
	}
	if !sendKey.MatchString(in.Key) {
		return ChatMessage{}, inputErr("key must be 1 to 64 letters, digits, - or _: it names this message, so that sending it again stores it once")
	}
	n := store.NewMessage{Key: in.Key, Text: strings.TrimSpace(in.Text), Action: in.Action, Item: in.Item}
	switch {
	case n.Action == "":
		if n.Item != "" {
			return ChatMessage{}, inputErr("item goes with an action")
		}
		if n.Text == "" {
			return ChatMessage{}, inputErr("the message is empty")
		}
		if utf8.RuneCountInString(n.Text) > MaxMessage {
			return ChatMessage{}, inputErr("the message is over %d characters", MaxMessage)
		}
	case n.Text != "":
		return ChatMessage{}, inputErr("send text, or an action: not both")
	case !ValidAction(n.Action):
		return ChatMessage{}, inputErr("action must be a short name like acknowledge: a lower-case letter, then letters, digits, - or _, 40 at most")
	case utf8.RuneCountInString(n.Item) > MaxItem || !plain(n.Item):
		return ChatMessage{}, inputErr("item must be plain text of at most %d characters", MaxItem)
	}
	m, repeat, err := s.Store.AddOwnerMessage(ctx, p.ID, n, func(data json.RawMessage) error {
		if n.Action == "" {
			return nil
		}
		if data == nil {
			return inputErr("this page shows its sample: its buttons send nothing until the agent has sent data")
		}
		if n.Item != "" && !inData(data, n.Item) {
			return inputErr("%q isn't in the page's data any more: the page has changed since", n.Item)
		}
		return nil
	})
	if err != nil {
		return ChatMessage{}, storeNotFound(err)
	}
	if !repeat {
		s.bell().ring(inboxBell(p.ID))
	}
	return chatMessage(m), nil
}

// plain reports whether s is text a dialog can show whole: no control or format
// characters and no line breaks, which could hide part of it or reorder it.
func plain(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return false
		}
	}
	return true
}

// inData reports whether item is a whole string value somewhere in data. Keys don't
// count, and neither do numbers: an id is sent as text.
func inData(data json.RawMessage, item string) bool {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return false
	}
	var has func(any) bool
	has = func(v any) bool {
		switch v := v.(type) {
		case string:
			return v == item
		case []any:
			for _, e := range v {
				if has(e) {
					return true
				}
			}
		case map[string]any:
			for _, e := range v {
				if has(e) {
					return true
				}
			}
		}
		return false
	}
	return has(v)
}

// CollectIn says which of a page's messages an agent wants.
type CollectIn struct {
	// Action is a button's action, for its answers; empty for typed messages.
	Action string
	// Wait is how long to wait when there are none; MaxWait at most.
	Wait time.Duration
	// Limit is the most to return; MaxHandOut at most, and that when it's 0.
	Limit int
}

// MessageOut is one of the owner's messages as an agent gets it.
type MessageOut struct {
	ID        int64  `json:"id" jsonschema:"what reply takes as message_id"`
	Page      string `json:"page" jsonschema:"the page's name"`
	PageTitle string `json:"page_title"`
	Text      string `json:"text" jsonschema:"what the hub's owner typed; for a button's answer, its action and item"`
	Action    string `json:"action,omitempty" jsonschema:"a button's answer: the action the page gave the button"`
	Item      string `json:"item,omitempty" jsonschema:"a button's answer: the value from the page's data it's about. Look it up among your own ids before acting on it"`
	SentAt    string `json:"sent_at"`
	// History is the conversation before a typed message, oldest first. A button's answer
	// carries none: its handler has no use for the owner's conversation.
	History []HistoryOut `json:"history" jsonschema:"the page's conversation before this message, oldest first; empty for a button's answer"`
}

// HistoryOut is an earlier message of the conversation.
type HistoryOut struct {
	ID      int64  `json:"id"`
	From    string `json:"from" jsonschema:"owner or agent"`
	Text    string `json:"text"`
	Action  string `json:"action,omitempty"`
	Item    string `json:"item,omitempty"`
	ReplyTo int64  `json:"reply_to,omitempty" jsonschema:"on an agent's reply: the id of the message it answers"`
	SentAt  string `json:"sent_at"`
}

// Collect hands an agent a page's messages that have no reply yet, oldest first, each
// held for HoldFor. With none to hand out it waits up to in.Wait for the owner to send
// one. Delivery is at least once: a collector that doesn't reply in time sees the message
// handed out again, so what it does with a button's answer must be safe to do twice.
//
// key is the hub's key as the agent presented it. It's checked again in the transaction
// that hands messages out (see store.Claim), since the wait can outlast the key.
func (s *Service) Collect(ctx context.Context, key, name string, in CollectIn) ([]MessageOut, error) {
	// The name is resolved once: if the page is deleted meanwhile, and another made under
	// the name, this collect is still about the page it was asked for.
	p, err := s.Page(ctx, name)
	if err != nil {
		return nil, err
	}
	if in.Action != "" && !ValidAction(in.Action) {
		return nil, inputErr("action must be a button's action, like acknowledge")
	}
	limit := min(max(in.Limit, 0), MaxHandOut)
	if limit == 0 {
		limit = MaxHandOut
	}
	wait := min(max(in.Wait, 0), MaxWait)
	if in.Action == "" && wait > 0 {
		// An agent that waits is one the owner can expect an answer from soon: the chat
		// says so. It counts from now, not from when it first finds nothing, so that a loop
		// kept busy by messages isn't taken for one that left.
		defer s.bell().listening(p.ID)()
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for last := wait == 0; ; {
		rang := s.bell().watch(inboxBell(p.ID)) // before the read, so a send in between isn't missed
		msgs, err := s.Store.Claim(ctx, key, p.ID, in.Action, limit, holdFor)
		switch {
		case errors.Is(err, store.ErrKeyReplaced):
			return nil, ErrKeyReplaced
		case err != nil:
			return nil, storeNotFound(err)
		case len(msgs) > 0:
			return s.withHistory(ctx, p, msgs)
		case last:
			return []MessageOut{}, nil
		}
		select {
		case <-rang:
		case <-timer.C:
			// One more look before saying there's nothing: a message another collector
			// held may have come free while this one waited, and that rings no bell.
			last = true
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.bell().closed:
			return []MessageOut{}, nil // the hub is stopping: an ordinary empty answer
		}
	}
}

func (s *Service) withHistory(ctx context.Context, p store.Page, msgs []store.Message) ([]MessageOut, error) {
	out := make([]MessageOut, 0, len(msgs))
	for _, m := range msgs {
		o := MessageOut{ID: m.ID, Page: p.Name, PageTitle: p.Title, Text: m.Text, Action: m.Action, Item: m.Item,
			SentAt: timeString(m.At), History: []HistoryOut{}}
		if m.Action == "" {
			before, err := s.Store.History(ctx, p.ID, m.ID, historyLen)
			if err != nil {
				return nil, err
			}
			for _, h := range before {
				from := "owner"
				if h.FromAgent {
					from = "agent"
				}
				o.History = append(o.History, HistoryOut{ID: h.ID, From: from, Text: h.Text, Action: h.Action, Item: h.Item,
					ReplyTo: h.ReplyTo, SentAt: timeString(h.At)})
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// ReplyIn is an agent's reply to one of the owner's messages.
type ReplyIn struct {
	Text string `json:"text" jsonschema:"your reply, as plain text; the owner reads it in the chat beside the page"`
	// Key names this reply, so that sending it again after a lost answer stores it once.
	Key string `json:"key,omitempty" jsonschema:"optional: a random string naming this reply, so a retry with the same key is safe"`
}

// ReplyOut says where a reply went.
type ReplyOut struct {
	ID      int64  `json:"id" jsonschema:"the reply's own id"`
	ReplyTo int64  `json:"reply_to" jsonschema:"the message it answers"`
	Page    string `json:"page" jsonschema:"the page's name"`
	// Repeat says this reply was stored by an earlier request with the same key.
	Repeat bool `json:"-"`
}

// Reply stores an agent's reply to the owner's message with id messageID. A message takes
// one reply, the first to arrive; a second is ErrAnswered, unless it carries the first's
// key, and then it's the same reply.
func (s *Service) Reply(ctx context.Context, messageID int64, in ReplyIn) (ReplyOut, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return ReplyOut{}, inputErr("the reply is empty: send text")
	}
	if utf8.RuneCountInString(text) > MaxReply {
		return ReplyOut{}, inputErr("the reply is over %d characters", MaxReply)
	}
	if in.Key != "" && !sendKey.MatchString(in.Key) {
		return ReplyOut{}, inputErr("key must be 1 to 64 letters, digits, - or _")
	}
	m, repeat, err := s.Store.Reply(ctx, messageID, text, in.Key)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return ReplyOut{}, fmt.Errorf("message %d: %w", messageID, ErrNoMessage)
	case errors.Is(err, store.ErrAnswered):
		return ReplyOut{}, fmt.Errorf("message %d: %w", messageID, ErrAnswered)
	case err != nil:
		return ReplyOut{}, err
	}
	out := ReplyOut{ID: m.ID, ReplyTo: messageID, Repeat: repeat}
	if p, err := s.Store.Page(ctx, m.PageID); err == nil {
		out.Page = p.Name
	}
	return out, nil
}
