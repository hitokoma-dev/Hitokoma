package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/guide"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

var fromFrame = map[string]string{"Sec-Fetch-Dest": "iframe", "Sec-Fetch-Site": "same-origin"}

func (th *testHub) guides(t *testing.T) guide.Guides {
	t.Helper()
	return guide.Load([]string{"hitokoma", "hitokoma/blocks"})
}

// frame asks for the owner's frame of a page as the hub's own page does.
func (th *testHub) frame(t *testing.T, name, id string, rev int) *req {
	t.Helper()
	return &req{path: "/frame/p/" + name + "?g=" + id + "&r=" + strconv.Itoa(rev), headers: fromFrame, cookie: th.cookie}
}

var inlineScripts = regexp.MustCompile(`(?s)<script(?: type="[a-z]+")?>(.*?)</script>`)

// hashedPolicy returns the frame's policy that allows its inline scripts by hash, having
// checked the one beside it. A hash also lets through a script from anywhere that carries
// it as its integrity, with the page's data in its address, so a second policy with no
// hashes holds every script request to the kit. A browser enforces both.
func hashedPolicy(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	policies := rec.Header().Values("Content-Security-Policy")
	if len(policies) != 2 {
		t.Fatalf("the frame should send two policies, got %d: %q", len(policies), policies)
	}
	kitOnly, hashed := policies[0], policies[1]
	if kitOnly != "script-src 'unsafe-inline' "+testutil.PublicURL+"/kit/v1/" {
		t.Errorf("the kit-only policy: %q", kitOnly)
	}
	if strings.Contains(kitOnly, "sha256-") || !strings.Contains(hashed, "sha256-") {
		t.Errorf("one policy has the hashes and the other has none: %q", policies)
	}
	for d := range strings.SplitSeq(hashed, ";") {
		if d = strings.TrimSpace(d); strings.HasPrefix(d, "script-src") && strings.Contains(d, "unsafe") {
			t.Errorf("the hashed policy must not allow inline scripts in general: %s", d)
		}
	}
	return hashed
}

func TestTheFrameIsSealed(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	rec := th.do(t, *th.frame(t, "signups", p.ID, 1))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	csp := hashedPolicy(t, rec)
	for _, want := range []string{
		"default-src 'none'", "sandbox allow-scripts", "frame-ancestors " + testutil.PublicURL, "connect-src 'none'",
		"form-action 'none'", "base-uri 'none'", "frame-src 'none'", "script-src 'sha256-", testutil.PublicURL + "/kit/v1/",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("the CSP should contain %q:\n%s", want, csp)
		}
	}
	if strings.Contains(csp, "nonce") {
		t.Error("the frame must not use nonces: imports inherit them")
	}
	// Scripts and forms and nothing else: no downloads, popups, navigation or origin of
	// its own. A form's submission goes nowhere: form-action 'none', above.
	for d := range strings.SplitSeq(csp, ";") {
		if d = strings.TrimSpace(d); strings.HasPrefix(d, "sandbox") && d != "sandbox allow-scripts allow-forms" {
			t.Errorf("the frame's sandbox should allow only scripts and forms, got %q", d)
		}
	}
	h := rec.Header()
	if h.Get("X-DNS-Prefetch-Control") != "off" || h.Get("Cache-Control") != "no-store" ||
		h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing frame headers: %v", h)
	}

	// Every inline script is allowed by its exact hash, and the page's module imports the
	// kit's hitokoma module, which deletes WebRTC before page code runs.
	body := rec.Body.String()
	scripts := inlineScripts.FindAllStringSubmatch(body, -1)
	if len(scripts) != 2 {
		t.Fatalf("want 2 inline scripts (import map, page), got %d", len(scripts))
	}
	for _, s := range scripts {
		if !strings.Contains(csp, scriptHash(s[1])) {
			t.Errorf("the CSP lacks the hash of inline script %.60q", s[1])
		}
	}
	if !strings.Contains(scripts[1][1], `from "hitokoma"`) {
		t.Error(`the page's module should import "hitokoma"`)
	}
	if !strings.Contains(scripts[0][1], `"hitokoma":"`+testutil.PublicURL+`/kit/v1/`) {
		t.Errorf("the import map should use absolute kit addresses: %s", scripts[0][1])
	}
	if !strings.Contains(body, `<html lang="en" data-style="brief">`) {
		t.Error("the document should carry the page's style")
	}
}

func TestTheFrameRefuses(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	ok := th.frame(t, "signups", p.ID, 1)
	cases := map[string]struct {
		change func(*req)
		want   int
	}{
		"opened directly in a tab": {func(r *req) { r.headers = map[string]string{"Sec-Fetch-Dest": "document", "Sec-Fetch-Site": "none"} }, http.StatusForbidden},
		"embedded by another port": {func(r *req) { r.headers = map[string]string{"Sec-Fetch-Dest": "iframe", "Sec-Fetch-Site": "same-site"} }, http.StatusForbidden},
		"embedded by another site": {func(r *req) {
			r.headers = map[string]string{"Sec-Fetch-Dest": "iframe", "Sec-Fetch-Site": "cross-site"}
		}, http.StatusForbidden},
		// A browser sends no fetch metadata over plain http to another machine, which is
		// why the hub needs https there.
		"no fetch metadata": {func(r *req) { r.headers = nil }, http.StatusForbidden},
		"signed out":        {func(r *req) { r.cookie = nil }, http.StatusUnauthorized},
		"the hub's key in place of a session": {func(r *req) {
			r.cookie = nil
			r.headers = map[string]string{"Sec-Fetch-Dest": "iframe", "Sec-Fetch-Site": "same-origin", "Authorization": "Bearer " + th.Key}
		}, http.StatusUnauthorized},
		"a missing page": {func(r *req) { r.path = "/frame/p/nope?g=" + p.ID + "&r=1" }, http.StatusNotFound},
		"another name":   {func(r *req) { r.host = "rebound.attacker.example:8080" }, http.StatusMisdirectedRequest},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := *ok
			tc.change(&r)
			rec := th.do(t, r)
			if rec.Code != tc.want {
				t.Errorf("status %d, want %d", rec.Code, tc.want)
			}
			if strings.Contains(rec.Body.String(), "usePageData") || strings.Contains(rec.Body.String(), "importmap") {
				t.Error("a refused frame carries the page")
			}
		})
	}
}

// A frame whose address names a layout that's no longer the page's, or another page that
// once had the name, gets a sealed notice that says so and none of the page.
func TestAStaleFrameGetsNoPage(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	for name, r := range map[string]*req{
		"an older layout":       th.frame(t, "signups", p.ID, 0),
		"a newer layout":        th.frame(t, "signups", p.ID, 2),
		"another page's id":     th.frame(t, "signups", "pg_another", 1),
		"no id or revision":     {path: "/frame/p/signups", headers: fromFrame, cookie: th.cookie},
		"a revision with words": {path: "/frame/p/signups?g=" + p.ID + "&r=1x", headers: fromFrame, cookie: th.cookie},
	} {
		t.Run(name, func(t *testing.T) {
			rec := th.do(t, *r)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			body, csp := rec.Body.String(), hashedPolicy(t, rec)
			if strings.Contains(body, "usePageData") || strings.Contains(body, "importmap") || strings.Contains(body, "tailwind") {
				t.Error("a stale frame carries the page")
			}
			scripts := inlineScripts.FindAllStringSubmatch(body, -1)
			if len(scripts) != 1 || !strings.Contains(scripts[0][1], `"ui/stale"`) || !strings.Contains(csp, scriptHash(scripts[0][1])) {
				t.Errorf("a stale frame should run one hashed script that says so: %s", body)
			}
			if !strings.Contains(csp, "sandbox allow-scripts") || !strings.Contains(csp, "connect-src 'none'") {
				t.Errorf("a stale frame is sealed like any other: %s", csp)
			}
			// Nothing from the request is written into the document.
			if strings.Contains(body, "pg_another") || strings.Contains(body, "1x") {
				t.Error("the stale document echoes the request")
			}
		})
	}
}

// Code that tries to close its script element can't: the hashes cover what's inlined, and
// the escaping keeps it inside.
func TestEscapeScript(t *testing.T) {
	for in, want := range map[string]string{
		`a</script><script>b`: `a<\/script><script>b`,
		`a</SCRIPT>`:          `a<\/SCRIPT>`, // HTML reads the tag's name in any case
		`a<!--b`:              `a<\!--b`,
		`plain`:               `plain`,
	} {
		if got := escapeScript(in); got != want {
			t.Errorf("escapeScript(%q) = %q, want %q", in, got, want)
		}
	}
}

// A page whose code no longer compiles with this hub's kit: none of that code is served,
// to a tab opened before the upgrade either, and the data route says the page is broken.
func TestABrokenPagesCodeIsNotServed(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	if saved, err := th.Store.SaveRecompiled(t.Context(), p.ID, p.LayoutRev, "", "", `No matching export in "hitokoma" for import "usePageData"`); err != nil || !saved {
		t.Fatalf("marking the page: %v, %v", saved, err)
	}
	now, _ := th.Store.Page(t.Context(), p.ID)
	rec := th.do(t, *th.frame(t, "signups", p.ID, now.LayoutRev))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, "usePageData") || strings.Contains(body, "<script") ||
		!strings.Contains(body, "can't be shown") {
		t.Errorf("the frame of a page that no longer compiles: %d %s", rec.Code, body)
	}
	if csp := strings.Join(rec.Header().Values("Content-Security-Policy"), " | "); !strings.Contains(csp, "sandbox allow-scripts") || strings.Contains(csp, "sha256-") {
		t.Errorf("it's sealed like any frame, with no script allowed: %s", csp)
	}
	var view pages.View
	_ = json.Unmarshal(th.asOwner(t, "/p/signups/data").Body.Bytes(), &view)
	if !view.Broken || !strings.Contains(view.CompileError, "usePageData") {
		t.Errorf("the owner's view: %+v", view)
	}
}
