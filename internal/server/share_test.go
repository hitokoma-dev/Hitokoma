package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

var jsonBody = map[string]string{"Content-Type": "application/json"}

// sent is a cookie as a browser sends one back: a name and a value.
func sent(name, value string) *http.Cookie {
	return &http.Cookie{Name: name, Value: value} //nolint:gosec // sent by a test, not set in a browser
}

// setShare is the owner pressing a key in the Share dialog.
func (th *testHub) setShare(t *testing.T, name, id, action string) *httptest.ResponseRecorder {
	t.Helper()
	return th.do(t, req{method: http.MethodPost, path: "/p/" + name + "/share", cookie: th.cookie, headers: jsonBody,
		body: `{"action":"` + action + `","id":"` + id + `"}`})
}

// share turns sharing on (or, with "new", replaces the link) and returns the link's token.
func (th *testHub) share(t *testing.T, name, id, action string) string {
	t.Helper()
	rec := th.setShare(t, name, id, action)
	var out shareAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || !out.Shared {
		t.Fatalf("sharing %s: %d %s", name, rec.Code, rec.Body.String())
	}
	token, ok := strings.CutPrefix(out.URL, testutil.PublicURL+"/s/"+name+"#")
	if !ok || len(token) < 40 {
		t.Fatalf("the link: %q", out.URL)
	}
	return token
}

// choose is the owner ticking or unticking "Show what I've done on the page" in the Share
// dialog: the dialog asks how sharing stands, then names what it saw.
func (th *testHub) choose(t *testing.T, name, id string, show bool) shareAnswer {
	t.Helper()
	rec := th.do(t, req{path: "/p/" + name + "/share?id=" + id, cookie: th.cookie})
	var now shareAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &now); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("how sharing stands: %d %s", rec.Code, rec.Body.String())
	}
	body, _ := json.Marshal(pages.ShareChange{Action: "show_state", ID: id, ShowState: &show, ShareRev: &now.ShareRev})
	rec = th.do(t, req{method: http.MethodPost, path: "/p/" + name + "/share", cookie: th.cookie, headers: jsonBody,
		body: string(body)})
	var out shareAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || out.ShowState != show {
		t.Fatalf("choosing %v: %d %s", show, rec.Code, rec.Body.String())
	}
	return out
}

// openLink is what the link's screen does with the token: it hands it to the hub, and the
// browser keeps the cookie that comes back.
func (th *testHub) openLink(t *testing.T, name, token string) *http.Cookie {
	t.Helper()
	rec := th.do(t, req{method: http.MethodPost, path: "/s/" + name, headers: jsonBody, body: `{"token":"` + token + `"}`})
	cookies := rec.Result().Cookies()
	if rec.Code != http.StatusNoContent || len(cookies) != 1 {
		t.Fatalf("opening the link to %s: %d %s, cookies %v", name, rec.Code, rec.Body.String(), cookies)
	}
	return cookies[0]
}

// visitorFrame asks for a shared page's frame as the hub's shared view does.
func visitorFrame(name, id string, rev int, cookie *http.Cookie) req {
	return req{path: "/frame/s/" + name + "?g=" + id + "&r=" + strconv.Itoa(rev), headers: fromFrame, cookie: cookie}
}

func TestTheOwnersShareControl(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	state := func() shareAnswer {
		t.Helper()
		var out shareAnswer
		rec := th.asOwner(t, "/p/signups/share?id="+p.ID)
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("how sharing stands: %d %s", rec.Code, rec.Body.String())
		}
		return out
	}
	// The test hub's address is this machine only, and the dialog is told so.
	if st := state(); st.Shared || st.URL != "" || !st.ThisMachineOnly {
		t.Errorf("a new page: %+v", st)
	}
	token := th.share(t, "signups", p.ID, "on")
	if st := state(); !st.Shared || st.URL != testutil.PublicURL+"/s/signups#"+token {
		t.Errorf("after sharing: %+v", st)
	}
	if renewed := th.share(t, "signups", p.ID, "new"); renewed == token {
		t.Error("a new link is a new token")
	}
	// What visitors see of the owner's state: hidden on a new link, and a choice made on a
	// dialog that's behind is refused with what to do.
	if st := state(); st.ShowState || st.SharedBeforeChoice {
		t.Errorf("a new link shows the owner's state: %+v", st)
	}
	before := state()
	if out := th.choose(t, "signups", p.ID, true); !out.ShowState || !out.Shared || out.ShareRev <= before.ShareRev {
		t.Errorf("showing it: %+v", out)
	}
	stale := `{"action":"show_state","id":"` + p.ID + `","show_state":false,"share_rev":` + strconv.FormatInt(before.ShareRev, 10) + `}`
	rec := th.do(t, req{method: http.MethodPost, path: "/p/signups/share", cookie: th.cookie, headers: jsonBody, body: stale})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "look again") {
		t.Errorf("a choice from a dialog that's behind: %d %s", rec.Code, rec.Body.String())
	}
	if st := state(); !st.ShowState {
		t.Error("a refused choice changed what visitors see")
	}
	if rec := th.setShare(t, "signups", p.ID, "off"); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "url") ||
		strings.Contains(rec.Body.String(), `"show_state":true`) {
		t.Errorf("stopping: %d %s", rec.Code, rec.Body.String())
	}

	refused := map[string]struct {
		r    req
		want int
	}{
		"a new link after stopping":      {req{body: `{"action":"new","id":"` + p.ID + `"}`}, http.StatusConflict},
		"a choice after stopping":        {req{body: `{"action":"show_state","id":"` + p.ID + `","show_state":true,"share_rev":99}`}, http.StatusConflict},
		"a choice without its sharing":   {req{body: `{"action":"show_state","id":"` + p.ID + `","show_state":true}`}, http.StatusBadRequest},
		"another page's id":              {req{body: `{"action":"on","id":"pg_other"}`}, http.StatusBadRequest},
		"no id":                          {req{body: `{"action":"on"}`}, http.StatusBadRequest},
		"an unknown action":              {req{body: `{"action":"maybe","id":"` + p.ID + `"}`}, http.StatusBadRequest},
		"a form, as another site sends":  {req{body: "action=on", headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}}, http.StatusUnsupportedMediaType},
		"no page":                        {req{path: "/p/nope/share", body: `{"action":"on","id":"` + p.ID + `"}`}, http.StatusNotFound},
		"signed out":                     {req{body: `{"action":"on","id":"` + p.ID + `"}`, cookie: sent("hitokoma", "nobody")}, http.StatusUnauthorized},
		"the hub's key, not the session": {req{body: `{"action":"on","id":"` + p.ID + `"}`, cookie: sent("none", ""), headers: map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + th.Key}}, http.StatusUnauthorized},
		"from another site": {req{body: `{"action":"on","id":"` + p.ID + `"}`,
			headers: map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site", "Origin": "https://attacker.example"}}, http.StatusForbidden},
	}
	for name, tc := range refused {
		t.Run(name, func(t *testing.T) {
			r := tc.r
			r.method = http.MethodPost
			if r.path == "" {
				r.path = "/p/signups/share"
			}
			if r.cookie == nil {
				r.cookie = th.cookie
			}
			if r.headers == nil {
				r.headers = jsonBody
			}
			if rec := th.do(t, r); rec.Code != tc.want {
				t.Errorf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
	if st := state(); st.Shared {
		t.Errorf("a refused request shared the page: %+v", st)
	}
	if rec := th.do(t, req{path: "/p/signups/share?id=" + p.ID}); rec.Code != http.StatusUnauthorized {
		t.Errorf("how sharing stands, signed out: %d", rec.Code)
	}
}

// A Share or Delete dialog left open on a page that was since deleted, its name taken by
// another page, does nothing to that page and is never shown its link.
func TestADialogLeftOpenNeverActsOnThePageThatTookTheName(t *testing.T) {
	th := newHub(t)
	old := th.CreatePage(t, "signups")
	_ = th.Pages.Delete(t.Context(), "signups", old.ID)
	now := th.CreatePage(t, "signups")
	token := th.share(t, "signups", now.ID, "on")

	asks := map[string]req{
		"how sharing stands":        {path: "/p/signups/share?id=" + old.ID},
		"how sharing stands, no id": {path: "/p/signups/share"},
		"stop sharing":              {method: http.MethodPost, path: "/p/signups/share", body: `{"action":"off","id":"` + old.ID + `"}`},
		"a new link":                {method: http.MethodPost, path: "/p/signups/share", body: `{"action":"new","id":"` + old.ID + `"}`},
		"a choice":                  {method: http.MethodPost, path: "/p/signups/share", body: `{"action":"show_state","id":"` + old.ID + `","show_state":true,"share_rev":1}`},
		"delete":                    {method: http.MethodPost, path: "/p/signups/delete", body: `{"id":"` + old.ID + `"}`},
		"delete, with no id":        {method: http.MethodPost, path: "/p/signups/delete", body: `{}`},
	}
	for name, r := range asks {
		r.cookie, r.headers = th.cookie, jsonBody
		rec := th.do(t, r)
		if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), token) || strings.Contains(rec.Body.String(), "/s/signups") {
			t.Errorf("%s, from a dialog opened for the old page: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if p, err := th.Store.PageByName(t.Context(), "signups"); err != nil || p.ID != now.ID || !p.OpensWith(token) {
		t.Errorf("the page that took the name was changed: %v", err)
	}
}

// The address a share link names answers the same to everyone who doesn't hold the link:
// one screen, whether or not a page has the name, with nothing of the page in it. The
// token is after the #, so the hub first sees it when that screen's script hands it over.
func TestOpeningAShareLink(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	other := th.CreatePage(t, "private")
	token := th.share(t, "signups", p.ID, "on")

	shell := th.do(t, req{path: "/s/signups"})
	if shell.Code != http.StatusOK || !strings.Contains(shell.Body.String(), "js/open.js") {
		t.Fatalf("the link's screen: %d %s", shell.Code, shell.Body.String())
	}
	for _, path := range []string{"/s/nope", "/s/private", "/s/Not%20A%20Name"} {
		if rec := th.do(t, req{path: path}); rec.Code != shell.Code || rec.Body.String() != shell.Body.String() {
			t.Errorf("%s answers differently from a shared page's address: %d", path, rec.Code)
		}
	}
	// The owner's session opens nothing here.
	if rec := th.asOwner(t, "/s/signups"); rec.Body.String() != shell.Body.String() {
		t.Error("the owner's session got more than a visitor at a share address")
	}
	h := shell.Header()
	if h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Robots-Tag") != "noindex" || h.Get("Cache-Control") != "no-store" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "script-src 'self'") || h.Get("Cross-Origin-Opener-Policy") != "same-origin" {
		t.Errorf("the link's screen's headers: %v", h)
	}
	for _, leak := range []string{"Test page", "scanner", p.ID, "Sign out"} {
		if strings.Contains(shell.Body.String(), leak) {
			t.Errorf("the link's screen says %q before the link is shown to work", leak)
		}
	}

	// A wrong token, a page that isn't shared and no page at all: one answer, no cookie.
	var first string
	for name, r := range map[string]req{
		"a wrong token":            {path: "/s/signups", body: `{"token":"` + token + `x"}`},
		"no token":                 {path: "/s/signups", body: `{"token":""}`},
		"a page that isn't shared": {path: "/s/private", body: `{"token":"` + token + `"}`},
		"no page":                  {path: "/s/nope", body: `{"token":"` + token + `"}`},
	} {
		r.method, r.headers = http.MethodPost, jsonBody
		rec := th.do(t, r)
		if first == "" {
			first = rec.Body.String()
		}
		if rec.Code != http.StatusNotFound || rec.Body.String() != first || len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s: %d %s, cookies %v", name, rec.Code, rec.Body.String(), rec.Result().Cookies())
		}
	}
	if rec := th.do(t, req{method: http.MethodPost, path: "/s/signups", body: `{"token":"` + token + `"}`,
		headers: map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site", "Origin": "https://attacker.example"}}); rec.Code != http.StatusForbidden {
		t.Errorf("another site handing a token over: %d", rec.Code)
	}

	// The right one: the page's cookie, named for the page's hidden id, for as long as
	// the browser stays open, and out of any script's reach.
	c := th.openLink(t, "signups", token)
	if c.Name != "hitokoma_s_"+p.ID || c.Value != token || !c.HttpOnly || c.Secure || c.SameSite != http.SameSiteLaxMode ||
		c.Path != "/" || c.MaxAge != 0 || !c.Expires.IsZero() || c.Domain != "" {
		t.Errorf("the share cookie: %+v", c)
	}

	view := th.do(t, req{path: "/s/signups", cookie: c})
	body := view.Body.String()
	for _, want := range []string{"Test page", "Made by AI · scanner", "Shared page", "data-visitor", `id="download"`, "js/page.js"} {
		if !strings.Contains(body, want) {
			t.Errorf("the shared view should contain %q", want)
		}
	}
	for _, not := range []string{"Sign out", `id="delete"`, `id="share"`, `id="sample"`, `id="ask"`, `id="chat"`, `href="/"`, token} {
		if strings.Contains(body, not) {
			t.Errorf("the shared view shouldn't contain %q", not)
		}
	}
	if view.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("the shared view tells its frame where it is: %v", view.Header())
	}
	// The cookie opens its own page and no other.
	if rec := th.do(t, req{path: "/s/private", cookie: c}); rec.Body.String() != shell.Body.String() {
		t.Error("one page's cookie opened another page's address")
	}
	_ = other
}

// Over https the share cookie is Secure and takes the __Host- name, as the owner's does.
func TestTheShareCookieOverHTTPS(t *testing.T) {
	hub := testutil.New(t)
	hub.Pages.PublicURL = "https://pages.example.com"
	h := New(Options{Log: quiet, Pages: hub.Pages, Kit: hub.Kit, PublicURL: "https://pages.example.com"})
	p := hub.CreatePage(t, "signups")
	st, err := hub.Pages.SetShare(t.Context(), "signups", pages.ShareChange{ID: p.ID, Action: "on"})
	token, ok := strings.CutPrefix(st.URL, "https://pages.example.com/s/signups#")
	if err != nil || !ok {
		t.Fatalf("the link: %q, %v", st.URL, err)
	}
	hr := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/s/signups", strings.NewReader(`{"token":"`+token+`"}`))
	hr.Host = "pages.example.com"
	hr.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, hr)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "__Host-hitokoma_s_"+p.ID || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Path != "/" {
		t.Fatalf("the share cookie over https: %d %+v", rec.Code, cookies)
	}
	// The plain name isn't read there.
	hr = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/shared/signups/data", nil)
	hr.Host = "pages.example.com"
	hr.AddCookie(sent("hitokoma_s_"+p.ID, token))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, hr)
	if rec.Code != http.StatusNotFound {
		t.Errorf("the plain cookie name over https: %d", rec.Code)
	}
}

// Three families of routes, and each takes its own credential and no other's.
func TestEachFamilyTakesItsOwnCredential(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	q := th.CreatePage(t, "private")
	token := th.share(t, "signups", p.ID, "on")
	visitor := th.openLink(t, "signups", token)
	qToken := th.share(t, "private", q.ID, "on")
	qVisitor := th.openLink(t, "private", qToken)
	rev := "?g=" + p.ID + "&r=1"

	type route struct {
		method, path string
		frame        bool
	}
	owner := []route{
		{"GET", "/", false}, {"GET", "/p/signups", false}, {"GET", "/p/signups/data", false}, {"GET", "/p/signups/events", false},
		{"GET", "/p/signups/share", false}, {"POST", "/p/signups/share", false}, {"POST", "/p/signups/delete", false},
		{"GET", "/p/signups/messages", false}, {"POST", "/p/signups/messages", false}, {"POST", "/p/signups/state", false},
		{"GET", "/frame/p/signups" + rev, true},
	}
	shared := []route{
		{"GET", "/shared/signups/data", false}, {"GET", "/shared/signups/events", false}, {"GET", "/frame/s/signups" + rev, true},
	}
	agent := []route{
		{"GET", "/api/v1/pages", false}, {"GET", "/api/v1/pages/signups", false}, {"PUT", "/api/v1/pages/signups/data", false},
		{"PATCH", "/api/v1/pages/signups", false}, {"POST", "/mcp", false},
		{"POST", "/api/v1/pages/signups/messages/collect", false}, {"POST", "/api/v1/messages/1/reply", false},
	}
	ask := func(rt route, cookies []*http.Cookie, key bool) *httptest.ResponseRecorder {
		t.Helper()
		hr := httptest.NewRequestWithContext(t.Context(), rt.method, rt.path, nil)
		if rt.method != "GET" {
			hr = httptest.NewRequestWithContext(t.Context(), rt.method, rt.path, strings.NewReader(`{"id":"`+p.ID+`","action":"on"}`))
			hr.Header.Set("Content-Type", "application/json")
		}
		hr.Host = host
		if rt.frame {
			for k, v := range fromFrame {
				hr.Header.Set(k, v)
			}
		}
		for _, c := range cookies {
			hr.AddCookie(c)
		}
		if key {
			hr.Header.Set("Authorization", "Bearer "+th.Key)
		}
		rec := httptest.NewRecorder()
		th.h.ServeHTTP(rec, hr)
		return rec
	}

	// The owner's routes: a share cookie and the hub's key are nobody.
	for _, rt := range owner {
		if rec := ask(rt, []*http.Cookie{visitor, qVisitor}, true); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with a share cookie and the key: %d, want 401", rt.method, rt.path, rec.Code)
		}
	}
	// A shared page's routes: only that page's cookie, holding its link as it is now.
	wrong := map[string][]*http.Cookie{
		"nothing":                               nil,
		"the owner's session":                   {th.cookie},
		"another page's cookie":                 {qVisitor},
		"another page's link under this name":   {sent(visitor.Name, qToken)},
		"this page's link under another's name": {sent(qVisitor.Name, token)},
		"a made-up token":                       {sent(visitor.Name, token+"x")},
		"an empty cookie":                       {sent(visitor.Name, "")},
	}
	for _, rt := range shared {
		for name, cookies := range wrong {
			rec := ask(rt, cookies, true)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s with %s: %d, want 404", rt.path, name, rec.Code)
			}
			if b := rec.Body.String(); strings.Contains(b, "usePageData") || strings.Contains(b, `"delivery"`) || strings.Contains(b, "page_id") {
				t.Errorf("%s with %s carries the page: %s", rt.path, name, b)
			}
		}
	}
	// Agents' routes: neither cookie.
	for _, rt := range agent {
		if rec := ask(rt, []*http.Cookie{th.cookie, visitor}, false); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with both cookies and no key: %d, want 401", rt.method, rt.path, rec.Code)
		}
	}

	// And with its own cookie, a shared page opens: its data and its sealed frame.
	if rec := th.do(t, req{path: "/shared/signups/data", cookie: visitor}); rec.Code != http.StatusOK {
		t.Errorf("a visitor's data: %d %s", rec.Code, rec.Body.String())
	}
	rec := th.do(t, visitorFrame("signups", p.ID, 1, visitor))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "usePageData") || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("a visitor's frame: %d", rec.Code)
	}
	hashedPolicy(t, rec) // sealed by the same two policies as the owner's
	// The frame keeps its other rules: not in a tab, and only for the current layout.
	direct := visitorFrame("signups", p.ID, 1, visitor)
	direct.headers = map[string]string{"Sec-Fetch-Dest": "document", "Sec-Fetch-Site": "none"}
	if rec := th.do(t, direct); rec.Code != http.StatusForbidden {
		t.Errorf("a visitor's frame opened in a tab: %d", rec.Code)
	}
	if rec := th.do(t, visitorFrame("signups", p.ID, 7, visitor)); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "usePageData") ||
		!strings.Contains(rec.Body.String(), "ui/stale") {
		t.Errorf("a visitor's frame for a layout that isn't current: %d", rec.Code)
	}
	if rec := th.do(t, req{path: "/shared/signups/data", cookie: visitor, host: "rebound.attacker.example:8080"}); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("a visitor's data by another name: %d", rec.Code)
	}
}

// A visitor never sees the sample, and is told the page can't answer.
func TestWhatAVisitorIsShown(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	visitor := th.openLink(t, "signups", th.share(t, "signups", p.ID, "on"))
	var view pages.View
	rec := th.do(t, req{path: "/shared/signups/data", cookie: visitor})
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("a visitor's data: %d %s", rec.Code, rec.Body.String())
	}
	if view.Sample || view.Delivery.Data != nil || !view.Delivery.Waiting || !view.Delivery.ReadOnly || strings.Contains(rec.Body.String(), "42") {
		t.Errorf("before data arrives a visitor waits: %s", rec.Body.String())
	}
	th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", pushed)
	rec = th.do(t, req{path: "/shared/signups/data", cookie: visitor})
	view = pages.View{}
	_ = json.Unmarshal(rec.Body.Bytes(), &view)
	if string(view.Delivery.Data) != `{"n":57}` || view.Delivery.Waiting || !view.Delivery.ReadOnly || view.PageID != p.ID || view.Title != "Test page" {
		t.Errorf("a visitor's data after a push: %s", rec.Body.String())
	}
	// The link's screen asks only whether the cookie was kept.
	if rec := th.do(t, req{method: http.MethodHead, path: "/shared/signups/data", cookie: visitor}); rec.Code != http.StatusOK {
		t.Errorf("asking whether the cookie was kept: %d", rec.Code)
	}
}

// Stopping sharing, or replacing the link, refuses the old link's next request, and ends
// a stream that's open on it at once, with nothing pushed to prompt it: the heartbeat here
// is 25 seconds away.
func TestStoppingSharingClosesWhatIsOpen(t *testing.T) {
	for _, action := range []string{"off", "new"} {
		t.Run(action, func(t *testing.T) {
			th := newHub(t)
			p := th.CreatePage(t, "signups")
			visitor := th.openLink(t, "signups", th.share(t, "signups", p.ID, "on"))
			// The owner is looking at the link too: this browser holds both cookies, and
			// the session keeps nothing open here.
			events, status := th.streamAt(t, "/shared/signups/events", visitor, th.cookie)
			if status != http.StatusOK {
				t.Fatalf("a visitor's stream: %d", status)
			}
			if e := next(t, events); e != `{"page_id":"`+p.ID+`","layout_rev":1}` {
				t.Errorf("the first event: %s", e)
			}
			if rec := th.setShare(t, "signups", p.ID, action); rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", action, rec.Code, rec.Body.String())
			}
			if e := next(t, events); e != "(the stream ended)" {
				t.Errorf("after %q the stream should end, got %s", action, e)
			}
			for _, r := range []req{{path: "/shared/signups/data"}, {path: "/shared/signups/events"}, visitorFrame("signups", p.ID, 1, nil), {path: "/s/signups"}} {
				r.cookie = visitor
				rec := th.do(t, r)
				if strings.HasPrefix(r.path, "/s/") {
					if strings.Contains(rec.Body.String(), "Test page") {
						t.Error("the link's address still shows the page")
					}
				} else if rec.Code != http.StatusNotFound {
					t.Errorf("%s after %q: %d, want 404", r.path, action, rec.Code)
				}
			}
			// Only the link stopped: at the owner's own address that browser still has the page.
			hr := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/p/signups/data", nil)
			hr.Host = host
			hr.AddCookie(th.cookie)
			hr.AddCookie(visitor)
			rec := httptest.NewRecorder()
			th.h.ServeHTTP(rec, hr)
			if rec.Code != http.StatusOK {
				t.Errorf("the owner's own view after %q: %d", action, rec.Code)
			}
		})
	}
}

// A visitor's stream says what the owner's does, and ends when the page is deleted.
func TestAVisitorsStream(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	visitor := th.openLink(t, "signups", th.share(t, "signups", p.ID, "on"))
	events, _ := th.streamAt(t, "/shared/signups/events", visitor)
	next(t, events)
	th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", pushed)
	if e := next(t, events); e != `{"page_id":"`+p.ID+`","layout_rev":1,"data_rev":1}` {
		t.Errorf("after a push: %s", e)
	}
	_ = th.Pages.Delete(t.Context(), "signups", p.ID)
	if e := next(t, events); e != "(the stream ended)" {
		t.Errorf("after the page is deleted: %s", e)
	}
}

// What the owner does on a page reaches no visitor's stream, not even as an early
// heartbeat, while the page waits for data or the owner keeps it hidden, as a new link
// does. Once it's shown every save does, and hiding it again is one more event, so an open
// tab clears what it showed.
func TestAVisitorsStreamAndWhatTheOwnerKeeps(t *testing.T) {
	streamTick = 300 * time.Millisecond
	t.Cleanup(func() { streamTick = 25 * time.Second })
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	visitor := th.openLink(t, "signups", th.share(t, "signups", p.ID, "on"))
	// The visitor's heartbeat is due a streamTick after its last event: the clock starts
	// there, so an early one stands out.
	events, _ := th.streamAt(t, "/shared/signups/events", visitor)
	next(t, events)
	save := func(state string) {
		t.Helper()
		body, _ := json.Marshal(pages.StateIn{ID: p.ID, LayoutRev: 1, State: state})
		rec := th.do(t, req{method: http.MethodPost, path: "/p/signups/state", cookie: th.cookie,
			headers: jsonBody, body: string(body)})
		if rec.Code != http.StatusOK {
			t.Fatalf("a save: %d %s", rec.Code, rec.Body.String())
		}
	}
	stamp := func(data, state int) string {
		e := `{"page_id":"` + p.ID + `","layout_rev":1`
		if data > 0 {
			e += `,"data_rev":` + strconv.Itoa(data)
		}
		if state > 0 {
			e += `,"state_rev":` + strconv.Itoa(state)
		}
		return e + "}"
	}
	// quiet: a save tells the visitor nothing, not even by an early heartbeat.
	quiet := func(why string) {
		t.Helper()
		start := time.Now()
		save(`{"ticks":["` + why + `"]}`)
		if e := next(t, events); e != "tick" || time.Since(start) < 250*time.Millisecond {
			t.Errorf("a visitor %s heard %s after %v, want a tick on time", why, e, time.Since(start))
		}
	}
	// heard: the next event that isn't a heartbeat.
	heard := func() string {
		t.Helper()
		e := next(t, events)
		for e == "tick" {
			e = next(t, events)
		}
		return e
	}

	quiet("of a page that waits for data")
	th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", pushed)
	if e := heard(); e != stamp(1, 0) {
		t.Errorf("a visitor once data arrived: %s", e)
	}
	quiet("of a link that hides the owner's state")

	th.choose(t, "signups", p.ID, true)
	if e := heard(); e != stamp(1, 1) {
		t.Errorf("a visitor once the owner's state is shown: %s", e)
	}
	save(`{"ticks":["oats","milk"]}`)
	if e := heard(); e != stamp(1, 2) {
		t.Errorf("a visitor after a save, shown: %s", e)
	}
	th.choose(t, "signups", p.ID, false)
	if e := heard(); e != stamp(1, 3) {
		t.Errorf("a visitor once it's hidden again: %s", e)
	}
	quiet("once it's hidden again")
}

// A page deleted and made again under its name is another page: the old link's cookie
// opens nothing of it, shared or not.
func TestALinkNeverOpensThePageThatTookItsName(t *testing.T) {
	th := newHub(t)
	old := th.CreatePage(t, "signups")
	oldToken := th.share(t, "signups", old.ID, "on")
	visitor := th.openLink(t, "signups", oldToken)
	_ = th.Pages.Delete(t.Context(), "signups", old.ID)
	now := th.CreatePage(t, "signups")
	th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", pushed)

	check := func(when string) {
		t.Helper()
		for _, c := range []*http.Cookie{visitor, sent("hitokoma_s_"+now.ID, oldToken)} {
			for _, r := range []req{{path: "/shared/signups/data"}, {path: "/shared/signups/events"}, visitorFrame("signups", now.ID, 1, nil)} {
				r.cookie = c
				if rec := th.do(t, r); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "57") {
					t.Errorf("%s, %s with the old link (%s): %d %s", when, r.path, c.Name, rec.Code, rec.Body.String())
				}
			}
			if rec := th.do(t, req{method: http.MethodPost, path: "/s/signups", headers: jsonBody, body: `{"token":"` + oldToken + `"}`}); rec.Code != http.StatusNotFound {
				t.Errorf("%s, handing the old token over: %d", when, rec.Code)
			}
		}
	}
	check("the new page isn't shared")
	th.share(t, "signups", now.ID, "on")
	check("the new page is shared by its own link")
}

// The link's token is the owner's to give out. It's in no log line, no answer to an agent,
// no screen but the owner's dialog, and nothing the sealed page is given or can read.
func TestTheLinksTokenStaysWithTheOwner(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	token := th.share(t, "signups", p.ID, "on")
	visitor := th.openLink(t, "signups", token)
	th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", pushed)

	answers := map[string]*httptest.ResponseRecorder{
		"the owner's page screen":   th.asOwner(t, "/p/signups"),
		"the owner's home":          th.asOwner(t, "/"),
		"the owner's data":          th.asOwner(t, "/p/signups/data"),
		"the owner's frame":         th.do(t, *th.frame(t, "signups", p.ID, 1)),
		"the link's screen":         th.do(t, req{path: "/s/signups"}),
		"a visitor's screen":        th.do(t, req{path: "/s/signups", cookie: visitor}),
		"a visitor's data":          th.do(t, req{path: "/shared/signups/data", cookie: visitor}),
		"a visitor's frame":         th.do(t, visitorFrame("signups", p.ID, 1, visitor)),
		"an agent's page":           th.asAgent(t, http.MethodGet, "/api/v1/pages/signups", ""),
		"an agent's list":           th.asAgent(t, http.MethodGet, "/api/v1/pages", ""),
		"an agent's edit":           th.asAgent(t, http.MethodPatch, "/api/v1/pages/signups", `{"base_revision":1,"title":"Signups"}`),
		"a wrong token's refusal":   th.do(t, req{method: http.MethodPost, path: "/s/signups", headers: jsonBody, body: `{"token":"nope"}`}),
		"a token where a name goes": th.do(t, req{path: "/s/" + token}),
	}
	for name, rec := range answers {
		if rec.Code >= 500 {
			t.Errorf("%s: %d", name, rec.Code)
		}
		if strings.Contains(rec.Body.String(), token) {
			t.Errorf("%s carries the link's token", name)
		}
		for k, v := range rec.Header() {
			if strings.Contains(strings.Join(v, " "), token) {
				t.Errorf("%s carries the link's token in its %s header", name, k)
			}
		}
	}
	if !strings.Contains(answers["an agent's page"].Body.String(), `"shared":true`) {
		t.Error("an agent is told the page is shared")
	}
	if logs := th.logs.String(); strings.Contains(logs, token) {
		t.Errorf("the log carries the link's token:\n%s", logs)
	}
	for _, want := range []string{`"route":"POST /s/{name}"`, `"route":"GET /shared/{name}/data"`, `"route":"POST /p/{name}/share"`} {
		if !strings.Contains(th.logs.String(), want) {
			t.Errorf("the log should contain %s", want)
		}
	}
}
