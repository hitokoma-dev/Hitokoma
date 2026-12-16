package pages_test

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// tickets is a page whose data has rows a button can be about.
const ticketsSchema = `{"type":"object","properties":{"headline":{"type":"string"},"rows":{"type":"array","items":{"type":"object"}}},"required":["rows"]}`

func ticketsPage(t *testing.T, hub *testutil.Hub) string {
	t.Helper()
	_, err := hub.Pages.Create(t.Context(), pages.CreateIn{
		Name: "incidents", Agent: "incident-tracker", Title: "Open incidents", Style: "monitor", Source: testutil.PageSource,
		DataSchema: json.RawMessage(ticketsSchema), SampleData: json.RawMessage(`{"headline":"A sample","rows":[{"id":"INC-1"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := hub.Store.PageByName(t.Context(), "incidents")
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func TestTheOwnerSends(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)

	m, err := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "  Why is INC-7 still open?  "})
	if err != nil || m.From != "you" || m.Text != "Why is INC-7 still open?" || m.ID == 0 || m.At == "" {
		t.Fatalf("a typed message: %+v, %v", m, err)
	}
	// The same key again is the same message: the retry of a send whose answer was lost.
	again, err := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "Why is INC-7 still open?"})
	if err != nil || again.ID != m.ID {
		t.Errorf("the same send again: %+v, %v", again, err)
	}

	// Limits are in characters, not bytes: 4,000 of any script fit, and 4,001 don't.
	for i, ch := range []string{"a", "日", "🙂"} {
		key := string(rune('a' + i))
		if _, err := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "full-" + key, Text: strings.Repeat(ch, pages.MaxMessage)}); err != nil {
			t.Errorf("%d of %q: %v", pages.MaxMessage, ch, err)
		}
		if _, err := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "over-" + key, Text: strings.Repeat(ch, pages.MaxMessage+1)}); err == nil {
			t.Errorf("%d of %q should be over the limit", pages.MaxMessage+1, ch)
		}
	}

	refused := map[string]pages.SendIn{
		"nothing":                  {ID: id, Key: "k"},
		"only spaces":              {ID: id, Key: "k", Text: "   "},
		"no key":                   {ID: id, Text: "hello"},
		"a key with a space":       {ID: id, Key: "a b", Text: "hello"},
		"text and an action":       {ID: id, Key: "k", Text: "hello", Action: "acknowledge"},
		"an item with no action":   {ID: id, Key: "k", Text: "hello", Item: "INC-1"},
		"an action that isn't one": {ID: id, Key: "k", Action: "Delete everything!"},
		"another page's id":        {ID: "pg_other", Key: "k", Text: "hello"},
		"no id":                    {Key: "k", Text: "hello"},
	}
	for name, in := range refused {
		var bad *pages.InputError
		if _, err := hub.Pages.Send(ctx, "incidents", in); !errors.As(err, &bad) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
	if _, err := hub.Pages.Send(ctx, "nope", pages.SendIn{ID: id, Key: "k", Text: "hello"}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a message to no page: %v", err)
	}
}

// A button's answer is about a value the agent sent: nothing goes from the sample, and an
// item must be in the page's data now.
func TestAButtonsAnswerIsAboutThePagesData(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	send := func(key, action, item string) error {
		_, err := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: key, Action: action, Item: item})
		return err
	}
	var bad *pages.InputError
	// On the sample: not with the sample's own item, and not with no item at all.
	for _, item := range []string{"INC-1", ""} {
		if err := send("s-"+item, "acknowledge", item); !errors.As(err, &bad) || !strings.Contains(bad.Msg, "sample") {
			t.Errorf("a button on the sample (item %q): %v", item, err)
		}
	}
	if _, err := hub.Pages.Push(ctx, "incidents", pages.PushIn{
		Data: json.RawMessage(`{"headline":"2 open","rows":[{"id":"INC-2041","sev":1,"note":"db is down"},{"id":"INC-2042"}]}`), DataAsOf: asOf,
	}); err != nil {
		t.Fatal(err)
	}
	for name, item := range map[string]string{"a row's id": "INC-2041", "no item": "", "any whole value": "db is down"} {
		if err := send("ok-"+strconv.Itoa(len(item)), "acknowledge", item); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, item := range map[string]string{
		"a value that isn't there": "INC-9999", "the sample's": "INC-1", "part of a value": "INC-204", "a key": "sev",
		"a number": "1", "text with a line break": "INC-2041\nand more", "a hidden character": "INC-2041\u202e",
		"too long": strings.Repeat("x", pages.MaxItem+1),
	} {
		if err := send("no-"+strconv.Itoa(len(name)), "acknowledge", item); !errors.As(err, &bad) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
	// A retry of an answer that was stored succeeds though its row has since left the data.
	if _, err := hub.Pages.Push(ctx, "incidents", pages.PushIn{Data: json.RawMessage(`{"rows":[]}`), DataAsOf: asOf}); err != nil {
		t.Fatal(err)
	}
	if err := send("ok-8", "acknowledge", "INC-2041"); err != nil {
		t.Errorf("the retry of a stored answer: %v", err)
	}
	if err := send("new-key", "acknowledge", "INC-2041"); !errors.As(err, &bad) {
		t.Errorf("a new answer about a row that left: %v", err)
	}
}

func TestCollectingAndReplying(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	chat := func() pages.Chat {
		t.Helper()
		c, err := hub.Pages.ChatOf(ctx, "incidents", id, 0)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := chat(); c.Answers != pages.AnswersNever || c.Waiting != 0 || c.Messages == nil || len(c.Messages) != 0 {
		t.Errorf("an empty chat: %+v", c)
	}

	q1, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "How many are open?"})
	if c := chat(); c.Waiting != 1 || c.Answering || c.Answers != pages.AnswersNever || len(c.Messages) != 1 {
		t.Errorf("sent, with no agent yet: %+v", c)
	}

	// A collect that doesn't wait: code on a schedule. The page is now one an agent has
	// answered before, and the message is the collector's for a while.
	got, err := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{})
	if err != nil || len(got) != 1 {
		t.Fatalf("a collect: %+v, %v", got, err)
	}
	if m := got[0]; m.ID != q1.ID || m.Page != "incidents" || m.PageTitle != "Open incidents" || m.Text != "How many are open?" ||
		m.Action != "" || m.SentAt == "" || m.History == nil || len(m.History) != 0 {
		t.Errorf("the collected message: %+v", m)
	}
	if c := chat(); c.Answers != pages.AnswersBefore || !c.Answering || c.Waiting != 1 {
		t.Errorf("collected, not yet answered: %+v", c)
	}
	if again, _ := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{}); again == nil || len(again) != 0 {
		t.Errorf("a second collect should get an empty list, got %+v", again)
	}

	r1, err := hub.Pages.Reply(ctx, q1.ID, pages.ReplyIn{Text: " Two are open. ", Key: "r-1"})
	if err != nil || r1.ReplyTo != q1.ID || r1.Page != "incidents" || r1.Repeat || r1.ID <= q1.ID {
		t.Fatalf("a reply: %+v, %v", r1, err)
	}
	if same, err := hub.Pages.Reply(ctx, q1.ID, pages.ReplyIn{Text: "Two are open.", Key: "r-1"}); err != nil || !same.Repeat || same.ID != r1.ID {
		t.Errorf("the reply again with its key: %+v, %v", same, err)
	}
	if _, err := hub.Pages.Reply(ctx, q1.ID, pages.ReplyIn{Text: "Three."}); !errors.Is(err, pages.ErrAnswered) {
		t.Errorf("a second reply: %v, want ErrAnswered", err)
	}
	// With no key, as a model's tool call sends it, the same words again are the same reply.
	if same, err := hub.Pages.Reply(ctx, q1.ID, pages.ReplyIn{Text: "Two are open."}); err != nil || !same.Repeat || same.ID != r1.ID {
		t.Errorf("the same words again, with no key: %+v, %v", same, err)
	}
	if _, err := hub.Pages.Reply(ctx, r1.ID, pages.ReplyIn{Text: "to my own reply"}); !errors.Is(err, pages.ErrNoMessage) {
		t.Errorf("a reply to a reply: %v, want ErrNoMessage", err)
	}
	var bad *pages.InputError
	for name, in := range map[string]pages.ReplyIn{
		"empty": {Text: "  "}, "too long": {Text: strings.Repeat("🙂", pages.MaxReply+1)}, "a bad key": {Text: "ok", Key: "a b"},
	} {
		if _, err := hub.Pages.Reply(ctx, q1.ID, in); !errors.As(err, &bad) {
			t.Errorf("a reply that's %s: %v", name, err)
		}
	}
	c := chat()
	if c.Waiting != 0 || c.Answering || len(c.Messages) != 2 || c.Messages[1].From != "agent" || c.Messages[1].Text != "Two are open." ||
		c.Messages[1].ReplyTo != q1.ID {
		t.Errorf("after the reply: %+v", c)
	}
	// The chat asks only for what's new.
	if c, _ := hub.Pages.ChatOf(ctx, "incidents", id, q1.ID); len(c.Messages) != 1 || c.Messages[0].ID != r1.ID {
		t.Errorf("the chat after the first message: %+v", c.Messages)
	}
	if _, err := hub.Pages.ChatOf(ctx, "incidents", "pg_other", 0); !errors.As(err, &bad) {
		t.Errorf("the chat of a page that isn't the one on screen: %v", err)
	}

	// The next typed message comes with the conversation before it, replies marked.
	q2, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-2", Text: "Which is oldest?"})
	got, _ = hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Limit: 1})
	if len(got) != 1 || got[0].ID != q2.ID || len(got[0].History) != 2 {
		t.Fatalf("the second message: %+v", got)
	}
	h := got[0].History
	if h[0].From != "owner" || h[0].ID != q1.ID || h[1].From != "agent" || h[1].ReplyTo != q1.ID || h[1].Text != "Two are open." {
		t.Errorf("its history: %+v", h)
	}

	// A button's answers are collected by its action, and carry no conversation.
	_, _ = hub.Pages.Push(ctx, "incidents", pages.PushIn{Data: json.RawMessage(`{"rows":[{"id":"INC-2041"}]}`), DataAsOf: asOf})
	ack, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "a-1", Action: "acknowledge", Item: "INC-2041"})
	got, err = hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Action: "acknowledge"})
	if err != nil || len(got) != 1 || got[0].ID != ack.ID || got[0].Action != "acknowledge" || got[0].Item != "INC-2041" || len(got[0].History) != 0 {
		t.Errorf("the button's answer: %+v, %v", got, err)
	}

	if _, err := hub.Pages.Collect(ctx, hub.Key, "nope", pages.CollectIn{}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a collect from no page: %v", err)
	}
	if _, err := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Action: "Not An Action"}); !errors.As(err, &bad) {
		t.Errorf("a collect with a bad action: %v", err)
	}
}

// A collect with nothing to hand out waits, and the owner's next message ends the wait.
// While an agent waits, the chat says one is there.
func TestACollectWaitsForTheOwner(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	type result struct {
		msgs []pages.MessageOut
		err  error
	}
	waiting := func(key string, in pages.CollectIn) <-chan result {
		done := make(chan result, 1)
		go func() {
			msgs, err := hub.Pages.Collect(ctx, key, "incidents", in)
			done <- result{msgs, err}
		}()
		time.Sleep(60 * time.Millisecond) // let it start waiting
		return done
	}
	after := func(done <-chan result) result {
		t.Helper()
		select {
		case r := <-done:
			return r
		case <-time.After(3 * time.Second):
			t.Fatal("the collect didn't return")
			return result{}
		}
	}

	done := waiting(hub.Key, pages.CollectIn{Wait: 5 * time.Second})
	if c, _ := hub.Pages.ChatOf(ctx, "incidents", id, 0); c.Answers != pages.AnswersNow {
		t.Errorf("while an agent waits the chat should say so: %q", c.Answers)
	}
	start := time.Now()
	sent, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "Anyone there?"})
	if r := after(done); r.err != nil || len(r.msgs) != 1 || r.msgs[0].ID != sent.ID || time.Since(start) > 2*time.Second {
		t.Errorf("the waiting collect: %+v, %v, after %v", r.msgs, r.err, time.Since(start))
	}
	// Between two waits of a loop the agent hasn't gone anywhere.
	if c, _ := hub.Pages.ChatOf(ctx, "incidents", id, 0); c.Answers != pages.AnswersNow || !c.Answering {
		t.Errorf("right after a wait: %+v", c)
	}

	// Nothing arrives: an empty list when the time is up, not an error.
	start = time.Now()
	r := after(waiting(hub.Key, pages.CollectIn{Wait: 150 * time.Millisecond}))
	if r.err != nil || r.msgs == nil || len(r.msgs) != 0 || time.Since(start) < 100*time.Millisecond {
		t.Errorf("a wait with nothing to collect: %+v, %v, after %v", r.msgs, r.err, time.Since(start))
	}

	// A message whose holder never answered comes free during a wait. That rings nothing,
	// so the wait takes one more look before it says there's nothing.
	lapsed, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-lapse", Text: "Held, then dropped"})
	// (Holds are kept to the second: this one ends between half a second and a second and
	// a half from now, and the wait is two seconds.)
	if held, err := hub.Store.Claim(ctx, hub.Key, id, "", 20, 1500*time.Millisecond); err != nil || len(held) == 0 {
		t.Fatalf("holding it for a moment: %+v, %v", held, err)
	}
	start = time.Now()
	r = after(waiting(hub.Key, pages.CollectIn{Wait: 2 * time.Second}))
	found := false
	for _, m := range r.msgs {
		found = found || m.ID == lapsed.ID
	}
	if r.err != nil || !found || time.Since(start) < 1900*time.Millisecond {
		t.Errorf("a wait that outlasts another's hold: %+v, %v, after %v", r.msgs, r.err, time.Since(start))
	}

	// A button's collector waiting doesn't make the chat say an agent is there, and a
	// typed message doesn't wake it.
	other := testutil.New(t)
	otherID := ticketsPage(t, other)
	go func() {
		_, _ = other.Pages.Collect(ctx, other.Key, "incidents", pages.CollectIn{Action: "acknowledge", Wait: 300 * time.Millisecond})
	}()
	time.Sleep(60 * time.Millisecond)
	if c, _ := other.Pages.ChatOf(ctx, "incidents", otherID, 0); c.Answers != pages.AnswersNever {
		t.Errorf("a button's collector made the chat say %q", c.Answers)
	}

	// The hub stopping ends a wait with an ordinary empty answer.
	done = waiting(hub.Key, pages.CollectIn{Wait: 5 * time.Second})
	hub.Pages.CloseWaits()
	if r := after(done); r.err != nil || len(r.msgs) != 0 {
		t.Errorf("a wait when the hub stops: %+v, %v", r.msgs, r.err)
	}
}

// The hub's key replaced while an agent waits: the old key collects nothing, not even the
// message that wakes it, and the new key gets that message at once.
func TestAKeyReplacedDuringAWait(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	done := make(chan error, 1)
	go func() {
		_, err := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Wait: 5 * time.Second})
		done <- err
	}()
	time.Sleep(60 * time.Millisecond)
	fresh, err := hub.Store.ReplaceKey(ctx) // `hitokoma key`, from another process: it rings nothing
	if err != nil {
		t.Fatal(err)
	}
	sent, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "For the new key"})
	select {
	case err := <-done:
		if !errors.Is(err, pages.ErrKeyReplaced) {
			t.Errorf("the old key's wait: %v, want ErrKeyReplaced", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the old key's wait didn't end")
	}
	got, err := hub.Pages.Collect(ctx, fresh, "incidents", pages.CollectIn{})
	if err != nil || len(got) != 1 || got[0].ID != sent.ID {
		t.Errorf("the new key right after: %+v, %v", got, err)
	}
}

// A page deleted and made again under its name has a conversation of its own, and a
// collect that was waiting on the old one doesn't take the new one's messages.
func TestAConversationBelongsToItsPage(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	old := ticketsPage(t, hub)
	q, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: old, Key: "m-1", Text: "To the old page"})
	done := make(chan error, 1)
	go func() {
		// Its one message is held by an earlier collect, so this one waits.
		_, _ = hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{})
		_, err := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Wait: 2 * time.Second})
		done <- err
	}()
	time.Sleep(80 * time.Millisecond)
	if err := hub.Pages.Delete(ctx, "incidents", old); err != nil {
		t.Fatal(err)
	}
	now := ticketsPage(t, hub)
	sent, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: now, Key: "m-1", Text: "To the new page"})

	if c, _ := hub.Pages.ChatOf(ctx, "incidents", now, 0); len(c.Messages) != 1 || c.Messages[0].Text != "To the new page" {
		t.Errorf("the new page's conversation: %+v", c.Messages)
	}
	var bad *pages.InputError
	if _, err := hub.Pages.ChatOf(ctx, "incidents", old, 0); !errors.As(err, &bad) {
		t.Errorf("the old page's chat, asked by name: %v", err)
	}
	if _, err := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: old, Key: "m-2", Text: "typed before the page changed"}); !errors.As(err, &bad) {
		t.Errorf("a message from a chat left open on the old page: %v", err)
	}
	if _, err := hub.Pages.Reply(ctx, q.ID, pages.ReplyIn{Text: "a late reply"}); !errors.Is(err, pages.ErrNoMessage) {
		t.Errorf("a late reply to the old page's message: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("the collect that waited on the old page: %v, want not found", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the old page's collect didn't end")
	}
	if got, _ := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{}); len(got) != 1 || got[0].ID != sent.ID {
		t.Errorf("the new page's message is still there to collect: %+v", got)
	}
}
