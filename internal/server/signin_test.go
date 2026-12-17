package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

var form = map[string]string{"Content-Type": "application/x-www-form-urlencoded"}

// sessionOf returns the session cookie a response set, or nil.
func sessionOf(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "hitokoma" || c.Name == "__Host-hitokoma" {
			return c
		}
	}
	return nil
}

func TestSigningIn(t *testing.T) {
	th := newHub(t)
	link, err := th.Store.NewSignInLink(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	// Signed out, every screen says how to sign in, and no session opens the hub.
	for _, path := range []string{"/", "/p/anything"} {
		rec := th.do(t, req{path: path})
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "hitokoma login") {
			t.Errorf("%s signed out: status %d", path, rec.Code)
		}
	}

	// The link's page is the same for every link: its token is after the #, which the
	// browser keeps to itself. So fetching the page, as a preview or a scanner does, uses
	// nothing up, and there's nothing in it to log.
	rec := th.do(t, req{path: "/signin"})
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `<form method="post" action="/signin"`) ||
		!strings.Contains(body, `js/signin.js`) || !strings.Contains(body, "hitokoma login") {
		t.Fatalf("the link's page: %d %s", rec.Code, body)
	}
	if sessionOf(rec) != nil {
		t.Fatal("opening the link must not sign anyone in")
	}

	// The button signs in, once.
	rec = th.do(t, req{method: http.MethodPost, path: "/signin", headers: form, body: "t=" + url.QueryEscape(link)})
	c := sessionOf(rec)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" || c == nil {
		t.Fatalf("signing in: status %d, Location %q, cookie %v", rec.Code, rec.Header().Get("Location"), c)
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure || c.MaxAge != 30*24*3600 {
		t.Errorf("the session cookie over http: %+v", c)
	}
	if c.Value == link {
		t.Error("the session must not be the link's token")
	}
	if rec := th.do(t, req{path: "/", cookie: c}); rec.Code != http.StatusOK {
		t.Errorf("home with the new session: %d", rec.Code)
	}

	// The link is spent: its button signs nobody in, and says so.
	for _, body := range []string{"t=" + url.QueryEscape(link), "", "t=", "t=nope"} {
		rec := th.do(t, req{method: http.MethodPost, path: "/signin", headers: form, body: body})
		if rec.Code != http.StatusGone || sessionOf(rec) != nil || !strings.Contains(rec.Body.String(), "no longer works") {
			t.Errorf("POST /signin with %q: status %d", body, rec.Code)
		}
	}
}

func TestSigningOut(t *testing.T) {
	th := newHub(t)
	rec := th.do(t, req{method: http.MethodPost, path: "/signout", cookie: th.cookie})
	c := sessionOf(rec)
	if rec.Code != http.StatusSeeOther || c == nil || c.Value != "" || c.MaxAge >= 0 {
		t.Fatalf("signing out: status %d, cookie %+v", rec.Code, c)
	}
	// The session is ended on the hub, not only dropped by the browser.
	if rec := th.asOwner(t, "/"); rec.Code != http.StatusUnauthorized {
		t.Errorf("the old session after signing out: status %d", rec.Code)
	}
}

// If the hub can't end the session, signing out says so and the browser keeps its cookie:
// dropping it would leave a live session nobody can end from here.
func TestSigningOutThatFails(t *testing.T) {
	th := newHub(t)
	_ = th.Store.Close()
	rec := th.do(t, req{method: http.MethodPost, path: "/signout", cookie: th.cookie})
	if rec.Code != http.StatusInternalServerError || sessionOf(rec) != nil {
		t.Errorf("status %d, cookie %+v; want 500 and the cookie left alone", rec.Code, sessionOf(rec))
	}
}

// Another site can't sign the owner out or in: browsers say where a request comes from,
// and the hub takes state-changing requests only from itself.
func TestOtherSitesCannotPost(t *testing.T) {
	th := newHub(t)
	link, _ := th.Store.NewSignInLink(t.Context(), time.Minute)
	for name, r := range map[string]req{
		"sign out": {method: http.MethodPost, path: "/signout", cookie: th.cookie},
		"sign in":  {method: http.MethodPost, path: "/signin", body: "t=" + link},
	} {
		r.headers = map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://attacker.example",
			"Content-Type": "application/x-www-form-urlencoded"}
		if rec := th.do(t, r); rec.Code != http.StatusForbidden || sessionOf(rec) != nil {
			t.Errorf("%s from another site: status %d", name, rec.Code)
		}
	}
	if rec := th.asOwner(t, "/"); rec.Code != http.StatusOK {
		t.Error("the owner should still be signed in")
	}
	if _, err := th.Store.SignIn(t.Context(), link, time.Hour); err != nil {
		t.Errorf("the link should still be unused: %v", err)
	}
}

// Over https the cookie is marked Secure and takes the __Host- name, which a browser
// accepts only from the hub itself.
func TestTheSessionCookieOverHTTPS(t *testing.T) {
	hub := testutil.New(t)
	h := New(Options{Log: quiet, Pages: hub.Pages, Kit: hub.Kit, PublicURL: "https://pages.example.com"})
	link, _ := hub.Store.NewSignInLink(t.Context(), time.Minute)
	hr := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/signin", strings.NewReader("t="+link))
	hr.Host = "pages.example.com"
	hr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, hr)
	c := sessionOf(rec)
	if c == nil || c.Name != "__Host-hitokoma" || !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" {
		t.Fatalf("the session cookie over https: %+v", c)
	}
	// The plain name isn't read there, so a cookie planted by another app under the
	// domain can't stand in.
	hr = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	hr.Host = "pages.example.com"
	hr.AddCookie(&http.Cookie{Name: "hitokoma", Value: c.Value}) //nolint:gosec // sent by a test, not set in a browser
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, hr)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("the plain cookie name over https: status %d", rec.Code)
	}
}

func TestAgo(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{
		10 * time.Second: "just now", 61 * time.Second: "1 minute ago", 20 * time.Minute: "20 minutes ago",
		time.Hour: "1 hour ago", 5 * time.Hour: "5 hours ago", 30 * time.Hour: "yesterday",
		3 * 24 * time.Hour: "3 days ago", 9 * 24 * time.Hour: "Nov 12",
	} {
		if got := ago(now.Add(-d), now); got != want {
			t.Errorf("ago(%v) = %q, want %q", d, got, want)
		}
	}
}

// The sign-in screens give the command the hub was told, for one the usual command doesn't
// reach, as when npx runs it.
func TestTheSignInCommand(t *testing.T) {
	th := newHub(t)
	from := "npx -y hitokoma@1.2.3 login"
	hub := New(Options{Log: slog.New(slog.DiscardHandler), Pages: th.Pages, Kit: th.Kit, PublicURL: testutil.PublicURL, LoginCommand: from})
	for _, path := range []string{"/", "/signin"} {
		if body := th.with(hub).do(t, req{path: path}).Body.String(); !strings.Contains(body, ">"+from+"</code>") || strings.Contains(body, ">hitokoma login</code>") {
			t.Errorf("%s: %s", path, body)
		}
	}
}
