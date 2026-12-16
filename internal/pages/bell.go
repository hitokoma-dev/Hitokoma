package pages

import (
	"sync"
	"time"
)

// bell wakes whoever waits: an open page waiting for new data or an edit, an agent waiting
// for the owner's next message. It lives in memory, since the hub is one process. Waiters
// never hold a database transaction while they wait: the store has one connection.
type bell struct {
	mu     sync.Mutex
	chans  map[string]chan struct{}
	closed chan struct{}
	once   sync.Once
	// Per page, how many agents are waiting for its typed messages now, and when the last
	// one stopped: see listening.
	waiting map[string]int
	ended   map[string]time.Time
}

func newBell() *bell {
	return &bell{chans: map[string]chan struct{}{}, closed: make(chan struct{}),
		waiting: map[string]int{}, ended: map[string]time.Time{}}
}

// watch returns a channel that closes at the next ring for key. Take it before reading
// what's there, so a ring in between isn't missed.
func (b *bell) watch(key string) <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch, ok := b.chans[key]
	if !ok {
		ch = make(chan struct{})
		b.chans[key] = ch
	}
	return ch
}

// ring wakes everyone watching key.
func (b *bell) ring(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ch, ok := b.chans[key]; ok {
		close(ch)
		delete(b.chans, key)
	}
}

// close wakes every waiter for good, so a hub shutting down doesn't wait for them.
func (b *bell) close() { b.once.Do(func() { close(b.closed) }) }

// pollGap is how long after a wait ends an agent still counts as there: an answer loop
// asks again right away, and between two asks it hasn't gone anywhere.
const pollGap = 15 * time.Second

// listening notes that an agent waits for a page's typed messages, until the returned
// function is called. Nothing rings for it and no timer runs: online is worked out when
// someone asks.
func (b *bell) listening(pageID string) (stop func()) {
	b.mu.Lock()
	b.waiting[pageID]++
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.waiting[pageID]--; b.waiting[pageID] <= 0 {
			delete(b.waiting, pageID)
		}
		b.ended[pageID] = time.Now()
	}
}

// seen notes that a client subscribed to a page's page_message event polled it just now,
// with a cursor: a client that keeps polling, every few seconds. It counts as listening
// until pollGap has passed.
func (b *bell) seen(pageID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ended[pageID] = time.Now()
}

// online reports whether an agent is waiting for the page's messages now, or was a moment
// ago.
func (b *bell) online(pageID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.waiting[pageID] > 0 || time.Since(b.ended[pageID]) < pollGap
}

// inboxBell rings when a page's owner sends a message: an agent waiting to collect looks
// again. It's apart from pageBell, so a visitor's stream hears nothing of the chat, not
// even that something happened.
func inboxBell(pageID string) string { return "inbox\x00" + pageID }

// pageBell rings when what an open page shows changes: new data, an edit, who can open
// it, or the page deleted. Whoever watches looks again at once, or finds they can't open
// the page any more and stops. The ring carries nothing.
func pageBell(pageID string) string { return "page\x00" + pageID }
