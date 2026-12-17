package pages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// An agent whose client offers MCP events can subscribe to a page's page_message event
// instead of waiting in wait_for_messages: its client asks the hub every few seconds and
// starts a turn when the owner has typed something. The event is a hint and never the
// message: it names the page and a message id, and the agent then collects with
// wait_for_messages, so a message is still held for one collector at a time and takes one
// reply. Only typed messages make the event; a button's answers are for code.

// MessageEvent is the name of the event an agent subscribes to.
const MessageEvent = "page_message"

// PollEvery is how long an agent's client is asked to wait between two polls.
const PollEvery = 2 * time.Second

// holdFor is HoldFor, shortened by tests that see a hold run out.
var holdFor = HoldFor

// ErrPageGone means the page a subscription was for was deleted, or another page took its
// name: the subscription has ended, and a new one is made for the page as it is now.
var ErrPageGone = errors.New("the page this subscription was for was deleted, or another page now has its name. " +
	"Subscribe to page_message again for the page now under that name, if you're to answer it")

// EventsIn is one poll of a page's page_message event.
type EventsIn struct {
	Page string
	// Cursor is where the last poll left off; empty starts from now, with nothing before.
	Cursor string
	// Max is the most events to return; MaxHandOut at most, and that when it's 0.
	Max int
	// MaxAge, when set and there's a cursor, leaves out events older than it.
	MaxAge *time.Duration
}

// Occurrence is one page_message event: the owner typed a message, or a message waits again
// because the agent that collected it never replied.
type Occurrence struct {
	// ID stays the same for the same event, so a client can tell one it has seen.
	ID        string
	At        time.Time
	Page      string
	MessageID int64
}

// EventsOut is a poll's answer.
type EventsOut struct {
	Events []Occurrence
	// Cursor is what the next poll sends.
	Cursor string
	// Truncated says events older than MaxAge were left out.
	Truncated bool
	// HasMore says there are more events now: poll again at once.
	HasMore bool
}

// MessageEvents answers one poll of the page_message event for the page named in.Page.
//
// The cursor holds the page's hidden id, the last message looked at and the second this
// poll was made. A cursor for another page than the one now under the name gets
// ErrPageGone, like a deleted page, so a subscription ends with its page and never goes
// on for one it wasn't made for. Times are kept to the second, as the store keeps them.
// A poll reads the page's id and never the page: a subscribed client asks every few
// seconds.
func (s *Service) MessageEvents(ctx context.Context, in EventsIn) (EventsOut, error) {
	if !IsName(in.Page) {
		return EventsOut{}, noPage(in.Page)
	}
	pageID, err := s.Store.PageIDByName(ctx, in.Page)
	switch {
	case errors.Is(err, store.ErrNotFound) && in.Cursor != "":
		return EventsOut{}, ErrPageGone
	case errors.Is(err, store.ErrNotFound):
		return EventsOut{}, noPage(in.Page)
	case err != nil:
		return EventsOut{}, err
	}
	clock := time.Now()
	now := clock.UTC().Truncate(time.Second)
	limit := in.Max
	if limit <= 0 || limit > MaxHandOut {
		limit = MaxHandOut
	}
	last, err := s.Store.LastMessageID(ctx, pageID)
	if err != nil {
		return EventsOut{}, err
	}
	if in.Cursor == "" {
		// From now: nothing that came before counts.
		return EventsOut{Events: []Occurrence{}, Cursor: eventCursor(pageID, last, now)}, nil
	}
	c, err := parseEventCursor(in.Cursor)
	switch {
	case err != nil:
		return EventsOut{}, err
	case c.page != pageID:
		return EventsOut{}, ErrPageGone
	case c.after > last || c.polled.After(now.Add(time.Minute)):
		return EventsOut{}, inputErr("this cursor is ahead of the page's messages, so it isn't one the hub gave: " +
			"poll again with no cursor to start from now")
	}
	out := EventsOut{Events: []Occurrence{}}
	// floor is the first whole second an event may be from; zero when there's no limit.
	// An event's timestamp is a whole second, so one before floor is older than MaxAge.
	var floor time.Time
	if in.MaxAge != nil {
		floor = clock.Add(-*in.MaxAge).UTC()
		if t := floor.Truncate(time.Second); !t.Equal(floor) {
			floor = t.Add(time.Second)
		}
	}

	// A message handed out to an agent that never replied is waiting again: one event says
	// so, since the agent collects everything that waits once it's woken. Holds that ran
	// out from the last poll to this one count, those before floor left out.
	since := c.polled
	if beforeFloor := floor.Add(-time.Second); !floor.IsZero() && beforeFloor.After(since) {
		_, older, err := s.Store.HoldRanOut(ctx, pageID, since, beforeFloor)
		if err != nil {
			return EventsOut{}, err
		}
		since, out.Truncated = beforeFloor, older
	}
	again, waits, err := s.Store.HoldRanOut(ctx, pageID, since, now)
	if err != nil {
		return EventsOut{}, err
	}
	retry := Occurrence{
		ID: fmt.Sprintf("m%d.r%d", again.ID, again.At.Unix()), At: again.At, Page: in.Page, MessageID: again.ID,
	}

	// The owner's typed messages after the cursor, up to the newest message when this poll
	// began (later ones are the next poll's), those sent before floor left out by the same
	// read that returns the others.
	if !floor.IsZero() {
		older, err := s.Store.TypedBefore(ctx, pageID, c.after, last, floor)
		if err != nil {
			return EventsOut{}, err
		}
		out.Truncated = out.Truncated || older
	}
	// One more than fits says whether there are more.
	marks, err := s.Store.TypedAfter(ctx, pageID, c.after, last, floor, limit+1)
	if err != nil {
		return EventsOut{}, err
	}
	// The retry takes a place of its own, unless its message is among those that fit: then
	// that message's one event carries the retry's id. When its message comes in a later
	// answer, the retry waits for it, so the message gets one event and not two; until
	// then the cursor keeps the time of the poll before, so the later poll still finds the
	// hold that ran out.
	room := limit
	fits := marks[:min(limit, len(marks))]
	later := false
	if waits && !slices.ContainsFunc(fits, func(m store.Mark) bool { return m.ID == again.ID }) {
		later = len(marks) > limit && again.ID > fits[len(fits)-1].ID
		if !later {
			room--
		}
	}
	after := c.after
	for i, mk := range marks {
		if i == room {
			// The next poll starts at this one, past any left out for their age.
			out.HasMore = true
			after = max(after, mk.ID-1)
			break
		}
		after = mk.ID
		e := Occurrence{ID: fmt.Sprintf("m%d", mk.ID), At: mk.At, Page: in.Page, MessageID: mk.ID}
		if waits && mk.ID == again.ID {
			// Its hold ran out too: one event for it, with the id of the hold that ran out,
			// so a client that saw the message's first hint before it restarted wakes again.
			e, waits = retry, false
		}
		out.Events = append(out.Events, e)
	}
	if waits && !later {
		out.Events = append([]Occurrence{retry}, out.Events...)
	}
	if !out.HasMore {
		// Nothing typed is left after these, so the cursor moves to the newest message:
		// replies after it are nothing to wake for.
		after = max(after, last)
	}
	// The cursor's time never goes back, even if the machine's clock does: a hold that ran
	// out is told of once.
	polled := now
	if later || c.polled.After(now) {
		polled = c.polled
	}
	out.Cursor = eventCursor(pageID, after, polled)
	// A poll with a cursor is a client's second or later: a client that keeps polling.
	s.bell().seen(pageID)
	return out, nil
}

type eventPosition struct {
	page   string
	after  int64
	polled time.Time
}

func eventCursor(pageID string, after int64, polled time.Time) string {
	return fmt.Sprintf("%s.%d.%d", pageID, after, polled.Unix())
}

// parseEventCursor reads a cursor the hub gave. Nothing in it is trusted beyond being a
// position: the page is looked up by name all the same.
func parseEventCursor(s string) (eventPosition, error) {
	bad := inputErr("this cursor isn't one the hub gave: poll again with no cursor to start from now")
	parts := strings.Split(s, ".")
	if len(parts) != 3 || parts[0] == "" || len(parts[0]) > 64 {
		return eventPosition{}, bad
	}
	after, err1 := strconv.ParseInt(parts[1], 10, 64)
	polled, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || after < 0 || polled <= 0 {
		return eventPosition{}, bad
	}
	return eventPosition{page: parts[0], after: after, polled: time.Unix(polled, 0).UTC()}, nil
}
