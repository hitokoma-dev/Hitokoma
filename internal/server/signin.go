package server

// The owner's sign-in. `hitokoma login` prints a link; the link shows a button; the button
// starts a session. There is no password to set, guess, reuse or forget.

import (
	"context"
	"errors"
	"net/http"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// cookieName is the session cookie's name. Over https it carries the __Host- prefix, so a
// browser accepts it only from the hub itself, never from another app under its domain.
func (s *server) cookieName() string {
	if s.secure {
		return "__Host-hitokoma"
	}
	return "hitokoma"
}

// signedIn reports whether a request carries the owner's live session. The hub's key
// never counts: agents and the owner hold different credentials.
func (s *server) signedIn(r *http.Request) bool {
	c, err := r.Cookie(s.cookieName())
	if err != nil || c.Value == "" {
		return false
	}
	live, err := s.Pages.Store.SessionLive(r.Context(), c.Value)
	if err != nil {
		if !errors.Is(err, context.Canceled) { // the browser left: nothing to report
			s.Log.Error("check a session", "err", err)
		}
		return false
	}
	return live
}

func (s *server) setSession(w http.ResponseWriter, token string, maxAge int) {
	// Secure follows the public address: over plain http, which the hub allows only on
	// this machine, a browser would drop a Secure cookie.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec
		Name: s.cookieName(), Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode,
	})
}

// signInScreen is the page a sign-in link opens. The link's token is after the #, so the
// hub never sees it here: the page's script hands it to the button, and only the button's
// request signs in. A chat app's preview or a scanner that fetches the link uses nothing
// up and learns nothing.
func (s *server) signInScreen(w http.ResponseWriter, _ *http.Request) {
	s.render(w, http.StatusOK, "signin", struct {
		base
		Failed bool
	}{base: base{Title: "Sign in · Hitokoma"}})
}

// signIn uses the link up and starts a session. A new session is always made: a cookie
// already in the browser is replaced, never trusted.
func (s *server) signIn(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	token := r.PostFormValue("t")
	session, err := s.Pages.Store.SignIn(r.Context(), token, config.SessionTTL)
	if errors.Is(err, store.ErrNotFound) {
		s.render(w, http.StatusGone, "signin", struct {
			base
			Failed bool
		}{base{Title: "Sign in · Hitokoma"}, true})
		return
	}
	if err != nil {
		s.Log.Error("sign in", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.setSession(w, session, int(config.SessionTTL.Seconds()))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// signOut ends this browser's session.
func (s *server) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookieName()); err == nil && c.Value != "" {
		// The cookie is kept until the hub has ended the session: dropping it first would
		// leave a session nobody can end from this browser.
		if err := s.Pages.Store.SignOut(r.Context(), c.Value); err != nil {
			s.Log.Error("sign out", "err", err)
			http.Error(w, "Signing out failed. Try again; hitokoma logout signs out everywhere.", http.StatusInternalServerError)
			return
		}
	}
	s.setSession(w, "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
