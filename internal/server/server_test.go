package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

var quiet = slog.New(slog.DiscardHandler)

// host is the test hub's public host.
const host = "127.0.0.1:8080"

// testHub is a hub and its handler, with the owner signed in.
type testHub struct {
	*testutil.Hub
	h      http.Handler
	cookie *http.Cookie // the owner's session
	logs   *logBuffer
}

// logBuffer collects the hub's log. A request still being served, such as an open stream,
// writes to it while a test reads.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newHub(t *testing.T) *testHub {
	t.Helper()
	hub := testutil.New(t)
	logs := &logBuffer{}
	th := &testHub{Hub: hub, logs: logs}
	th.h = New(Options{Log: slog.New(slog.NewJSONHandler(logs, nil)), Pages: hub.Pages, Kit: hub.Kit, PublicURL: testutil.PublicURL})
	link, err := hub.Store.NewSignInLink(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	session, err := hub.Store.SignIn(t.Context(), link, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	th.cookie = &http.Cookie{Name: "hitokoma", Value: session} //nolint:gosec // sent by a test, not set in a browser
	return th
}

// req is one request to the hub.
type req struct {
	method, path string
	headers      map[string]string
	body         string
	cookie       *http.Cookie
	host         string // the hub's public host unless set
}

func (th *testHub) do(t *testing.T, r req) *httptest.ResponseRecorder {
	t.Helper()
	if r.method == "" {
		r.method = http.MethodGet
	}
	var body io.Reader
	if r.body != "" {
		body = strings.NewReader(r.body)
	}
	hr := httptest.NewRequestWithContext(t.Context(), r.method, r.path, body)
	hr.Host = host
	if r.host != "" {
		hr.Host = r.host
	}
	for k, v := range r.headers {
		hr.Header.Set(k, v)
	}
	if r.cookie != nil {
		hr.AddCookie(r.cookie)
	}
	rec := httptest.NewRecorder()
	th.h.ServeHTTP(rec, hr)
	return rec
}

// with is the same hub, signed in the same way, behind another handler.
func (th *testHub) with(h http.Handler) *testHub {
	other := *th
	other.h = h
	return &other
}

// asOwner is a GET with the owner's session.
func (th *testHub) asOwner(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	return th.do(t, req{path: path, cookie: th.cookie})
}

// asAgent is a request with the hub's key, and JSON when there's a body.
func (th *testHub) asAgent(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	h := map[string]string{"Authorization": "Bearer " + th.Key}
	if body != "" {
		h["Content-Type"] = "application/json"
	}
	return th.do(t, req{method: method, path: path, headers: h, body: body})
}

func createBody(t *testing.T, name string) string {
	t.Helper()
	var schema, sample any
	_ = json.Unmarshal([]byte(testutil.StyledSchema), &schema)
	_ = json.Unmarshal([]byte(testutil.StyledSample), &sample)
	b, err := json.Marshal(map[string]any{
		"name": name, "agent": "growth-bot", "title": "Weekly signups", "style": "brief",
		"source": testutil.StyledSource, "data_schema": schema, "sample_data": sample,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHealthz(t *testing.T) {
	th := newHub(t)
	rec := th.do(t, req{path: "/healthz", host: "anything.example"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Errorf("status %d: %s", rec.Code, rec.Body.String())
	}
}

// Every screen carries the headers that keep the sealed frame sealed from the outside in.
func TestScreensCarryTheirSecurityHeaders(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	for _, path := range []string{"/", "/p/signups", "/p/nope", "/signin", "/nothing/here", "/s/signups"} {
		rec := th.asOwner(t, path)
		h := rec.Header()
		csp := h.Get("Content-Security-Policy")
		for _, want := range []string{
			"default-src 'self'", "script-src 'self'", "style-src 'self'",
			"frame-src " + testutil.PublicURL + "/frame/", "frame-ancestors 'none'", "base-uri 'none'", "object-src 'none'",
		} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: the CSP should contain %q: %s", path, want, csp)
			}
		}
		if strings.Contains(csp, "unsafe") {
			t.Errorf("%s: the hub's own CSP allows nothing unsafe: %s", path, csp)
		}
		if h.Get("Cross-Origin-Opener-Policy") != "same-origin" || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: missing headers: %v", path, h)
		}
	}
}

// The screens have no inline scripts, styles or handlers: the CSP would block them.
func TestScreensHaveNothingInline(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	inline := regexp.MustCompile(`(?i)<script(?:\s+type="module")?>|<style|\sstyle="|\son[a-z]+="`)
	for _, path := range []string{"/", "/p/signups", "/p/nope", "/signin", "/s/signups"} {
		body := th.asOwner(t, path).Body.String()
		if found := inline.FindString(body); found != "" {
			t.Errorf("%s has %q inline", path, found)
		}
		if !strings.Contains(body, `href="/static/`) {
			t.Errorf("%s doesn't load the hub's stylesheet", path)
		}
	}
}

// Browsers are answered only under the hub's public name, and never redirected to it: the
// address may carry a link's secret. This machine's two names for itself are the exception.
func TestTheHubAnswersBrowsersUnderOneName(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	for _, path := range []string{"/", "/p/signups", "/p/signups/data", "/frame/p/signups", "/signin"} {
		rec := th.do(t, req{path: path, cookie: th.cookie, host: "rebound.attacker.example:8080"})
		if rec.Code != http.StatusMisdirectedRequest || rec.Header().Get("Location") != "" {
			t.Errorf("%s by another name: status %d, Location %q", path, rec.Code, rec.Header().Get("Location"))
		}
		if strings.Contains(rec.Body.String(), "42") || !strings.Contains(rec.Body.String(), "-public-url") {
			t.Errorf("%s by another name should say what to fix and nothing else: %s", path, rec.Body.String())
		}
	}
	rec := th.do(t, req{path: "/p/signups?x=1", host: "localhost:8080"})
	if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != testutil.PublicURL+"/p/signups?x=1" {
		t.Errorf("localhost for 127.0.0.1: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	// Another port on this machine is another program, and a POST is never replayed.
	if rec := th.do(t, req{path: "/", host: "localhost:9999"}); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("another port: status %d", rec.Code)
	}
	if rec := th.do(t, req{method: http.MethodPost, path: "/signout", host: "localhost:8080"}); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("a POST by the other name: status %d", rec.Code)
	}
}

func TestHomeAndPageScreens(t *testing.T) {
	th := newHub(t)
	first := th.asOwner(t, "/").Body.String()
	// Connecting an assistant takes no key: the screen doesn't ask for one to be pasted.
	if strings.Contains(first, "Bearer") {
		t.Error("the first screen shouldn't tell anyone to paste a key")
	}
	for _, want := range []string{"No pages yet", "claude mcp add -s user hitokoma -- hitokoma mcp", "codex mcp add hitokoma -- hitokoma mcp", "-public-url"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first screen should contain %q", want)
		}
	}
	// The test hub's address is on its machine only: another machine is told what it
	// needs, never given that address.
	if strings.Contains(first, testutil.PublicURL+"/mcp") {
		t.Error("a hub on this machine only shouldn't give its address for another machine")
	}
	public := New(Options{Log: slog.New(slog.DiscardHandler), Pages: th.Pages, Kit: th.Kit, PublicURL: "https://pages.example.com"})
	// The session cookie's name over https.
	session := &http.Cookie{Name: "__Host-hitokoma", Value: th.cookie.Value, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	rec := th.with(public).do(t, req{path: "/", cookie: session, host: "pages.example.com"})
	if body := rec.Body.String(); !strings.Contains(body, "https://pages.example.com/mcp") || strings.Contains(body, "-public-url") {
		t.Errorf("a public hub's first screen should give its /mcp address: %d %s", rec.Code, body)
	}
	if strings.Contains(first, th.Key) {
		t.Error("the key is never shown on a screen")
	}
	// The hub says how this program is named: from a checkout it isn't on PATH.
	from := "/home/me/Hitokoma/bin/hitokoma mcp"
	checkout := New(Options{Log: slog.New(slog.DiscardHandler), Pages: th.Pages, Kit: th.Kit, PublicURL: testutil.PublicURL, MCPCommand: from})
	got := th.with(checkout).asOwner(t, "/").Body.String()
	if strings.Contains(got, "hitokoma setup") {
		t.Error("a hub in a container has no setup to offer")
	}
	installed := New(Options{Log: slog.New(slog.DiscardHandler), Pages: th.Pages, Kit: th.Kit, PublicURL: testutil.PublicURL, SetupCommand: "hitokoma setup"})
	if got := th.with(installed).asOwner(t, "/").Body.String(); !strings.Contains(got, ">hitokoma setup</code>") || strings.Contains(got, "mcp add") {
		t.Error("the first screen should give setup alone when the hub can offer it")
	}
	for _, want := range []string{"claude mcp add -s user hitokoma -- " + from, "codex mcp add hitokoma -- " + from} {
		if !strings.Contains(got, want) {
			t.Errorf("the first screen should show the hub's own connect line %q", want)
		}
	}

	if rec := th.asAgent(t, http.MethodPost, "/api/v1/pages", createBody(t, "signups")); rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	home := th.asOwner(t, "/").Body.String()
	// The name is the page's address, and tells two pages with one title apart, on the
	// card and in what the search box looks through.
	for _, want := range []string{`href="/p/signups"`, `<span class="card-name">signups</span>`, `data-find="weekly signups signups growth-bot`,
		"Weekly signups", "growth-bot", "42 people signed up this week", "showing its sample", "1 page"} {
		if !strings.Contains(home, want) {
			t.Errorf("home should contain %q", want)
		}
	}
	page := th.asOwner(t, "/p/signups")
	if page.Code != http.StatusOK {
		t.Fatalf("the page: %d", page.Code)
	}
	for _, want := range []string{"<h1>Weekly signups</h1>", "Made by AI · growth-bot", `data-name="signups"`, "Sign out"} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("the page should contain %q", want)
		}
	}
	if rec := th.asOwner(t, "/p/nope"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Page not found") {
		t.Errorf("a missing page: %d", rec.Code)
	}
}

// What a page's name and title hold is text on the hub's screens, never markup.
func TestScreensEscapeWhatAgentsSend(t *testing.T) {
	th := newHub(t)
	var schema, sample any
	_ = json.Unmarshal([]byte(testutil.StyledSchema), &schema)
	_ = json.Unmarshal([]byte(`{"headline":"<img src=x onerror=alert(1)>","n":1}`), &sample)
	body, _ := json.Marshal(map[string]any{
		"name": "x", "agent": `<script>alert(1)</script>`, "title": `"><script>alert(2)</script>`, "style": "brief",
		"source": testutil.StyledSource, "data_schema": schema, "sample_data": sample,
	})
	if rec := th.asAgent(t, http.MethodPost, "/api/v1/pages", string(body)); rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/", "/p/x"} {
		got := th.asOwner(t, path).Body.String()
		if strings.Contains(got, "<script>alert") || strings.Contains(got, "<img src=x") {
			t.Errorf("%s shows an agent's text as markup", path)
		}
	}
}

func TestOwnerData(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	rec := th.asOwner(t, "/p/signups/data")
	var view pages.View
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if view.PageID != p.ID || view.LayoutRev != 1 || !view.Sample || string(view.Delivery.Data) != testutil.PageSample {
		t.Errorf("the owner's data: %+v", view)
	}
	if rec := th.do(t, req{path: "/p/signups/data"}); rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "42") {
		t.Errorf("signed out: %d %s", rec.Code, rec.Body.String())
	}
	if rec := th.asOwner(t, "/p/nope/data"); rec.Code != http.StatusNotFound {
		t.Errorf("a missing page: %d", rec.Code)
	}
}

func TestStaticFiles(t *testing.T) {
	th := newHub(t)
	home := th.asOwner(t, "/").Body.String()
	css := regexp.MustCompile(`href="(/static/[0-9a-f]{12}/hub\.css)"`).FindStringSubmatch(home)
	if css == nil {
		t.Fatal("home doesn't link the stylesheet under a build name")
	}
	base := strings.TrimSuffix(css[1], "hub.css")
	for file, typ := range map[string]string{
		"hub.css": "text/css; charset=utf-8", "js/page.js": "text/javascript; charset=utf-8",
		"logo.svg": "image/svg+xml", "fonts/m-plus-1-code-400.woff2": "font/woff2",
	} {
		rec := th.do(t, req{path: base + file, host: "anything.example"})
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != typ {
			t.Errorf("%s: status %d, type %q", file, rec.Code, rec.Header().Get("Content-Type"))
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s under the current build should be cached for good", file)
		}
	}
	// An old build's address still answers, uncached, so a page from before an upgrade
	// keeps working; nothing outside the static files is served.
	if rec := th.do(t, req{path: "/static/000000000000/hub.css"}); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("an old build: status %d, cache %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	for _, path := range []string{base + "nope.css", "/static/hub.css", base + "js/", base + "fonts/"} {
		if rec := th.do(t, req{path: path}); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
	}
	// A path that climbs out is straightened by the router and then finds nothing.
	if rec := th.do(t, req{path: base + "../ui.go"}); rec.Code == http.StatusOK {
		t.Errorf("a path out of the static files was served: %s", rec.Body.String())
	}
}

// A browser that leaves before its answer (a reload, a closed tab) isn't an error.
func TestACallerWhoLeftIsNotAnError(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, path := range []string{"/p/signups/data", "/shared/signups/data", "/p/signups/share?id=x"} {
		hr := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		hr.Host = host
		hr.AddCookie(th.cookie)
		th.h.ServeHTTP(httptest.NewRecorder(), hr)
	}
	if logs := th.logs.String(); strings.Contains(logs, `"level":"ERROR"`) {
		t.Errorf("a caller who left was logged as an error:\n%s", logs)
	}
}

// The log names routes, never addresses: a sign-in link's token rides in its address.
func TestTheLogNeverCarriesASecret(t *testing.T) {
	th := newHub(t)
	link, _ := th.Store.NewSignInLink(t.Context(), time.Minute)
	th.do(t, req{path: "/signin"})
	th.do(t, req{method: http.MethodPost, path: "/signin", body: "t=" + link,
		headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}})
	th.asAgent(t, http.MethodGet, "/api/v1/pages", "")
	th.asOwner(t, "/p/"+link) // a secret pasted where a page's name goes
	out := th.logs.String()
	for _, secret := range []string{link, th.Key, th.cookie.Value} {
		if strings.Contains(out, secret) {
			t.Errorf("the log carries a secret:\n%s", out)
		}
	}
	for _, want := range []string{`"route":"GET /signin"`, `"route":"POST /signin"`, `"route":"GET /api/v1/pages"`, `"route":"GET /p/{name}"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the log should contain %s", want)
		}
	}
}
