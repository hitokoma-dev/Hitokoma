package server

// Open pages keep up through one stream of server-sent events per page. An event carries
// the page's stamp and never its data: the page fetches the data again, through the same
// access check as the first time.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// Variables so that tests can shorten them.
var (
	streamFor  = 5 * time.Minute  // a stream ends then; the browser reconnects, and access is checked afresh
	streamTick = 25 * time.Second // a tick at least this often keeps proxies from closing it
)

const (
	waitHeadroom = 20 * time.Second // beyond a wait, for writing the answer
	writeWait    = 10 * time.Second // one write to a stream: a browser that stops reading is dropped
)

// holdOpen lets a long request outlive the server's read and write timeouts, which would
// cancel it at 30 s and cut its answer at 60 s. Set it before either passes.
func holdOpen(w http.ResponseWriter, d time.Duration) time.Time {
	rc := http.NewResponseController(w)
	t := time.Now().Add(d)
	_ = rc.SetReadDeadline(t)
	_ = rc.SetWriteDeadline(t)
	return t
}

// stampEvent is what a stream sends: which page the address names now, and the revisions
// of its layout, its data and its state. gone says the page was deleted.
type stampEvent struct {
	PageID    string `json:"page_id,omitempty"`
	LayoutRev int    `json:"layout_rev,omitempty"`
	DataRev   int64  `json:"data_rev,omitempty"`
	StateRev  int64  `json:"state_rev,omitempty"`
	Gone      bool   `json:"gone,omitempty"`
}

// ownersStamp is what the owner's stream says of a page's stamp: all of it.
func ownersStamp(st store.Stamp) stampEvent {
	return stampEvent{PageID: st.PageID, LayoutRev: st.LayoutRev, DataRev: st.DataRev, StateRev: st.StateRev}
}

// visitorsStamp is what a visitor's stream says: the state's revision as visitors are told
// it, and only once the page has data, as their view shows it. So a page that's waiting,
// or one whose owner keeps their state hidden, tells them nothing of what its owner does
// on it.
func visitorsStamp(st store.Stamp) stampEvent {
	e := ownersStamp(st)
	e.StateRev = 0
	if st.HasData {
		e.StateRev = st.VisitorStateRev
	}
	return e
}

func (s *server) ownerEvents(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to see this page")
		return
	}
	p, err := s.Pages.Page(r.Context(), r.PathValue("name"))
	if errors.Is(err, pages.ErrNotFound) {
		writeError(w, http.StatusNotFound, "page not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.streamPage(w, r, p.ID, ownersStamp, func() bool { return s.signedIn(r) })
}

// streamPage streams a page's stamp, as shown says the caller may see it, for as long as
// still says the caller may see the page. still is asked as every wait begins (once it's
// listening: see WaitChange) and again after it, a heartbeat's too, so a stream ends with
// the access it was opened under, before anything more is written. A change the caller
// isn't shown writes nothing, not even an early heartbeat.
func (s *server) streamPage(w http.ResponseWriter, r *http.Request, pageID string, shown func(store.Stamp) stampEvent, still func() bool) {
	streamEnd := holdOpen(w, streamFor+waitHeadroom)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: don't hold events back
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()
	// Each write gets writeWait, so a browser that stops reading is dropped rather than
	// holding a write (and shutdown) for the whole stream; the stream's own end is put
	// back after it.
	send := func(text string) bool {
		by := time.Now().Add(writeWait)
		if by.After(streamEnd) {
			by = streamEnd
		}
		if rc.SetWriteDeadline(by) != nil {
			return false
		}
		if _, err := fmt.Fprint(w, text); err != nil || rc.Flush() != nil {
			return false
		}
		return rc.SetWriteDeadline(streamEnd) == nil
	}
	event := func(e stampEvent) bool {
		b, err := json.Marshal(e)
		return err == nil && send("data: "+string(b)+"\n\n")
	}

	// The first wait returns at once, since nothing has been seen: the first event says
	// how things stand, and a reconnecting page learns what it missed.
	var seen store.Stamp
	var said stampEvent // what the caller was last told
	told := false
	wrote := time.Now()
	end := time.Now().Add(streamFor)
	for time.Now().Before(end) {
		st, err := s.Pages.WaitChange(r.Context(), pageID, seen, min(streamTick-time.Since(wrote), time.Until(end)), still)
		if errors.Is(err, pages.ErrNotFound) {
			// Gone, or no longer the caller's to see: only the first is said.
			if still() {
				event(stampEvent{Gone: true})
			}
			return
		}
		if err != nil || !still() {
			return // the hub is stopping, the browser left, or access ended during the wait
		}
		seen = st
		if e := shown(st); !told || e != said {
			said, told = e, true
			if !event(e) {
				return
			}
			wrote = time.Now()
			continue
		}
		if time.Since(wrote) < streamTick {
			continue // a change this caller isn't shown, or a ring with nothing new
		}
		// An event the page's script hears, where a comment line would pass unseen: a
		// stream that goes silent is one a tunnel is holding back, and the page then asks
		// by itself.
		if !send("event: tick\ndata: 1\n\n") {
			return
		}
		wrote = time.Now()
	}
}
