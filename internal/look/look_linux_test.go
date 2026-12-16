package look

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The tests that start Chrome skip where there's none, unless HITOKOMA_PREVIEW_TESTS is
// "required", as in CI, where a missing browser fails them.

const origin = "http://preview.hitokoma.invalid"

var html = http.Header{"Content-Type": {"text/html; charset=utf-8"}}

// renderer is a Renderer for one test, closed when it ends. Its browsers' profiles are made
// in a folder of the test's own, so left reports any of them left running.
func renderer(t *testing.T) *Renderer {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "lk") // a long name would be passed over (tempBase)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	t.Setenv("TMPDIR", short)
	r := New()
	if err := r.Ready(); err != nil {
		if os.Getenv("HITOKOMA_PREVIEW_TESTS") == "required" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	t.Cleanup(func() {
		r.Close()
		if pids := left(t); len(pids) > 0 {
			t.Errorf("Chrome left running: %v", pids)
		}
	})
	return r
}

// left lists the processes still running from this test's browsers: every one of them
// has its profile as HOME, which each process inherits.
func left(t *testing.T) []int {
	t.Helper()
	home := []byte("HOME=" + filepath.Join(tempBase(), "hitokoma-look-"))
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		env, err := os.ReadFile(filepath.Join("/proc", e.Name(), "environ"))
		if err != nil {
			continue
		}
		for _, v := range bytes.Split(env, []byte{0}) {
			if bytes.HasPrefix(v, home) {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}

// site serves a host page holding one sandboxed frame, and the frame's document. The host
// is ready once the frame posts "ready".
func site(frame string) func(string) (Answer, bool) {
	return func(url string) (Answer, bool) {
		switch url {
		case origin + "/host":
			return Answer{200, html, []byte(`<!doctype html><html><head>
<meta name="viewport" content="width=device-width, initial-scale=1"><link rel="icon" href="data:,"><style>
html,body{margin:0;height:100%;overflow:hidden}iframe{border:0;display:block;width:100%;height:100%}
</style></head><body><iframe sandbox="allow-scripts allow-forms" src="` + origin + `/frame"></iframe><script>
addEventListener("message", (e) => { if (e.data === "ready") document.documentElement.dataset.ready = "1"; });
// The frame loading a second time: it went somewhere, or tried to.
let loads = 0;
document.querySelector("iframe").addEventListener("load", () => {
  if (++loads > 1) document.documentElement.dataset.left = "1";
});
</script></body></html>`)}, true
		case origin + "/frame":
			return Answer{200, html, []byte(frame)}, true
		}
		return Answer{}, false
	}
}

const ready = `document.documentElement.dataset.ready === "1"`

// triedToLeave is a Ready script that waits for the frame to have tried to leave.
const triedToLeave = `document.documentElement.dataset.left === "1"`

func job(frame string, size string, first, count int) Job {
	return Job{Open: origin + "/host", Serve: site(frame), Ready: ready, Size: Sizes[size], First: first, Count: count}
}

// colour is the colour at a point of a picture, as a name the tests use.
func colour(t *testing.T, shot Shot, x, y int) string {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(shot.JPEG))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := img.At(x, y).RGBA()
	r, g, b = r>>8, g>>8, b>>8
	switch {
	case r > 200 && g < 60 && b < 60:
		return "red"
	case b > 200 && r < 60 && g < 60:
		return "blue"
	case g > 100 && r < 60 && b < 60:
		return "green"
	}
	return "other"
}

func size(t *testing.T, shot Shot) image.Point {
	t.Helper()
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(shot.JPEG))
	if err != nil {
		t.Fatal(err)
	}
	return image.Pt(cfg.Width, cfg.Height)
}

// bands is a frame of three bands: a screen of red, a screen of blue, then a little green.
const bands = `<!doctype html><body style="margin:0">
<div style="height:645px;background:#f00"></div><div style="height:645px;background:#00f"></div>
<div style="height:100px;background:#0a0"></div>
<script>parent.postMessage("ready", "*");</script></body>`

func TestARenderPicturesTheScreensAskedFor(t *testing.T) {
	r := renderer(t)
	res, err := r.Render(t.Context(), job(bands, "phone", 1, 3))
	if err != nil {
		t.Fatal(err)
	}
	if res.Screens != 3 || len(res.Shots) != 3 || res.WiderBy != 0 || res.NotReady || res.Errors != 0 {
		t.Fatalf("got %+v", res)
	}
	// A phone's frame is 388 by 645 CSS pixels, pictured at twice that.
	for i, want := range []string{"red", "blue"} {
		if got := size(t, res.Shots[i]); got != image.Pt(776, 1290) {
			t.Errorf("screen %d is %v", i+1, got)
		}
		if got := colour(t, res.Shots[i], 388, 645); got != want {
			t.Errorf("screen %d is %s in the middle, not %s", i+1, got, want)
		}
	}
	// The last screen ends where the page does.
	if got := colour(t, res.Shots[2], 388, 1250); got != "green" {
		t.Errorf("the last screen ends in %s, not green", got)
	}

	// A later screen alone, at a desktop's width, which is pictured as it is.
	res, err = r.Render(t.Context(), job(bands, "desktop", 2, 1))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Shots) != 1 || res.Shots[0].Screen != 2 || res.Screens != 3 {
		t.Fatalf("got %+v", res)
	}
	if got := size(t, res.Shots[0]); got != image.Pt(1238, 628) {
		t.Errorf("a desktop screen is %v", got)
	}
	// Past the end: nothing pictured, and the page's height said.
	res, err = r.Render(t.Context(), job(bands, "phone", 4, 1))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Shots) != 0 || res.Screens != 3 {
		t.Fatalf("got %+v", res)
	}
}

func TestARenderSaysWhatThePageDid(t *testing.T) {
	r := renderer(t)
	res, err := r.Render(t.Context(), job(`<!doctype html><body style="margin:0">
<div style="width:500px;height:10px"></div>
<script>
parent.postMessage("ready", "*");
console.error("boom", 42);
console.warn("careful");
console.log("not kept");
fetch("http://example.com/x").catch(() => {});
setTimeout(() => { throw new Error("thrown\nover lines"); }, 0);
</script></body>`, "phone", 1, 1))
	if err != nil {
		t.Fatal(err)
	}
	if res.WiderBy != 112 {
		t.Errorf("wider by %d, not 112", res.WiderBy)
	}
	if res.Errors != 2 || res.Blocked != 1 {
		t.Errorf("errors %d, blocked %d: %q", res.Errors, res.Blocked, res.Messages)
	}
	said := strings.Join(res.Messages, "\n")
	for _, want := range []string{"console.error: boom 42", "console.warn: careful", "threw: Error: thrown over lines"} {
		if !strings.Contains(said, want) {
			t.Errorf("missing %q in %q", want, res.Messages)
		}
	}
	if strings.Contains(said, "not kept") {
		t.Errorf("an ordinary log was kept: %q", res.Messages)
	}

	// A page that never says it's ready is pictured as it is, and that's said.
	defer func(d time.Duration) { readyWithin = d }(readyWithin)
	readyWithin = time.Second
	res, err = r.Render(t.Context(), job(`<!doctype html><body>silent</body>`, "phone", 1, 1))
	if err != nil {
		t.Fatal(err)
	}
	if !res.NotReady || len(res.Shots) != 1 {
		t.Errorf("got %+v", res)
	}
}

func TestAPageThatLeavesItsFrameIsSaidToHave(t *testing.T) {
	r := renderer(t)
	_, err := r.Render(t.Context(), job(`<!doctype html><body><script>
parent.postMessage("ready", "*"); location.href = "http://elsewhere.test/";</script></body>`, "phone", 1, 1))
	if !errors.Is(err, ErrLeft) {
		t.Errorf("got %v", err)
	}
}

// What a page says is trimmed: each line, and all of them together.
func TestWhatAPageSaysIsTrimmed(t *testing.T) {
	r := renderer(t)
	res, err := r.Render(t.Context(), job(`<!doctype html><body><script>
parent.postMessage("ready", "*");
for (let i = 0; i < 50; i++) console.error("x".repeat(1000) + i);
</script></body>`, "phone", 1, 1))
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors != 50 {
		t.Errorf("counted %d errors, not 50", res.Errors)
	}
	total := 0
	for _, m := range res.Messages[:len(res.Messages)-1] {
		if len(m) > maxMessage1+len("…") {
			t.Errorf("a line of %d bytes", len(m))
		}
		total += len(m)
	}
	if total > maxMessages || res.Messages[len(res.Messages)-1] != "(more, left out)" {
		t.Errorf("%d bytes, ending %q", total, res.Messages[len(res.Messages)-1])
	}
}

// Each render has its own browser: what one page shows or says never reaches another's
// result, and stopping one leaves the other alone.
func TestRendersShareNothing(t *testing.T) {
	r := renderer(t)
	page := func(c, marker string) string {
		return `<!doctype html><body style="margin:0;background:` + c + `"><script>
parent.postMessage("ready", "*"); console.error("` + marker + `");</script></body>`
	}
	type got struct {
		res Result
		err error
	}
	draw := func(ctx context.Context, frame string) <-chan got {
		ch := make(chan got, 1)
		go func() {
			res, err := r.Render(ctx, job(frame, "phone", 1, 1))
			ch <- got{res, err}
		}()
		return ch
	}
	check := func(g got, c, marker string) {
		t.Helper()
		if g.err != nil {
			t.Fatal(g.err)
		}
		if len(g.res.Shots) != 1 || colour(t, g.res.Shots[0], 388, 645) != c {
			t.Errorf("not %s: %+v", c, g.res.Messages)
		}
		if len(g.res.Messages) != 1 || g.res.Messages[0] != "console.error: "+marker {
			t.Errorf("%s's render said %q", marker, g.res.Messages)
		}
	}
	a, b := draw(t.Context(), page("#f00", "page a")), draw(t.Context(), page("#00f", "page b"))
	check(<-a, "red", "page a")
	check(<-b, "blue", "page b")
	check(<-draw(t.Context(), page("#0a0", "page c")), "green", "page c")

	// One stopped while it waits for a page that never says it's ready; the other goes on.
	ctx, cancel := context.WithCancel(t.Context())
	stopped := draw(ctx, `<!doctype html><body>never ready</body>`)
	other := draw(t.Context(), page("#00f", "page b"))
	time.Sleep(time.Second)
	cancel()
	if g := <-stopped; !errors.Is(g.err, context.Canceled) {
		t.Errorf("the stopped render ended with %v", g.err)
	}
	check(<-other, "blue", "page b")
}

// Two renders run at a time and four wait; more are refused at once.
func TestTooManyRendersAreRefused(t *testing.T) {
	r := renderer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	busy := make(chan time.Duration, 7)
	for range 7 {
		wg.Go(func() {
			begun := time.Now()
			_, err := r.Render(ctx, job(`<!doctype html><body>never ready</body>`, "phone", 1, 1))
			if errors.Is(err, ErrBusy) {
				busy <- time.Since(begun)
			}
		})
	}
	select {
	case d := <-busy:
		if d > time.Second {
			t.Errorf("refused after %v", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("none of seven renders was refused")
	}
	cancel()
	wg.Wait()
}

func TestARenderThatTakesTooLongIsStopped(t *testing.T) {
	r := renderer(t)
	defer func(d time.Duration) { renderTime = d }(renderTime)
	renderTime = 4 * time.Second
	begun := time.Now()
	_, err := r.Render(t.Context(), job(`<!doctype html><body><script>
parent.postMessage("ready", "*"); setTimeout(() => { for (;;) {} }, 0);</script></body>`, "phone", 1, 1))
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("got %v", err)
	}
	if d := time.Since(begun); d > 6*time.Second {
		t.Errorf("stopped after %v", d)
	}
}

// A browser that dies mid-render ends the render at once, with nothing left running.
func TestABrowserThatDiesEndsItsRender(t *testing.T) {
	r := renderer(t)
	j := job(bands, "phone", 1, 1)
	serve := j.Serve
	j.Serve = func(url string) (Answer, bool) {
		if url == origin+"/frame" {
			for _, pid := range left(t) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		return serve(url)
	}
	begun := time.Now()
	if _, err := r.Render(t.Context(), j); err == nil {
		t.Fatal("a render whose browser died succeeded")
	}
	if d := time.Since(begun); d > 3*time.Second {
		t.Errorf("ended after %v", d)
	}
}

// Closing the renderer, as the hub does when it stops, ends a render under way and stops
// its browser; nothing starts after.
func TestClosingStopsEveryRender(t *testing.T) {
	r := renderer(t)
	done := make(chan error, 1)
	go func() {
		_, err := r.Render(t.Context(), job(`<!doctype html><body>never ready</body>`, "phone", 1, 1))
		done <- err
	}()
	time.Sleep(time.Second)
	begun := time.Now()
	r.Close()
	if err := <-done; !errors.Is(err, ErrStopping) {
		t.Errorf("got %v", err)
	}
	if d := time.Since(begun); d > 3*time.Second {
		t.Errorf("closing took %v", d)
	}
	if pids := left(t); len(pids) > 0 {
		t.Errorf("Chrome left running: %v", pids)
	}
	if _, err := r.Render(t.Context(), job(bands, "phone", 1, 1)); !errors.Is(err, ErrStopping) {
		t.Errorf("a render after closing: %v", err)
	}
}

func TestWithoutChromeTheRendererSaysWhatToDo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the renderer refuses before it looks for Chrome")
	}
	t.Setenv("HITOKOMA_CHROME", "/nowhere/chrome")
	if err := New().Ready(); err == nil || !strings.Contains(err.Error(), "HITOKOMA_CHROME") {
		t.Errorf("got %v", err)
	}
	t.Setenv("HITOKOMA_CHROME", "")
	t.Setenv("PATH", t.TempDir())
	if err := New().Ready(); err == nil || !strings.Contains(err.Error(), "install one") {
		t.Errorf("got %v", err)
	}
	var none *Renderer
	if _, err := none.Render(t.Context(), Job{}); err == nil {
		t.Error("a missing renderer drew a page")
	}
}

// Allowed is asked once the render's turn comes, and its refusal ends the render before
// any browser starts.
func TestARenderNoLongerAllowedDoesntStart(t *testing.T) {
	r := renderer(t)
	off := errors.New("turned off")
	j := job(`<p>hi</p>`, "phone", 1, 1)
	j.Allowed = func() error { return off }
	start := time.Now()
	if _, err := r.Render(t.Context(), j); !errors.Is(err, off) {
		t.Errorf("got %v", err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("took %v: a browser started", d)
	}
}

// A page that keeps taking memory is stopped at the budget, in a second or two, and the
// browser with it: the machine's memory doesn't fill.
func TestAPageThatTakesTooMuchMemoryIsStopped(t *testing.T) {
	r := renderer(t)
	start := time.Now()
	_, err := r.Render(t.Context(), job(`<!doctype html><body><script>
const keep = [];
setInterval(() => { const a = new Uint8Array(64 << 20); a.fill(1); keep.push(a); }, 50);
setTimeout(() => parent.postMessage("ready", "*"), 5000);
</script></body>`, "phone", 1, 1))
	if !errors.Is(err, ErrTooBig) {
		t.Errorf("got %v", err)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Errorf("stopped after %v", d)
	}
}

// A browser whose profile grows past its budget is stopped too. The budget is set below
// what Chrome keeps on its own, so any page shows it.
func TestAProfileTooBigIsStopped(t *testing.T) {
	r := renderer(t)
	was := maxProfile
	maxProfile = 1 << 20
	t.Cleanup(func() { maxProfile = was })
	if _, err := r.Render(t.Context(), job(`<!doctype html><body><script>
setTimeout(() => parent.postMessage("ready", "*"), 3000);
</script></body>`, "phone", 1, 1)); !errors.Is(err, ErrTooBig) {
		t.Errorf("got %v", err)
	}
}

// The profiles of renders that ended without cleaning up are removed when a renderer
// starts, and nothing else is: not a profile that may be in use, not another folder.
func TestOldProfilesAreSwept(t *testing.T) {
	renderer(t) // its TMPDIR, short and its own
	base := tempBase()
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"hitokoma-look-old", "hitokoma-look-new", "another-old"} {
		if err := os.MkdirAll(filepath.Join(base, name, "Default"), 0o700); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "old") {
			if err := os.Chtimes(filepath.Join(base, name), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	sweep()
	for name, want := range map[string]bool{"hitokoma-look-old": false, "hitokoma-look-new": true, "another-old": true} {
		if _, err := os.Stat(filepath.Join(base, name)); (err == nil) != want {
			t.Errorf("%s: there %v, want %v", name, err == nil, want)
		}
	}
}
