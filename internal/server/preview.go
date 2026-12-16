package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/hitokoma-dev/hitokoma/internal/kit"
	"github.com/hitokoma-dev/hitokoma/internal/look"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// The preview: view_page draws a page in a browser on the hub's machine (internal/look).
// The page runs in the sealed frame, written by the same code as the hub's (writeFrame),
// inside a page of the preview's own that stands in for the hub's page and does only what
// it must: it hands the frame the owner's view once, and nothing else.

// previewOrigin is where the preview's browser is told the page lives. A .invalid name
// never resolves (RFC 2606), and every request the browser makes is answered by the hub
// (look.Job.Serve) or fails, so nothing at this address exists outside one render, and the
// live hub's address appears nowhere in it.
const previewOrigin = "http://preview.hitokoma.invalid"

const previewHost = previewOrigin + "/preview"

// The host page's style and script, allowed by their hashes and nothing else.
const (
	hostCSS = `html,body{margin:0;height:100%;overflow:hidden;background:#fff}` +
		`iframe{display:block;border:0;width:100%;height:100%;background:#fff}`

	// It reads what to load and deliver from the JSON beside it, makes the one sealed
	// frame, and answers that frame's first "ui/ready" with its data: once, to that frame.
	// Everything else the frame asks (to save its state, send an answer, open a link) is
	// ignored. A frame that has loaded a second document went somewhere it wasn't sent,
	// and gets nothing.
	hostJS = `(() => {
  const { src, delivery } = JSON.parse(document.getElementById("delivery").textContent);
  const frame = document.createElement("iframe");
  frame.title = "page";
  frame.setAttribute("sandbox", "allow-scripts allow-forms");
  let loads = 0;
  let given = false;
  frame.addEventListener("load", () => {
    loads += 1;
    if (loads > 1) document.documentElement.dataset.strayed = "1";
  });
  addEventListener("message", (event) => {
    if (given || loads > 1 || event.source !== frame.contentWindow) return;
    const msg = event.data;
    if (msg?.jsonrpc !== "2.0" || msg.method !== "ui/ready") return;
    given = true;
    frame.contentWindow.postMessage({ jsonrpc: "2.0", method: "ui/data", params: delivery }, "*");
    document.documentElement.dataset.delivered = "1";
  });
  // The address first: a frame put in the page without one loads an empty document,
  // which would count as a first load.
  frame.src = src;
  document.body.append(frame);
})();`

	// hostReady is true in the host page once the frame has its data.
	hostReady = `document.documentElement.dataset.delivered === "1"`
)

// hostCSP holds the host page to the hub page's rules: it runs its own script alone, may
// frame only the sealed frame, and sends nothing anywhere.
var hostCSP = strings.Join([]string{
	"default-src 'none'",
	"script-src " + scriptHash(hostJS),
	"style-src " + scriptHash(hostCSS),
	"frame-src " + previewOrigin + "/frame/",
	"connect-src 'none'",
	"img-src 'none'",
	"form-action 'none'",
	"base-uri 'none'",
	"frame-ancestors 'none'",
}, "; ")

// NewPreview returns what draws pages for view_page with r, in frames made with k.
func NewPreview(k *kit.Kit, r *look.Renderer) pages.Drawer { return &preview{kit: k, r: r} }

type preview struct {
	kit *kit.Kit
	r   *look.Renderer
}

func (d *preview) Ready() error {
	if d.kit == nil {
		return errors.New("this hub was built without the page kit")
	}
	return d.r.Ready()
}

// Draw draws page p as its owner sees it now (v). The browser is given three things: the
// host page, this one layout's frame, and the kit's files. Anything else it asks for fails.
func (d *preview) Draw(ctx context.Context, p store.Page, v pages.View, size look.Size, first, count int, allowed func() error) (look.Result, error) {
	frameURL := previewOrigin + "/frame/p/" + p.Name + "?g=" + url.QueryEscape(p.ID) + "&r=" + strconv.Itoa(p.LayoutRev)
	frame, err := d.frame(p, frameURL)
	if err != nil {
		return look.Result{}, err
	}
	host, err := hostPage(frameURL, v)
	if err != nil {
		return look.Result{}, err
	}
	kitFiles := d.kit.Handler()
	kitAt := previewOrigin + "/kit/" + kit.Version + "/"
	// The host page and the frame are each given once: a page that loads itself again
	// would be pictured without its data, so that counts as leaving (look.ErrLeft).
	var hostGiven, frameGiven atomic.Bool
	serve := func(u string) (look.Answer, bool) {
		switch {
		case u == previewHost && hostGiven.CompareAndSwap(false, true):
			return host, true
		case u == frameURL && frameGiven.CompareAndSwap(false, true):
			return frame, true
		case strings.HasPrefix(u, kitAt):
			return kitFile(kitFiles, u)
		}
		return look.Answer{}, false
	}
	return d.r.Render(ctx, look.Job{
		Open: previewHost, Serve: serve, Ready: hostReady, Size: size, First: first, Count: count, Allowed: allowed,
	})
}

// frame is the sealed document as the hub would serve it, written for the preview's address.
func (d *preview) frame(p store.Page, frameURL string) (look.Answer, error) {
	u, err := url.Parse(frameURL)
	if err != nil {
		return look.Answer{}, err
	}
	rec := httptest.NewRecorder()
	writeFrame(rec, &http.Request{Method: http.MethodGet, URL: u, Header: http.Header{}}, p, d.kit, previewOrigin)
	return look.Answer{Status: rec.Code, Header: rec.Header().Clone(), Body: rec.Body.Bytes()}, nil
}

// kitFile answers a request for one of the kit's files, and only for one that exists.
func kitFile(files http.Handler, u string) (look.Answer, bool) {
	parsed, err := url.Parse(u)
	if err != nil || parsed.RawQuery != "" || parsed.Fragment != "" || strings.Contains(parsed.Path, "..") {
		return look.Answer{}, false
	}
	rec := httptest.NewRecorder()
	files.ServeHTTP(rec, &http.Request{Method: http.MethodGet, URL: &url.URL{Path: parsed.Path}, Header: http.Header{}})
	if rec.Code != http.StatusOK {
		return look.Answer{}, false
	}
	return look.Answer{Status: http.StatusOK, Header: rec.Header().Clone(), Body: rec.Body.Bytes()}, true
}

// hostPage is the page that holds the sealed frame, with what it hands the frame: the
// data and the state, as the hub's own page hands them (frame.js, firstDelivery).
func hostPage(frameURL string, v pages.View) (look.Answer, error) {
	first := struct {
		pages.Delivery
		State json.RawMessage `json:"state"` // null when there's none
	}{v.Delivery, v.State}
	b, err := json.Marshal(struct {
		Src      string `json:"src"`
		Delivery any    `json:"delivery"`
	}{frameURL, first})
	if err != nil {
		return look.Answer{}, err
	}
	// json.Marshal writes <, > and & as escapes, so nothing in it can end the element.
	if bytes.ContainsAny(b, "<>&") {
		return look.Answer{}, errors.New("the delivery couldn't be written into the preview's page")
	}
	doc := `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>` + hostCSS + `</style>
</head>
<body>
<script type="application/json" id="delivery">` + string(b) + `</script>
<script>` + hostJS + `</script>
</body>
</html>`
	h := http.Header{}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", hostCSP)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-DNS-Prefetch-Control", "off")
	h.Set("Cache-Control", "no-store")
	return look.Answer{Status: http.StatusOK, Header: h, Body: []byte(doc)}, nil
}
