package server

// The owner's screens: home and a page, and what the page's script fetches.

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/version"
)

// lateAfter is how long past "next update due" a page may go before it's called late: a
// run takes time.
const lateAfter = 10 * time.Minute

// base is what every screen's template needs.
type base struct {
	Title    string
	SignedIn bool
}

// render writes a screen. It's rendered whole first, so a template that fails never sends
// half a page.
func (s *server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		s.Log.Error("render a screen", "screen", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// notice is a whole-screen message.
type notice struct {
	base
	Heading string
	Lines   []string
	Code    string
	After   []string
	Home    bool
}

// signedOut tells someone without a session how to get one.
func (s *server) signedOut(w http.ResponseWriter) {
	s.render(w, http.StatusUnauthorized, "notice", notice{
		base:    base{Title: "Sign in · Hitokoma"},
		Heading: "Sign in to open this hub",
		Lines:   []string{"Run this on the machine where the hub runs, and open the link it prints:"},
		Code:    "hitokoma login",
		After:   []string{"In a container: docker exec <container> /hitokoma login"},
	})
}

func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusNotFound, "notice", notice{
		base:    base{Title: "Page not found · Hitokoma", SignedIn: s.signedIn(r)},
		Heading: "Page not found",
		Lines:   []string{"Check the link. A page that was deleted and a name that was never used look the same."},
		Home:    true,
	})
}

// card is a page on the home screen.
type card struct {
	Name     string
	Title    string
	Agent    string
	Headline string
	Sample   bool // no data yet: the page shows its sample
	Shared   bool
	State    string // "sample", "data", "partial" or "failed"
	At       time.Time
	Late     bool
	Due      time.Time
	Waiting  int    // the owner's messages no agent has answered yet
	Find     string // what the search box looks in, in lower case
}

func (s *server) home(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		s.signedOut(w)
		return
	}
	listed, err := s.Pages.Store.ListPages(r.Context())
	if err != nil {
		s.Log.Error("list pages", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	data := struct {
		base
		Pages     []card
		Shared    int
		PublicURL string
		// ThisMachineOnly says the hub's address opens on this machine only, so another
		// machine is told it needs -public-url rather than given that address.
		ThisMachineOnly bool
		MCP             string
		Setup           string
		// SignIn says apps in the cloud can connect by signing in: the hub has https.
		SignIn  bool
		Apps    []connectedApp
		Version string
	}{
		base: base{Title: "Your pages · Hitokoma", SignedIn: true}, PublicURL: s.PublicURL,
		ThisMachineOnly: config.IsLoopback(s.public.Hostname()), MCP: s.MCPCommand, Setup: s.SetupCommand, SignIn: s.secure,
		Version: version.Version,
	}
	grants, err := s.Pages.Store.Grants(r.Context())
	if err != nil {
		s.Log.Error("list connected apps", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	for _, g := range grants {
		data.Apps = append(data.Apps, connectedApp{ID: g.ID, Name: g.ClientName, Host: g.RedirectHost,
			Allowed: g.CreatedAt, Renewed: g.RefreshedAt})
	}
	if data.MCP == "" {
		data.MCP = "hitokoma mcp"
	}
	now := time.Now()
	for _, l := range listed {
		c := cardOf(l, now)
		if c.Shared {
			data.Shared++
		}
		data.Pages = append(data.Pages, c)
	}
	s.render(w, http.StatusOK, "home", data)
}

// connectedApp is an app the owner allowed to sign in to /mcp, on the home screen. The
// name is what the app called itself, so the screen shows where its sign-in went too.
type connectedApp struct {
	ID      string // the grant's hidden id, which Revoke names
	Name    string
	Host    string
	Allowed time.Time
	Renewed time.Time // zero until the app first renews its access
}

func cardOf(l store.Listed, now time.Time) card {
	c := card{
		Name: l.Name, Title: l.Title, Agent: l.Agent, Headline: l.Headline, Sample: !l.HasData, Shared: l.Shared,
		State: "sample", Waiting: l.Waiting, Find: strings.ToLower(l.Title + " " + l.Name + " " + l.Agent + " " + l.Headline),
	}
	switch {
	case l.RunStatus == store.RunFailed:
		c.State, c.At = "failed", l.ReceivedAt
	case l.HasData && l.RunStatus == store.RunPartial:
		c.State, c.At = "partial", l.DataAsOf
	case l.HasData:
		c.State, c.At = "data", l.DataAsOf
	}
	if !l.NextUpdateDue.IsZero() && now.Sub(l.NextUpdateDue) > lateAfter {
		c.Late, c.Due = true, l.NextUpdateDue
	}
	return c
}

func (s *server) pageScreen(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		s.signedOut(w)
		return
	}
	p, err := s.Pages.Page(r.Context(), r.PathValue("name"))
	if errors.Is(err, pages.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.Log.Error("open a page", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.render(w, http.StatusOK, "page", pageData{base{Title: p.Title + " · Hitokoma", SignedIn: true}, p, false})
}

// pageData is what the page screen shows: to its owner, or to a visitor with its link,
// who gets no control but the download.
type pageData struct {
	base
	Page    store.Page
	Visitor bool
}

// ownerData is what the owner's page fetches for its frame: the data, or the sample until
// some arrives, with the layout it belongs to.
func (s *server) ownerData(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to see this page")
		return
	}
	_, view, err := s.Pages.ViewOf(r.Context(), r.PathValue("name"), true)
	if errors.Is(err, pages.ErrNotFound) {
		writeError(w, http.StatusNotFound, "page not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// deletePage removes a page for good. The request names the page's hidden id, so a screen
// left open can't delete a page that has since become another under the same name.
func (s *server) deletePage(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to delete this page")
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if !s.readJSON(w, r, &in) {
		return
	}
	if err := s.Pages.Delete(r.Context(), r.PathValue("name"), in.ID); err != nil {
		if errors.Is(err, pages.ErrNotFound) {
			writeError(w, http.StatusNotFound, "page not found")
			return
		}
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ago says how long ago t was, in words: "just now", "20 minutes ago", "yesterday". After
// a week it's the date, which reads better than "5 weeks ago". The page's script says the
// same in the reader's own time zone (static/js/format.js).
func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return plural(int(d/time.Minute), "minute")
	case d < 24*time.Hour:
		return plural(int(d/time.Hour), "hour")
	case d < 48*time.Hour:
		return "yesterday"
	case d < 7*24*time.Hour:
		return plural(int(d/(24*time.Hour)), "day")
	}
	return t.UTC().Format("Jan 2")
}

func plural(n int, unit string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s ago", unit)
	}
	return fmt.Sprintf("%d %ss ago", n, unit)
}
