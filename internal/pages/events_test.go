package pages_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// poller polls one page's page_message event as an agent's client does, keeping the
// cursor between polls.
type poller struct {
	t      *testing.T
	hub    *testutil.Hub
	page   string
	cursor string
}

func (p *poller) poll(in pages.EventsIn) pages.EventsOut {
	p.t.Helper()
	in.Page, in.Cursor = p.page, p.cursor
	out, err := p.hub.Pages.MessageEvents(p.t.Context(), in)
	if err != nil {
		p.t.Fatalf("a poll: %v", err)
	}
	if out.Cursor == "" || out.Events == nil {
		p.t.Fatalf("a poll's answer has no cursor or a nil list: %+v", out)
	}
	p.cursor = out.Cursor
	return out
}

func subscribe(t *testing.T, hub *testutil.Hub, page string) *poller {
	t.Helper()
	p := &poller{t: t, hub: hub, page: page}
	if out := p.poll(pages.EventsIn{}); len(out.Events) != 0 || out.HasMore || out.Truncated {
		t.Fatalf("the first poll starts from now, with nothing in it: %+v", out)
	}
	return p
}

func ids(out pages.EventsOut) string {
	var s []string
	for _, e := range out.Events {
		s = append(s, e.ID)
	}
	return strings.Join(s, " ")
}

func TestThePageMessageEvent(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	send := func(key, text string) pages.ChatMessage {
		t.Helper()
		m, err := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: key, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	// What was sent before the subscription isn't in it: the agent drains once instead.
	send("m-0", "Before anyone listened")
	p := subscribe(t, hub, "incidents")
	// One poll may be a client looking once; the second says it's subscribed.
	if chat, _ := hub.Pages.ChatOf(ctx, "incidents", id, 0); chat.Answers != pages.AnswersNever {
		t.Errorf("after one poll, the chat says %q", chat.Answers)
	}
	p.poll(pages.EventsIn{})
	if chat, _ := hub.Pages.ChatOf(ctx, "incidents", id, 0); chat.Answers != pages.AnswersNow {
		t.Errorf("an agent polling counts as listening: %q", chat.Answers)
	}

	q1 := send("m-1", "How many are open?")
	before := p.cursor
	out := p.poll(pages.EventsIn{})
	if len(out.Events) != 1 || out.HasMore || out.Truncated {
		t.Fatalf("one message, one event: %+v", out)
	}
	e := out.Events[0]
	if e.ID != fmt.Sprintf("m%d", q1.ID) || e.MessageID != q1.ID || e.Page != "incidents" || e.At.Format(time.RFC3339) != q1.At {
		t.Errorf("the event: %+v, for %+v", e, q1)
	}
	if out := p.poll(pages.EventsIn{}); len(out.Events) != 0 {
		t.Errorf("the same message twice: %+v", out)
	}
	// The same cursor again gives the same event, with the same id.
	again, err := hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "incidents", Cursor: before})
	if err != nil || ids(again) != e.ID {
		t.Errorf("the cursor again: %+v, %v", again, err)
	}

	// The agent's reply and a button's answer are nothing to wake for.
	if _, err := hub.Pages.Reply(ctx, q1.ID, pages.ReplyIn{Text: "Two."}); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Pages.Push(ctx, "incidents", pages.PushIn{Data: []byte(`{"rows":[{"id":"INC-1"}]}`), DataAsOf: asOf}); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "a-1", Action: "acknowledge", Item: "INC-1"}); err != nil {
		t.Fatal(err)
	}
	if out := p.poll(pages.EventsIn{}); len(out.Events) != 0 {
		t.Errorf("a reply or a button's answer made an event: %+v", out)
	}

	// Many at once come in order, Max at a time; HasMore says to poll again at once.
	q2, q3, q4 := send("m-2", "a"), send("m-3", "b"), send("m-4", "c")
	if out := p.poll(pages.EventsIn{Max: 2}); ids(out) != fmt.Sprintf("m%d m%d", q2.ID, q3.ID) || !out.HasMore {
		t.Errorf("the first two: %+v", out)
	}
	if out := p.poll(pages.EventsIn{Max: 2}); ids(out) != fmt.Sprintf("m%d", q4.ID) || out.HasMore {
		t.Errorf("the last: %+v", out)
	}
}

// Events older than MaxAge are left out, and the poll says so; the cursor moves past them,
// and nothing newer is skipped. A MaxAge of 0 leaves out everything sent before the poll.
func TestOldEventsAreLeftOut(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	p := subscribe(t, hub, "incidents")
	for i := range 3 {
		if _, err := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: fmt.Sprint("old-", i), Text: "old"}); err != nil {
			t.Fatal(err)
		}
	}
	// Times are kept to the second. With a limit of 2 s, one sent 3.1 s ago is older than
	// it wherever the second boundaries fall, and one sent just now isn't.
	time.Sleep(3100 * time.Millisecond)
	newer, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "new", Text: "new"})
	age := 2 * time.Second
	out := p.poll(pages.EventsIn{Max: 1, MaxAge: &age})
	if ids(out) != fmt.Sprintf("m%d", newer.ID) || !out.Truncated || out.HasMore {
		t.Errorf("the newer one, the old ones left out: %+v", out)
	}
	if out := p.poll(pages.EventsIn{MaxAge: &age}); len(out.Events) != 0 || out.Truncated || out.HasMore {
		t.Errorf("nothing left, and nothing left out: %+v", out)
	}

	none := time.Duration(0)
	_, _ = hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "now", Text: "now"})
	if out := p.poll(pages.EventsIn{MaxAge: &none}); len(out.Events) != 0 || !out.Truncated {
		t.Errorf("a MaxAge of 0: %+v", out)
	}
	if out := p.poll(pages.EventsIn{}); len(out.Events) != 0 {
		t.Errorf("what was left out comes back: %+v", out)
	}
}

// A message collected by an agent that never replied waits again when its hold runs out,
// and the next poll says so, once.
func TestAHoldThatRunsOutWakesAgain(t *testing.T) {
	// Holds end on a whole second, so one of 2 s lasts at least a second.
	pages.ShortenHolds(t, 2*time.Second)
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	p := subscribe(t, hub, "incidents")
	q, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "Still there?"})
	answered, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-2", Text: "And this?"})
	if out := p.poll(pages.EventsIn{}); len(out.Events) != 2 {
		t.Fatalf("two messages: %+v", out)
	}
	// One agent takes both, answers one, and goes away.
	if got, err := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Limit: 2}); err != nil || len(got) != 2 {
		t.Fatalf("the collect: %+v, %v", got, err)
	}
	if _, err := hub.Pages.Reply(ctx, answered.ID, pages.ReplyIn{Text: "Yes."}); err != nil {
		t.Fatal(err)
	}
	if out := p.poll(pages.EventsIn{}); len(out.Events) != 0 {
		t.Errorf("held, nothing to say: %+v", out)
	}
	time.Sleep(3100 * time.Millisecond)
	out := p.poll(pages.EventsIn{})
	if len(out.Events) != 1 || out.Events[0].MessageID != q.ID || !strings.HasPrefix(out.Events[0].ID, fmt.Sprintf("m%d.r", q.ID)) {
		t.Fatalf("the unanswered one, waiting again: %+v", out)
	}
	if out := p.poll(pages.EventsIn{}); len(out.Events) != 0 {
		t.Errorf("said twice: %+v", out)
	}
	// Woken, the agent collects it; and with the hint twice, two agents get it once.
	var wg sync.WaitGroup
	got := make([]int, 2)
	for i := range 2 {
		wg.Go(func() {
			msgs, _ := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{})
			got[i] = len(msgs)
		})
	}
	wg.Wait()
	if got[0]+got[1] != 1 {
		t.Errorf("two collectors after one hint got %v messages, want 1 in all", got)
	}

	// The first message is held again, by the collector that got it. Two more are sent,
	// collected and left unanswered before the next poll. Each is hinted once, and the
	// three holds that run out make one hint, carried by the last one's event: one wake is
	// enough, since a woken agent collects every message that waits.
	q2, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-3", Text: "Quick one"})
	q3, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-4", Text: "And another"})
	if got, _ := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Limit: 3}); len(got) != 2 {
		t.Fatalf("the collect: %+v", got)
	}
	time.Sleep(3100 * time.Millisecond)
	out = p.poll(pages.EventsIn{})
	if len(out.Events) != 2 || !strings.HasPrefix(ids(out), fmt.Sprintf("m%d m%d.r", q2.ID, q3.ID)) {
		t.Errorf("the two new ones, once each, the last as waiting again: %s", ids(out))
	}
	if got, _ := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Limit: 5}); len(got) != 3 {
		t.Errorf("woken, the agent collects all three: %+v", got)
	}
}

func TestAPollIsForThePageItWasMadeFor(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	p := subscribe(t, hub, "incidents")
	var bad *pages.InputError
	for _, cursor := range []string{"x", "a.b.c", id + ".-1.5", id + ".1", id + ".0.0", strings.Repeat("x", 80) + ".1.1"} {
		if _, err := hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "incidents", Cursor: cursor}); !errors.As(err, &bad) {
			t.Errorf("cursor %q: %v", cursor, err)
		}
	}
	future := fmt.Sprintf("%s.0.%d", id, time.Now().Add(time.Hour).Unix())
	ahead := fmt.Sprintf("%s.999999.%d", id, time.Now().Unix())
	for _, cursor := range []string{future, ahead} {
		if _, err := hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "incidents", Cursor: cursor}); !errors.As(err, &bad) {
			t.Errorf("cursor %q, ahead of the page: %v", cursor, err)
		}
	}
	if _, err := hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "nope"}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("no such page: %v", err)
	}

	// Another page under the name ends the subscription, as the page's deletion does.
	if err := hub.Pages.Delete(ctx, "incidents", id); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "incidents", Cursor: p.cursor}); !errors.Is(err, pages.ErrPageGone) {
		t.Errorf("a deleted page: %v", err)
	}
	ticketsPage(t, hub)
	if _, err := hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "incidents", Cursor: p.cursor}); !errors.Is(err, pages.ErrPageGone) {
		t.Errorf("another page under the name: %v", err)
	}
	if _, err := hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "incidents"}); err != nil {
		t.Errorf("subscribing again: %v", err)
	}
}

// A message sent, collected and left unanswered between two polls is hinted once, as a
// message waiting again. A client that saw its first hint and restarted from an older
// cursor still wakes for it: the event's id isn't the one it saw.
func TestAMessageIsHintedOncePerPoll(t *testing.T) {
	pages.ShortenHolds(t, 2*time.Second)
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	p := subscribe(t, hub, "incidents")
	saved := p.cursor
	q, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "Still there?"})
	if out := p.poll(pages.EventsIn{}); ids(out) != fmt.Sprintf("m%d", q.ID) {
		t.Fatalf("the first hint: %s", ids(out))
	}
	// The client collects it, then stops before it replies or saves the new cursor.
	if got, _ := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{}); len(got) != 1 {
		t.Fatalf("the collect: %+v", got)
	}
	time.Sleep(3100 * time.Millisecond)
	for _, max := range []int{0, 1} {
		out, err := hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "incidents", Cursor: saved, Max: max})
		if err != nil || len(out.Events) != 1 || out.HasMore || !strings.HasPrefix(ids(out), fmt.Sprintf("m%d.r", q.ID)) {
			t.Errorf("from the saved cursor, at most %d: one hint with a new id: %s %+v, %v", max, ids(out), out, err)
		}
	}
}

// ranOut sleeps until a hold of the given length, taken by a collect that returned at
// `at`, counts as run out. The store keeps whole seconds, and the collect read its clock
// before `at`.
func ranOut(at time.Time, hold time.Duration) {
	time.Sleep(time.Until(at.Truncate(time.Second).Add(hold + 50*time.Millisecond)))
}

// Of two holds that ran out a second apart, the poll tells of the later: a client that
// heard of the first, then restarted from an older cursor, still wakes for the second.
func TestTheLaterHoldIsTheOneToldOf(t *testing.T) {
	// Holds a second longer than the gap between the two collects and the store's whole
	// seconds together, so the second collect can't take the first message back.
	const hold = 3 * time.Second
	pages.ShortenHolds(t, hold)
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	p := subscribe(t, hub, "incidents")
	q1, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "One"})
	q2, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-2", Text: "Two"})
	p.poll(pages.EventsIn{})
	saved := p.cursor
	collect := func(want int64) time.Time {
		if got, _ := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Limit: 1}); len(got) != 1 || got[0].ID != want {
			t.Fatalf("the collect, for %d: %+v", want, got)
		}
		return time.Now()
	}
	first := collect(q1.ID)
	time.Sleep(1050 * time.Millisecond)
	second := collect(q2.ID)
	// The first hold has run out. The second, taken over a second later in the store's
	// whole seconds too, hasn't.
	ranOut(first, hold)
	out, _ := hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "incidents", Cursor: saved})
	if !strings.HasPrefix(ids(out), fmt.Sprintf("m%d.r", q1.ID)) {
		t.Fatalf("the first hold to run out: %s", ids(out))
	}
	ranOut(second, hold)
	out, _ = hub.Pages.MessageEvents(ctx, pages.EventsIn{Page: "incidents", Cursor: saved})
	if len(out.Events) != 1 || !strings.HasPrefix(ids(out), fmt.Sprintf("m%d.r", q2.ID)) {
		t.Errorf("from the same cursor after both ran out, the later: %s", ids(out))
	}
}

// When a partial answer leaves messages out for their age, the next poll doesn't bring them
// back, with the age limit or without it.
func TestWhatWasLeftOutStaysOut(t *testing.T) {
	pages.ShortenHolds(t, 2*time.Second)
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	p := subscribe(t, hub, "incidents")
	q1, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "One"})
	p.poll(pages.EventsIn{})
	q2, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-2", Text: "Two, soon old"})
	time.Sleep(3100 * time.Millisecond)
	if got, _ := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Limit: 1}); len(got) != 1 || got[0].ID != q1.ID {
		t.Fatalf("the collect: %+v", got)
	}
	q3, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-3", Text: "Three"})
	time.Sleep(2600 * time.Millisecond)
	// Now one's hold has run out, two is over 5 s old and three about 2.6 s old.
	age := 4 * time.Second
	out := p.poll(pages.EventsIn{Max: 1, MaxAge: &age})
	if !strings.HasPrefix(ids(out), fmt.Sprintf("m%d.r", q1.ID)) || !out.Truncated || !out.HasMore {
		t.Errorf("one waiting again, the old one left out, more to come: %s %+v", ids(out), out)
	}
	if out := p.poll(pages.EventsIn{}); ids(out) != fmt.Sprintf("m%d", q3.ID) {
		t.Errorf("then three, and never two (%d): %s", q2.ID, ids(out))
	}
}

// Two messages collected and left unanswered, read again from a cursor saved before them:
// each gets one event however few a poll may return, the one whose hold ran out last
// carrying the retry's id.
func TestEachMessageWakesOnceAcrossPolls(t *testing.T) {
	pages.ShortenHolds(t, 2*time.Second)
	hub := testutil.New(t)
	ctx := t.Context()
	id := ticketsPage(t, hub)
	saved := subscribe(t, hub, "incidents").cursor
	q1, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-1", Text: "One"})
	q2, _ := hub.Pages.Send(ctx, "incidents", pages.SendIn{ID: id, Key: "m-2", Text: "Two"})
	if got, _ := hub.Pages.Collect(ctx, hub.Key, "incidents", pages.CollectIn{Limit: 2}); len(got) != 2 {
		t.Fatalf("the collect: %+v", got)
	}
	time.Sleep(3100 * time.Millisecond)
	want := fmt.Sprintf("m%d m%d.r", q1.ID, q2.ID)
	for _, max := range []int{1, 2, 3} {
		p := &poller{t: t, hub: hub, page: "incidents", cursor: saved}
		var all []string
		for range 4 {
			out := p.poll(pages.EventsIn{Max: max})
			if ids(out) != "" {
				all = append(all, ids(out))
			}
			if !out.HasMore {
				break
			}
		}
		if got := strings.Join(all, " "); len(all) == 0 || !strings.HasPrefix(got, want) || strings.Count(got, " ") != 1 {
			t.Errorf("at most %d an answer: %q, want %q…", max, got, want)
		}
		if out := p.poll(pages.EventsIn{}); len(out.Events) != 0 {
			t.Errorf("at most %d an answer, then nothing more: %s", max, ids(out))
		}
	}
}
