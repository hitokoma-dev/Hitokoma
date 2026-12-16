package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/compile"
	"github.com/hitokoma-dev/hitokoma/internal/kit"
	"github.com/hitokoma-dev/hitokoma/internal/look"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// fakeDrawer stands in for the browser in the route's tests.
type fakeDrawer struct {
	calls  int
	during func() // runs while the page is drawn
	err    error  // the drawing's failure, if it fails
}

func (d *fakeDrawer) Ready() error { return nil }

func (d *fakeDrawer) Draw(context.Context, store.Page, pages.View, look.Size, int, int, func() error) (look.Result, error) {
	d.calls++
	if d.during != nil {
		d.during()
	}
	if d.err != nil {
		return look.Result{}, d.err
	}
	return look.Result{Screens: 1, Shots: []look.Shot{{Screen: 1, JPEG: []byte("a jpeg")}}}, nil
}

// turnPreviewOn lets agents see pages on th, drawn by d.
func (th *testHub) turnPreviewOn(t *testing.T, d pages.Drawer) {
	t.Helper()
	th.Pages.PreviewFile = filepath.Join(t.TempDir(), "preview")
	if err := os.WriteFile(th.Pages.PreviewFile, []byte("on\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	th.Pages.Preview = d
}

func TestTheViewRoute(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	rec := th.asAgent(t, http.MethodGet, "/api/v1/pages/signups/view", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "hitokoma preview on") {
		t.Fatalf("switched off: %d %s", rec.Code, rec.Body)
	}

	d := &fakeDrawer{}
	th.turnPreviewOn(t, d)
	rec = th.asAgent(t, http.MethodGet, "/api/v1/pages/signups/view?width=phone&screen=1&screens=2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var out pages.ViewOut
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Width != "phone" || len(out.Images) != 1 || string(out.Images[0].Data) != "a jpeg" || out.Report == "" {
		t.Errorf("got %+v", out)
	}
	for path, want := range map[string]int{
		"/api/v1/pages/signups/view?screen=two":   http.StatusBadRequest,
		"/api/v1/pages/signups/view?width=tablet": http.StatusBadRequest,
		"/api/v1/pages/nothing/view":              http.StatusNotFound,
	} {
		if rec := th.asAgent(t, http.MethodGet, path, ""); rec.Code != want {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}

// The route takes the hub's key alone, and checks it again before answering: drawing takes
// seconds, and a key replaced meanwhile gets nothing.
func TestTheViewRouteTakesTheKeyAlone(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	d := &fakeDrawer{}
	th.turnPreviewOn(t, d)
	visitor := th.openLink(t, "signups", th.share(t, "signups", p.ID, "on"))
	for name, r := range map[string]req{
		"no key":          {path: "/api/v1/pages/signups/view"},
		"a wrong key":     {path: "/api/v1/pages/signups/view", headers: map[string]string{"Authorization": "Bearer hk_wrong"}},
		"the owner":       {path: "/api/v1/pages/signups/view", cookie: th.cookie},
		"a visitor":       {path: "/api/v1/pages/signups/view", cookie: visitor},
		"the owner's key": {path: "/api/v1/pages/signups/view", cookie: th.cookie, headers: map[string]string{"Authorization": "Bearer " + th.cookie.Value}},
	} {
		if rec := th.do(t, r); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if d.calls != 0 {
		t.Errorf("drew %d times for callers without the key", d.calls)
	}

	d.during = func() {
		key, err := th.Store.ReplaceKey(context.Background())
		if err != nil {
			t.Error(err)
		}
		th.Key = key // for the next request; this one came with the old key
	}
	rec := th.asAgent(t, http.MethodGet, "/api/v1/pages/signups/view", "")
	if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "images") {
		t.Errorf("a key replaced while drawing: %d %s", rec.Code, rec.Body)
	}
	// And while a drawing fails: the caller hears about the key, not the drawing.
	d.err = look.ErrTimeout
	drawn := d.calls
	rec = th.asAgent(t, http.MethodGet, "/api/v1/pages/signups/view", "")
	if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "20 seconds") || d.calls != drawn+1 {
		t.Errorf("a key replaced while a drawing failed: %d %s, drawn %d times", rec.Code, rec.Body, d.calls-drawn)
	}
}

// The preview's host page is held to the hub page's rules: its own script and style by
// hash, the sealed frame alone, nothing sent anywhere.
func TestThePreviewsHostPage(t *testing.T) {
	frameURL := previewOrigin + "/frame/p/signups?g=pg_1&r=3"
	v := pages.View{Delivery: pages.Delivery{Data: json.RawMessage(`{"t":"</script><script>alert(1)</script><!--"}`)},
		State: json.RawMessage(`{"a":1}`)}
	a, err := hostPage(frameURL, v)
	if err != nil {
		t.Fatal(err)
	}
	csp := a.Header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src " + scriptHash(hostJS), "style-src " + scriptHash(hostCSS),
		"frame-src " + previewOrigin + "/frame/", "connect-src 'none'", "img-src 'none'", "form-action 'none'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the policy lacks %q: %s", want, csp)
		}
	}
	if a.Header.Get("Referrer-Policy") != "no-referrer" || a.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("headers %v", a.Header)
	}
	body := string(a.Body)
	if strings.Count(body, "<script") != 2 || strings.Count(body, "</script>") != 2 || strings.Contains(body, "<!--") {
		t.Errorf("the data broke out of its element: %s", body)
	}
	if !strings.Contains(body, "<script>"+hostJS+"</script>") || !strings.Contains(body, "<style>"+hostCSS+"</style>") {
		t.Error("the hashed script or style isn't in the page as hashed")
	}
	m := regexp.MustCompile(`(?s)<script type="application/json" id="delivery">(.*?)</script>`).FindStringSubmatch(body)
	var got struct {
		Src      string `json:"src"`
		Delivery struct {
			Data  json.RawMessage `json:"data"`
			State json.RawMessage `json:"state"`
		} `json:"delivery"`
	}
	if len(m) != 2 || json.Unmarshal([]byte(m[1]), &got) != nil {
		t.Fatalf("no delivery in %s", body)
	}
	var data struct{ T string }
	_ = json.Unmarshal(got.Delivery.Data, &data)
	if got.Src != frameURL || data.T != "</script><script>alert(1)</script><!--" || string(got.Delivery.State) != `{"a":1}` {
		t.Errorf("delivered %+v", got)
	}
	// With nothing kept, the state is null, as the hub's page hands it.
	a, _ = hostPage(frameURL, pages.View{})
	if !strings.Contains(string(a.Body), `"state":null`) {
		t.Errorf("no null state: %s", a.Body)
	}
}

// The frame in the preview is the hub's own, written for the preview's address.
func TestThePreviewsFrameIsTheHubs(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	d := &preview{kit: th.Kit}
	frameURL := previewOrigin + "/frame/p/signups?g=" + p.ID + "&r=1"
	a, err := d.frame(p, frameURL)
	if err != nil {
		t.Fatal(err)
	}
	served := th.do(t, *th.frame(t, "signups", p.ID, 1))
	if served.Code != http.StatusOK || a.Status != http.StatusOK {
		t.Fatalf("%d, %d", served.Code, a.Status)
	}
	// The import map names the address, so its hash in the policy differs with it.
	maps := strings.NewReplacer(previewOrigin, testutil.PublicURL,
		scriptHash(th.Kit.ImportMap(previewOrigin)), scriptHash(th.Kit.ImportMap(testutil.PublicURL)))
	swap := maps.Replace
	if swap(string(a.Body)) != served.Body.String() {
		t.Error("the preview's frame isn't the hub's, but for its address")
	}
	if got, want := a.Header.Values("Content-Security-Policy"), served.Header().Values("Content-Security-Policy"); len(got) != 2 ||
		swap(got[0]) != want[0] || swap(got[1]) != want[1] {
		t.Errorf("policies %q, not %q", got, want)
	}
	if strings.Contains(string(a.Body), testutil.PublicURL) {
		t.Error("the live hub's address is in the preview's frame")
	}
}

// realHub is a hub with the real kit, drawing pages in Chrome: skipped where there's none,
// unless HITOKOMA_PREVIEW_TESTS is "required".
func realHub(t *testing.T) *testHub {
	t.Helper()
	r := look.New()
	if err := r.Ready(); err != nil {
		if os.Getenv("HITOKOMA_PREVIEW_TESTS") == "required" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	t.Cleanup(r.Close)
	k, err := kit.Load()
	if err != nil {
		t.Fatalf("the kit: %v (internal/kit/dist is committed: run make kit and commit it)", err)
	}
	th := newHub(t)
	th.Kit = k
	th.Pages.Compiler = compile.New(k.Exports())
	th.Pages.KitHash = pages.Marker(k.Hash())
	th.h = New(Options{Pages: th.Pages, Kit: k, PublicURL: testutil.PublicURL, Log: slog.New(slog.NewJSONHandler(th.logs, nil))})
	th.turnPreviewOn(t, NewPreview(k, r))
	return th
}

func (th *testHub) create(t *testing.T, name, source, sample string) store.Page {
	t.Helper()
	if _, err := th.Pages.Create(t.Context(), pages.CreateIn{
		Name: name, Agent: "test", Title: name, Style: "app", Source: source,
		DataSchema: json.RawMessage(`{"type":"object"}`), SampleData: json.RawMessage(sample),
	}); err != nil {
		t.Fatal(err)
	}
	p, err := th.Store.PageByName(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A real page, drawn in Chrome and answered over HTTP: real JPEGs, of the page with its
// data and what the owner did on it. The page paints its data's colour, and a band in a
// colour that depends on what the owner picked; then both change, and so does the picture.
func TestARealPageIsDrawn(t *testing.T) {
	th := realHub(t)
	p := th.create(t, "painted", `import { usePageData, usePageState } from "hitokoma";
export default function Painted() {
  const data = usePageData<{ colour: string }>();
  const [picked] = usePageState<string>("picked", "nothing");
  return <div style={{ background: data.colour, height: 2000 }}>
    <div style={{ height: 200, background: picked === "oats" ? "#0f0" : "#f00" }} />
  </div>;
}`, `{"colour":"#00f"}`)
	pick := func(what string) {
		t.Helper()
		if _, err := th.Pages.SaveState(t.Context(), "painted", pages.StateIn{ID: p.ID, LayoutRev: 1,
			State: `{"picked":"` + what + `"}`}); err != nil {
			t.Fatal(err)
		}
	}
	view := func(query string) pages.ViewOut {
		t.Helper()
		rec := th.asAgent(t, http.MethodGet, "/api/v1/pages/painted/view?"+query, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		var out pages.ViewOut
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.NotReady || out.Errors != 0 || out.Blocked != 0 || len(out.PageSaid) != 0 {
			t.Fatalf("got %+v", out)
		}
		return out
	}
	// At y (device pixels) on a screen: the colour, as "r", "g", "b", "y" or "?".
	colour := func(img pages.Image, y int) string {
		t.Helper()
		pic, err := jpeg.Decode(bytes.NewReader(img.Data))
		if err != nil {
			t.Fatal(err)
		}
		if b := pic.Bounds(); b.Dx() != 776 || b.Dy() != 1290 {
			t.Errorf("screen %d is %v", img.Screen, b)
		}
		r, g, b, _ := pic.At(388, y).RGBA()
		hi := func(v uint32) bool { return v>>8 > 200 }
		lo := func(v uint32) bool { return v>>8 < 60 }
		switch {
		case hi(r) && lo(g) && lo(b):
			return "r"
		case lo(r) && hi(g) && lo(b):
			return "g"
		case lo(r) && lo(g) && hi(b):
			return "b"
		case hi(r) && hi(g) && lo(b):
			return "y"
		}
		return "?"
	}

	pick("oats")
	out := view("width=phone&screens=2")
	if out.Screens != 4 || len(out.Images) != 2 {
		t.Fatalf("got %d screens, %d pictures", out.Screens, len(out.Images))
	}
	// Screen 1: the band for oats over the data's blue; screen 2: blue alone.
	if got := colour(out.Images[0], 200) + colour(out.Images[0], 1200) + colour(out.Images[1], 200); got != "gbb" {
		t.Errorf("the sample's blue and the band for oats: got %q", got)
	}

	// The control: new data and a new pick are drawn as they are.
	if rec := th.asAgent(t, http.MethodPut, "/api/v1/pages/painted/data", `{"data":{"colour":"#ff0"},"data_as_of":"now"}`); rec.Code != http.StatusOK {
		t.Fatalf("a push: %d %s", rec.Code, rec.Body)
	}
	pick("rye")
	out = view("width=phone")
	if got := colour(out.Images[0], 200) + colour(out.Images[0], 1200); got != "ry" {
		t.Errorf("the data's yellow and the band for rye: got %q", got)
	}
}

// Drawing a page changes nothing: what it keeps, answers and links it asks for on load are
// ignored, and nothing it sends reaches the hub, here a server standing in for it.
func TestDrawingAPageChangesNothing(t *testing.T) {
	th := realHub(t)
	var reached atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hub.Close()
	p := th.create(t, "busy", `import { answer, usePageData, usePageState } from "hitokoma";
import { useEffect } from "react";
export default function Busy() {
  const data = usePageData<{ at: string }>();
  const [kept, keep] = usePageState<string>("kept", "as saved");
  useEffect(() => {
    keep("changed while drawn");
    answer("acknowledge", "x");
    const a = document.createElement("a");
    a.href = "https://example.com/";
    document.body.append(a);
    a.click();
    for (const url of [data.at + "/api/v1/pages", "http://203.0.113.7/"]) {
      fetch(url, { method: "POST", body: "x" }).catch(() => {});
      new Image().src = url;
    }
  }, []);
  return <p>{kept}</p>;
}`, `{"at":"`+hub.URL+`"}`)
	if _, err := th.Pages.SaveState(t.Context(), "busy", pages.StateIn{ID: p.ID, LayoutRev: 1, State: `{"kept":"as saved"}`}); err != nil {
		t.Fatal(err)
	}
	before, _ := th.Pages.Get(t.Context(), "busy")
	chat, _ := th.Pages.ChatOf(t.Context(), "busy", p.ID, 0)

	out, err := th.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "busy"})
	if err != nil {
		t.Fatal(err)
	}
	after, _ := th.Pages.Get(t.Context(), "busy")
	chatAfter, _ := th.Pages.ChatOf(t.Context(), "busy", p.ID, 0)
	if string(after.State) != string(before.State) || after.StateSavedAt != before.StateSavedAt {
		t.Errorf("state %s, was %s", after.State, before.State)
	}
	if len(chatAfter.Messages) != len(chat.Messages) {
		t.Errorf("%d messages, were %d", len(chatAfter.Messages), len(chat.Messages))
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("the page reached the hub %d times", n)
	}
	if out.Blocked == 0 {
		t.Errorf("nothing was refused: %+v", out)
	}
	if strings.Contains(th.logs.String(), "example.com") || strings.Contains(th.logs.String(), "203.0.113.7") {
		t.Errorf("the page's doings reached the log: %s", th.logs)
	}
}

// The host page hands the frame its data once, however often the frame asks.
func TestTheHostPageDeliversOnce(t *testing.T) {
	th := realHub(t)
	th.create(t, "asks", `import { usePageData } from "hitokoma";
import { useEffect } from "react";
export default function Asks() {
  const data = usePageData<{ n: number }>();
  useEffect(() => {
    let got = 0;
    addEventListener("message", (e) => { if (e.data?.method === "ui/data") got++; });
    for (let i = 0; i < 5; i++) parent.postMessage({ jsonrpc: "2.0", method: "ui/ready" }, "*");
    setTimeout(() => console.error("deliveries after asking again: " + got), 200);
  }, []);
  return <p style={{ height: 3000 }}>n is {data.n}</p>;
}`, `{"n":1}`)
	out, err := th.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "asks"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.PageSaid) != 1 || out.PageSaid[0] != "console.error: deliveries after asking again: 0" {
		t.Errorf("the page said %q", out.PageSaid)
	}
}

// A page that loads itself again, once it has its data, isn't pictured without it: the
// frame is given once, so the reload counts as leaving.
func TestAPageThatReloadsIsNotPicturedBlank(t *testing.T) {
	th := realHub(t)
	th.create(t, "again", `import { usePageData } from "hitokoma";
import { useEffect } from "react";
export default function Again() {
  const data = usePageData<{ n: number }>();
  useEffect(() => { location.reload(); }, []);
  return <p>n is {data.n}</p>;
}`, `{"n":1}`)
	_, err := th.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "again"})
	var bad *pages.InputError
	if !errors.As(err, &bad) || !strings.Contains(bad.Msg, "load itself again") {
		t.Errorf("got %v", err)
	}
}
