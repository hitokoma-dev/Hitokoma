package server

// Sharing a page by a link: the owner's control, and what a visitor's browser asks for.
//
// A visitor's routes take one credential, the cookie for that page's link, and never look
// at the owner's session. So the owner, opening a link, sees what a visitor sees and
// loses it as a visitor does; and nothing meant for the owner can reach a shared view.
//
// Two limits, both in the README: cookies aren't kept apart by port, so the hub wants a
// host name of its own; and opening a page's new link lets that browser's tabs back in,
// those left open on the old link too.

import (
	"errors"
	"net/http"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// shareAnswer is how a page's sharing stands, as the owner's dialog shows it.
type shareAnswer struct {
	pages.ShareState
	// ThisMachineOnly says the hub's address is one only this machine can open, so a link
	// works nowhere else yet.
	ThisMachineOnly bool `json:"this_machine_only,omitempty"`
}

func (s *server) shareAnswer(st pages.ShareState) shareAnswer {
	return shareAnswer{st, config.IsLoopback(s.public.Hostname())}
}

// getShare tells the owner's dialog how sharing stands now, asked each time it opens: a
// link copied from a screen that's behind would be a dead one. The dialog names the page
// it was opened for (?id=), so it's never shown the link of a page that took the name.
func (s *server) getShare(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to share this page")
		return
	}
	p, err := s.Pages.OwnersPage(r.Context(), r.PathValue("name"), r.URL.Query().Get("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.shareAnswer(s.Pages.ShareOf(p)))
}

// setShare turns a page's sharing on or off, replaces its link, or changes whether its
// visitors see what the owner did on it.
func (s *server) setShare(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to share this page")
		return
	}
	var in pages.ShareChange
	if !s.readJSON(w, r, &in) {
		return
	}
	st, err := s.Pages.SetShare(r.Context(), r.PathValue("name"), in)
	if errors.Is(err, pages.ErrNotShared) || errors.Is(err, pages.ErrShareChanged) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.shareAnswer(st))
}

// shareCookie names the cookie that holds a browser's link to a page. It's named for the
// page's hidden id: one page's cookie never opens another, and a page made later under
// the same name starts with none.
func (s *server) shareCookie(pageID string) string {
	if s.secure {
		return "__Host-hitokoma_s_" + pageID
	}
	return "hitokoma_s_" + pageID
}

// holdsLink reports whether this browser holds p's share link as it is now, and the token
// it holds. p is the page the caller just read and is about to show: the token travels
// with it, so the check and the answer are about the same page, whatever happens to the
// name in between.
func (s *server) holdsLink(r *http.Request, p store.Page) (string, bool) {
	if p.ID == "" {
		return "", false
	}
	c, err := r.Cookie(s.shareCookie(p.ID))
	if err != nil {
		return "", false
	}
	return c.Value, p.OpensWith(c.Value)
}

// shared is screen for what a share link opens. The frame would otherwise be told the
// address it sits in, and search engines have no business here.
func (s *server) shared(next http.HandlerFunc) http.Handler {
	return s.screen(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Robots-Tag", "noindex")
		next(w, r)
	})
}

// sharedScreen is the address a share link names. A browser that holds the page's link
// gets the page. Any other gets one screen, the same for every name whether or not a page
// has it: its script has the link's token, which the hub hasn't seen, and hands it over.
func (s *server) sharedScreen(w http.ResponseWriter, r *http.Request) {
	p, err := s.Pages.Page(r.Context(), r.PathValue("name"))
	if err != nil && !errors.Is(err, pages.ErrNotFound) {
		s.Log.Error("open a shared page", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if _, ok := s.holdsLink(r, p); err != nil || !ok {
		s.render(w, http.StatusOK, "open", base{Title: "Shared page · Hitokoma"})
		return
	}
	s.render(w, http.StatusOK, "page", pageData{base{Title: p.Title + " · Hitokoma"}, p, true})
}

// openShared takes a link's token and, if it opens the page now, gives the browser the
// page's cookie. The cookie lasts as long as the browser stays open; the link opens the
// page again after that.
func (s *server) openShared(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if !s.readJSON(w, r, &in) {
		return
	}
	p, err := s.Pages.OpenShared(r.Context(), r.PathValue("name"), in.Token)
	if errors.Is(err, pages.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this link doesn't open a page")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// HttpOnly: the hub's own script has no use for it. Secure follows the public address,
	// as the owner's cookie does.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec
		Name: s.shareCookie(p.ID), Value: in.Token, Path: "/",
		HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// sharedData is what a shared page fetches for its frame: the data, or word that the page
// is waiting for some. Never the sample.
func (s *server) sharedData(w http.ResponseWriter, r *http.Request) {
	p, view, err := s.Pages.ViewOf(r.Context(), r.PathValue("name"), false)
	if err != nil && !errors.Is(err, pages.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	if _, ok := s.holdsLink(r, p); err != nil || !ok {
		writeError(w, http.StatusNotFound, "page not found")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// sharedEvents streams a shared page's stamp for as long as the link this browser holds
// is the page's own. The page's bell rings when its sharing changes, so the stream ends
// then and not at its next heartbeat.
func (s *server) sharedEvents(w http.ResponseWriter, r *http.Request) {
	p, err := s.Pages.Page(r.Context(), r.PathValue("name"))
	if err != nil && !errors.Is(err, pages.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	token, ok := s.holdsLink(r, p)
	if err != nil || !ok {
		writeError(w, http.StatusNotFound, "page not found")
		return
	}
	s.streamPage(w, r, p.ID, visitorsStamp, func() bool {
		now, err := s.Pages.Store.Page(r.Context(), p.ID)
		return err == nil && now.OpensWith(token)
	})
}

func (s *server) sharedFrame(w http.ResponseWriter, r *http.Request) {
	if !fromHubPage(r) {
		http.Error(w, "This address only works inside Hitokoma.", http.StatusForbidden)
		return
	}
	p, err := s.Pages.Page(r.Context(), r.PathValue("name"))
	if _, ok := s.holdsLink(r, p); err != nil || !ok {
		http.Error(w, "Page not found.", http.StatusNotFound)
		return
	}
	s.serveFrame(w, r, p)
}
