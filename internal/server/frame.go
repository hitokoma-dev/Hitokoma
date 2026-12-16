package server

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"text/template"

	"github.com/hitokoma-dev/hitokoma/internal/kit"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// The sealed frame. Pages are code written by AI, so each runs where it can show things
// and can't send anything anywhere. Every rule here comes from an attack that worked
// without it; the escape tests in e2e/ run each attack against the hub. Change nothing
// here without them.

// WebRTC, which the CSP doesn't cover, is deleted by the kit's hitokoma module (see
// kit/src/hitokoma.tsx). Prepending the deletion to the page's module didn't work: page
// code could declare its own `window` and shadow the real one.

// text/template, not html/template: the inlined code is ours and escaped for <script>,
// and the CSP's hashes cover exactly the bytes between the tags.
var frameTmpl = template.Must(template.New("frame").Parse(`<!doctype html>
<html lang="en" data-style="{{.Style}}">
<head>
<meta charset="utf-8">
<script type="importmap">{{.ImportMap}}</script>
<link rel="stylesheet" href="{{.Kit}}/fonts.css">
<link rel="stylesheet" href="{{.Styles}}">
<script src="{{.Kit}}/tailwind.js"></script>
<style type="text/tailwindcss">{{.Theme}}</style>
</head>
<body>
<div id="root"></div>
<script type="module">{{.PageJS}}</script>
</body>
</html>`))

// staleJS is all a frame gets when its address names a layout that is no longer the
// page's: it tells the hub's page, which looks again and makes the frame anew. Without
// this, an edit landing between the page's two requests could pair a new layout with data
// checked against the old one.
const staleJS = `parent.postMessage({jsonrpc:"2.0",method:"ui/stale"},"*")`

const staleDoc = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"></head>
<body><script>` + staleJS + `</script></body>
</html>`

// brokenDoc is all a frame gets for a page whose code no longer compiles.
const brokenDoc = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"></head>
<body><p>This page can't be shown until it's updated for this version of Hitokoma.</p></body>
</html>`

// fromHubPage reports whether a request for a frame comes from an iframe on the hub's own
// page. Another port, or another app under the same domain, is "same-site" and would send
// the cookie too. A browser that leaves these headers out, as all do over plain http to
// another machine, is refused: that is why the hub needs https there.
func fromHubPage(r *http.Request) bool {
	return r.Header.Get("Sec-Fetch-Dest") == "iframe" && r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

func (s *server) ownerFrame(w http.ResponseWriter, r *http.Request) {
	if !fromHubPage(r) {
		http.Error(w, "This address only works inside Hitokoma.", http.StatusForbidden)
		return
	}
	if !s.signedIn(r) {
		http.Error(w, "Sign in to see this page.", http.StatusUnauthorized)
		return
	}
	p, err := s.Pages.Page(r.Context(), r.PathValue("name"))
	if err != nil {
		http.Error(w, "Page not found.", http.StatusNotFound)
		return
	}
	s.serveFrame(w, r, p)
}

// serveFrame writes the sealed document for a page the caller may see. The address must
// name the page's hidden id (g) and its layout's revision (r); otherwise the frame is
// stale and says so.
func (s *server) serveFrame(w http.ResponseWriter, r *http.Request, p store.Page) {
	if s.Kit == nil {
		http.Error(w, "This hub was built without the page kit.", http.StatusServiceUnavailable)
		return
	}
	writeFrame(w, r, p, s.Kit, s.PublicURL)
}

// writeFrame writes the sealed document as it is served from the address public: its
// policy, import map and kit addresses all name it. The hub serves it at its own address,
// and the preview (preview.go) at one of its own that exists only inside its browser.
func writeFrame(w http.ResponseWriter, r *http.Request, p store.Page, k *kit.Kit, public string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	// The CSP doesn't cover DNS prefetching; this asks browsers not to.
	h.Set("X-DNS-Prefetch-Control", "off")
	h.Set("Content-Type", "text/html; charset=utf-8")

	kitURL := public + "/kit/" + kit.Version
	q := r.URL.Query()
	// Two policies, and a browser enforces both (see kitScriptsOnly).
	h.Add("Content-Security-Policy", kitScriptsOnly(kitURL))
	if q.Get("g") != p.ID || q.Get("r") != strconv.Itoa(p.LayoutRev) {
		h.Add("Content-Security-Policy", frameCSP(public, kitURL, scriptHash(staleJS)))
		_, _ = w.Write([]byte(staleDoc))
		return
	}
	// A page that no longer compiles with this hub's kit: its old code imports names the
	// kit may not have any more. None of it is served, to a tab opened before the upgrade
	// either; the hub's own page says what's wrong (see pages.Recompile).
	if p.CompileError != "" {
		h.Add("Content-Security-Policy", frameCSP(public, kitURL))
		_, _ = w.Write([]byte(brokenDoc))
		return
	}
	// The style goes into the document as an attribute, so it must be one of a fixed set
	// of words: text/template doesn't escape it. Nothing from the request is written.
	style := p.Style
	if !pages.IsStyle(style) {
		style = pages.Styles[0]
	}
	importMap := k.ImportMap(public)
	pageJS := escapeScript(p.CompiledJS)
	h.Add("Content-Security-Policy", frameCSP(public, kitURL, scriptHash(importMap), scriptHash(pageJS)))
	_ = frameTmpl.Execute(w, map[string]string{
		"ImportMap": importMap,
		"Kit":       kitURL,
		"Theme":     k.Theme(),
		"PageJS":    pageJS,
		"Style":     style,
		"Styles":    k.StylesURL(public),
	})
}

// frameCSP is the policy for the sealed document. The sandbox gives it an opaque origin
// even if someone opens its address directly. It allows forms so a page's own form works
// (its submit event fires, and the page handles it); "form-action 'none'" means a
// submission still goes nowhere, and the hub's page lets its frame load only /frame/.
// Inline scripts are allowed by hash only: a nonce would let page code load modules from
// anywhere (imports inherit it), and page code can read a nonce.
func frameCSP(public, kitURL string, hashes ...string) string {
	kitSrc := kitURL + "/"
	return strings.Join([]string{
		"default-src 'none'",
		"script-src " + strings.Join(hashes, " ") + " " + kitSrc,
		"style-src 'unsafe-inline' " + kitSrc,
		"font-src " + kitSrc,
		"img-src data: blob:",
		"connect-src 'none'",
		"frame-src 'none'",
		"child-src 'none'",
		"worker-src 'none'",
		"object-src 'none'",
		"media-src 'none'",
		"manifest-src 'none'",
		"form-action 'none'",
		"base-uri 'none'",
		"frame-ancestors " + public,
		"sandbox allow-scripts allow-forms",
	}, "; ")
}

// kitScriptsOnly is a second policy beside frameCSP, and it closes a way out the first one
// leaves open. A hash in script-src doesn't only allow an inline script: it also allows a
// script from any address whose integrity attribute carries that hash. A page knows its
// own code's hash, so it could add <script src="https://elsewhere/?…data…" integrity=…>,
// and the browser would send the request before finding the response doesn't match. This
// policy has no hashes, so nothing but the kit's address passes it. It allows inline
// scripts in general; frameCSP still holds those to the two it hashed.
func kitScriptsOnly(kitURL string) string {
	return "script-src 'unsafe-inline' " + kitURL + "/"
}

func scriptHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// closesScript finds what would end a <script> element. HTML reads the tag's name in any
// case.
var closesScript = regexp.MustCompile(`(?i)</(script)`)

// escapeScript keeps code from closing the <script> element it's inlined in. The compiler
// already writes such text escaped; this doesn't rely on it.
func escapeScript(js string) string {
	js = closesScript.ReplaceAllString(js, `<\/$1`)
	return strings.ReplaceAll(js, "<!--", `<\!--`)
}
