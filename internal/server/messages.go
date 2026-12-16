package server

// The page's conversation: the owner's chat on one side, an agent collecting and replying
// on the other. A visitor's routes have no part in it.

import (
	"net/http"
	"strconv"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
)

// ownerChat is what the owner's chat fetches: the messages after the last it has, and how
// the agent stands. The chat asks every few seconds while it's open; nothing about it
// travels on the page's event stream, which a visitor's browser listens to as well.
func (s *server) ownerChat(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to see this page's messages")
		return
	}
	q := r.URL.Query()
	after, err := strconv.ParseInt(q.Get("after"), 10, 64)
	if q.Get("after") != "" && (err != nil || after < 0) {
		writeError(w, http.StatusBadRequest, "after must be a message's id")
		return
	}
	chat, err := s.Pages.ChatOf(r.Context(), r.PathValue("name"), q.Get("id"), after)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, chat)
}

// ownerSend takes a message from the owner: what they typed, or a button's answer they
// confirmed in the hub's dialog.
func (s *server) ownerSend(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to write to this page's agent")
		return
	}
	var in pages.SendIn
	if !s.readJSON(w, r, &in) {
		return
	}
	m, err := s.Pages.Send(r.Context(), r.PathValue("name"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

// ownerState keeps what a page's code keeps for its owner (usePageState), as the owner's
// screen saves it. Only the owner's: a visitor's changes stay on their screen.
func (s *server) ownerState(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to keep what you do on this page")
		return
	}
	var in pages.StateIn
	if !s.readJSON(w, r, &in) {
		return
	}
	out, err := s.Pages.SaveState(r.Context(), r.PathValue("name"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// collectMessages hands an agent a page's messages, waiting for one if asked to. It's a
// POST: it reserves what it returns, which a GET, free to be retried or sent as HEAD,
// must never do.
func (s *server) collectMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	in := pages.CollectIn{Action: q.Get("action")}
	for name, into := range map[string]*int{"wait": nil, "limit": &in.Limit} {
		raw := q.Get(name)
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, name+" must be a whole number")
			return
		}
		if into == nil {
			in.Wait = time.Duration(min(n, int(pages.MaxWait/time.Second))) * time.Second
		} else {
			*into = n
		}
	}
	holdOpen(w, min(in.Wait, pages.MaxWait)+waitHeadroom)
	msgs, err := s.Pages.Collect(r.Context(), pages.BearerKey(r.Header.Get("Authorization")), r.PathValue("name"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

// replyToMessage stores an agent's reply. A repeat of a reply already stored, told by its
// key, answers 200 with the same body as the 201 before it.
func (s *server) replyToMessage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, pages.ErrNoMessage)
		return
	}
	var in pages.ReplyIn
	if !s.readJSON(w, r, &in) {
		return
	}
	out, err := s.Pages.Reply(r.Context(), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := http.StatusCreated
	if out.Repeat {
		status = http.StatusOK
	}
	writeJSON(w, status, out)
}
