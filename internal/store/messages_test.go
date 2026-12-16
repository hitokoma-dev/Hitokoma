package store_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

func anything(json.RawMessage) error { return nil }

// hub is a store with its key and one page.
func hubWithPage(t *testing.T) (*store.Store, string, store.Page) {
	t.Helper()
	st, _ := open(t)
	key, err := st.EnsureKey(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePage(t.Context(), "signups", "growth-bot", layout)
	if err != nil {
		t.Fatal(err)
	}
	return st, key, p
}

func TestAMessagesLife(t *testing.T) {
	st, key, p := hubWithPage(t)
	ctx := t.Context()

	m, repeat, err := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Text: "Why did it drop?", Key: "k1"}, anything)
	if err != nil || repeat || m.ID == 0 || m.FromAgent || m.Text != "Why did it drop?" || m.At.IsZero() {
		t.Fatalf("a first message: %+v, %v, %v", m, repeat, err)
	}
	// The same key again stores nothing, and nothing is checked: a retry succeeds
	// whatever has changed.
	again, repeat, err := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Text: "Something else", Key: "k1"},
		func(json.RawMessage) error { return errors.New("a retry is never checked") })
	if err != nil || !repeat || again.ID != m.ID || again.Text != "Why did it drop?" {
		t.Errorf("the same key again: %+v, %v, %v", again, repeat, err)
	}
	if waiting, held, _ := st.Unanswered(ctx, p.ID); waiting != 1 || held {
		t.Errorf("before anyone collects: %d waiting, held %v", waiting, held)
	}

	// An agent collects it, and holds it: a second collector gets nothing.
	got, err := st.Claim(ctx, key, p.ID, "", 20, 2*time.Minute)
	if err != nil || len(got) != 1 || got[0].ID != m.ID {
		t.Fatalf("a collect: %+v, %v", got, err)
	}
	if got, _ := st.Claim(ctx, key, p.ID, "", 20, 2*time.Minute); len(got) != 0 {
		t.Errorf("a held message was handed out again: %+v", got)
	}
	if waiting, held, _ := st.Unanswered(ctx, p.ID); waiting != 1 || !held {
		t.Errorf("while it's held: %d waiting, held %v", waiting, held)
	}

	reply, repeat, err := st.Reply(ctx, m.ID, "The campaign ended.", "r1")
	if err != nil || repeat || !reply.FromAgent || reply.ReplyTo != m.ID || reply.ID <= m.ID || reply.PageID != p.ID {
		t.Fatalf("a reply: %+v, %v, %v", reply, repeat, err)
	}
	// The same reply again, after an answer lost on the way: the stored one, once. It's
	// the same reply by its key, or, with no key to go by, by its words.
	same, repeat, err := st.Reply(ctx, m.ID, "Other words", "r1")
	if err != nil || !repeat || same.ID != reply.ID || same.Text != "The campaign ended." {
		t.Errorf("the same reply again: %+v, %v, %v", same, repeat, err)
	}
	for _, key := range []string{"", "r9"} {
		same, repeat, err = st.Reply(ctx, m.ID, "The campaign ended.", key)
		if err != nil || !repeat || same.ID != reply.ID {
			t.Errorf("the same words again (key %q): %+v, %v, %v", key, same, repeat, err)
		}
	}
	for _, otherKey := range []string{"r2", ""} {
		if _, _, err := st.Reply(ctx, m.ID, "Another answer", otherKey); !errors.Is(err, store.ErrAnswered) {
			t.Errorf("another reply (key %q): %v, want ErrAnswered", otherKey, err)
		}
	}
	// Only the owner's messages take a reply.
	for _, id := range []int64{reply.ID, 9999} {
		if _, _, err := st.Reply(ctx, id, "x", ""); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a reply to message %d: %v, want ErrNotFound", id, err)
		}
	}
	if waiting, held, _ := st.Unanswered(ctx, p.ID); waiting != 0 || held {
		t.Errorf("after the reply: %d waiting, held %v", waiting, held)
	}
	if got, _ := st.Claim(ctx, key, p.ID, "", 20, time.Minute); len(got) != 0 {
		t.Errorf("an answered message was handed out: %+v", got)
	}

	all, err := st.Conversation(ctx, p.ID, 0, 200)
	if err != nil || len(all) != 2 || all[0].ID != m.ID || all[1].ID != reply.ID || all[1].ReplyTo != m.ID {
		t.Errorf("the conversation: %+v, %v", all, err)
	}
	if after, _ := st.Conversation(ctx, p.ID, m.ID, 200); len(after) != 1 || after[0].ID != reply.ID {
		t.Errorf("the conversation after the first message: %+v", after)
	}
}

// A collector that never replies doesn't strand its message, and doesn't hold back the
// ones after it.
func TestAHeldMessageLapsesAndBlocksNothing(t *testing.T) {
	st, key, p := hubWithPage(t)
	ctx := t.Context()
	first, _, _ := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Text: "one", Key: "k1"}, anything)
	second, _, _ := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Text: "two", Key: "k2"}, anything)

	if got, _ := st.Claim(ctx, key, p.ID, "", 1, time.Minute); len(got) != 1 || got[0].ID != first.ID {
		t.Fatalf("the oldest first: %+v", got)
	}
	// The first is held and nobody answers it. The next collect gets the second.
	if got, _ := st.Claim(ctx, key, p.ID, "", 1, -time.Second); len(got) != 1 || got[0].ID != second.ID {
		t.Fatalf("the one after a held message: %+v", got)
	}
	// The second's hold has run out (it was held for no time): it's handed out again.
	if got, _ := st.Claim(ctx, key, p.ID, "", 20, time.Minute); len(got) != 1 || got[0].ID != second.ID {
		t.Errorf("a message whose hold ran out: %+v", got)
	}
	// A reply lands whoever holds the message, and ends the hold.
	if _, _, err := st.Reply(ctx, first.ID, "done", ""); err != nil {
		t.Errorf("a reply to a held message: %v", err)
	}
}

// Typed messages and each button's answers are collected apart.
func TestKindsAreCollectedApart(t *testing.T) {
	st, key, p := hubWithPage(t)
	ctx := t.Context()
	typed, _, _ := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Text: "a question", Key: "k1"}, anything)
	ack, _, _ := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Action: "acknowledge", Item: "INC-2041", Key: "k2"}, anything)
	if ack.Text != "acknowledge INC-2041" || ack.Action != "acknowledge" || ack.Item != "INC-2041" {
		t.Errorf("a button's answer: %+v", ack)
	}
	if _, _, err := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Action: "snooze", Key: "k3"}, anything); err != nil {
		t.Fatal(err)
	}

	// A button's collector doesn't make the page one an agent answers in the chat, and
	// the answer it holds isn't someone writing a reply.
	if got, _ := st.Claim(ctx, key, p.ID, "acknowledge", 20, time.Minute); len(got) != 1 || got[0].ID != ack.ID {
		t.Errorf("the acknowledge answers: %+v", got)
	}
	if waiting, held, _ := st.Unanswered(ctx, p.ID); waiting != 3 || held {
		t.Errorf("with only a button's answer held: %d waiting, held %v", waiting, held)
	}
	if now, _ := st.Page(ctx, p.ID); !now.CollectedAt.IsZero() {
		t.Error("a button's collect marked the page as answered in the chat")
	}
	if got, _ := st.Claim(ctx, key, p.ID, "", 20, time.Minute); len(got) != 1 || got[0].ID != typed.ID {
		t.Errorf("the typed messages: %+v", got)
	}
	if now, _ := st.Page(ctx, p.ID); now.CollectedAt.IsZero() {
		t.Error("the first typed collect should mark the page")
	}
	if got, _ := st.Claim(ctx, key, p.ID, "escalate", 20, time.Minute); len(got) != 0 {
		t.Errorf("a button nobody pressed: %+v", got)
	}
	before, err := st.History(ctx, p.ID, ack.ID, 20)
	if err != nil || len(before) != 1 || before[0].ID != typed.ID {
		t.Errorf("what came before the answer: %+v, %v", before, err)
	}
}

// The key is checked in the transaction that hands messages out: one that was replaced
// collects nothing and holds nothing, so the new key gets the message at once.
func TestAReplacedKeyCollectsNothing(t *testing.T) {
	st, old, p := hubWithPage(t)
	ctx := t.Context()
	m, _, _ := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Text: "hello", Key: "k1"}, anything)
	fresh, err := st.ReplaceKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{old, "", "hk_made-up"} {
		if got, err := st.Claim(ctx, key, p.ID, "", 20, time.Minute); !errors.Is(err, store.ErrKeyReplaced) || got != nil {
			t.Errorf("a collect with the key %q: %+v, %v, want ErrKeyReplaced", key, got, err)
		}
	}
	if got, err := st.Claim(ctx, fresh, p.ID, "", 20, time.Minute); err != nil || len(got) != 1 || got[0].ID != m.ID {
		t.Errorf("the new key right after: %+v, %v", got, err)
	}
	if _, err := st.Claim(ctx, fresh, "pg_gone", "", 20, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a collect from no page: %v", err)
	}
}

// What a message may say is decided with the page's data in hand, in the transaction that
// stores it; a refusal stores nothing.
func TestTheCheckSeesThePagesData(t *testing.T) {
	st, _, p := hubWithPage(t)
	ctx := t.Context()
	var saw []string
	check := func(data json.RawMessage) error {
		saw = append(saw, string(data))
		if data == nil {
			return errors.New("no data yet")
		}
		return nil
	}
	if _, _, err := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Action: "acknowledge", Key: "k1"}, check); err == nil {
		t.Error("the check's refusal should refuse the message")
	}
	if all, _ := st.Conversation(ctx, p.ID, 0, 200); len(all) != 0 {
		t.Errorf("a refused message was stored: %+v", all)
	}
	if _, err := st.PutData(ctx, p.ID, 1, store.DataUpdate{Data: json.RawMessage(`{"n":57}`), DataAsOf: time.Now(), RunStatus: store.RunComplete}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Action: "acknowledge", Key: "k1"}, check); err != nil {
		t.Errorf("with data: %v", err)
	}
	if len(saw) != 2 || saw[0] != "" || saw[1] != `{"n":57}` {
		t.Errorf("what the check saw: %q", saw)
	}
	if _, _, err := st.AddOwnerMessage(ctx, "pg_gone", store.NewMessage{Text: "x", Key: "k9"}, anything); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a message to no page: %v", err)
	}
}

// Deleting a page deletes its conversation, and a reply that arrives late lands nowhere:
// ids are never used again, so it can't land in another page's.
func TestAPagesMessagesGoWithIt(t *testing.T) {
	st, key, p := hubWithPage(t)
	ctx := t.Context()
	m, _, _ := st.AddOwnerMessage(ctx, p.ID, store.NewMessage{Text: "hello", Key: "k1"}, anything)
	if _, err := st.Claim(ctx, key, p.ID, "", 1, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := st.DeletePage(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	again, _ := st.CreatePage(ctx, "signups", "growth-bot", layout)
	next, _, _ := st.AddOwnerMessage(ctx, again.ID, store.NewMessage{Text: "a new conversation", Key: "k1"}, anything)
	if next.ID <= m.ID {
		t.Errorf("the new page's first message has id %d, not above the deleted %d", next.ID, m.ID)
	}
	if _, _, err := st.Reply(ctx, m.ID, "a late reply", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a reply to a deleted page's message: %v, want ErrNotFound", err)
	}
	if all, _ := st.Conversation(ctx, again.ID, 0, 200); len(all) != 1 {
		t.Errorf("the new page's conversation: %+v", all)
	}
}
