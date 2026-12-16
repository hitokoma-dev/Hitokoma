package pages_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/look"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// drawer stands in for the browser: it records what it was asked to draw and answers res.
type drawer struct {
	ready error
	res   look.Result
	err   error
	calls int
	drawn int
	wait  func() // what happens while the render waits for its turn
	page  store.Page
	view  pages.View
	size  look.Size
	first int
	count int
}

func (d *drawer) Ready() error { return d.ready }

func (d *drawer) Draw(_ context.Context, p store.Page, v pages.View, size look.Size, first, count int, allowed func() error) (look.Result, error) {
	d.calls++
	if d.wait != nil {
		d.wait()
	}
	// As the real one does: asked once the render's turn comes.
	if err := allowed(); err != nil {
		return look.Result{}, err
	}
	d.drawn++
	d.page, d.view, d.size, d.first, d.count = p, v, size, first, count
	return d.res, d.err
}

// previewOn is a hub whose owner has turned the preview on, drawing with d.
func previewOn(t *testing.T, d pages.Drawer) *testutil.Hub {
	t.Helper()
	hub := testutil.New(t)
	hub.Pages.PreviewFile = filepath.Join(t.TempDir(), "preview")
	if err := os.WriteFile(hub.Pages.PreviewFile, []byte("on\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hub.Pages.Preview = d
	return hub
}

func TestViewPageIsOffUntilTheOwnerTurnsItOn(t *testing.T) {
	d := &drawer{}
	hub := previewOn(t, d)
	hub.CreatePage(t, "signups")
	view := func() error {
		_, err := hub.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "signups"})
		return err
	}
	on := hub.Pages.PreviewFile

	hub.Pages.PreviewFile = ""
	if err := view(); !errors.Is(err, pages.ErrPreviewOff) {
		t.Errorf("with no switch: %v", err)
	}
	hub.Pages.PreviewFile = on + "-missing"
	if err := view(); !errors.Is(err, pages.ErrPreviewOff) || !strings.Contains(err.Error(), "hitokoma preview on") {
		t.Errorf("switched off: %v", err)
	}
	hub.Pages.PreviewFile = on
	d.ready = errors.New("no Chrome or Chromium was found on PATH")
	var why *pages.PreviewError
	if err := view(); !errors.As(err, &why) || !strings.Contains(why.Msg, "no Chrome") {
		t.Errorf("with no browser: %v", err)
	}
	hub.Pages.Preview = nil
	if err := view(); !errors.As(err, &why) {
		t.Errorf("with no drawer: %v", err)
	}
	if d.calls != 0 {
		t.Errorf("drew %d times while it couldn't", d.calls)
	}
	hub.Pages.Preview, d.ready = d, nil
	if err := view(); err != nil || d.calls != 1 {
		t.Errorf("switched on: %v, %d calls", err, d.calls)
	}
}

func TestViewPageChecksWhatItsAsked(t *testing.T) {
	d := &drawer{}
	hub := previewOn(t, d)
	hub.CreatePage(t, "signups")
	for _, in := range []pages.ViewIn{
		{Name: "signups", Width: "tablet"},
		{Name: "signups", Screen: -1},
		{Name: "signups", Screens: 4},
		{Name: "signups", Screens: -1},
	} {
		var bad *pages.InputError
		if _, err := hub.Pages.ViewPage(t.Context(), in); !errors.As(err, &bad) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	for _, name := range []string{"nothing-here", "../signups", ""} {
		if _, err := hub.Pages.ViewPage(t.Context(), pages.ViewIn{Name: name}); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if d.calls != 0 {
		t.Errorf("drew %d times", d.calls)
	}
}

// The page is drawn as its owner sees it: its sample while there's no data, and what the
// owner did on it.
func TestViewPageDrawsTheOwnersView(t *testing.T) {
	d := &drawer{res: look.Result{
		Shots:   []look.Shot{{Screen: 2, JPEG: []byte("jpeg 2")}, {Screen: 3, JPEG: []byte("jpeg 3")}},
		Screens: 4, WiderBy: 30, Errors: 2, Blocked: 1, Messages: []string{"console.error: boom"},
	}}
	hub := previewOn(t, d)
	p := hub.CreatePage(t, "signups")
	if _, err := hub.Pages.SaveState(t.Context(), "signups", pages.StateIn{ID: p.ID, LayoutRev: 1, State: `{"picked":"b"}`}); err != nil {
		t.Fatal(err)
	}
	out, err := hub.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "signups", Width: "phone", Screen: 2, Screens: 2})
	if err != nil {
		t.Fatal(err)
	}
	if d.size != look.Sizes["phone"] || d.first != 2 || d.count != 2 || d.page.ID != p.ID {
		t.Errorf("drew %+v from %d, %d screens", d.size, d.first, d.count)
	}
	if !d.view.Sample || string(d.view.Delivery.Data) != testutil.PageSample || string(d.view.State) != `{"picked":"b"}` ||
		d.view.Delivery.ReadOnly {
		t.Errorf("drew %+v", d.view)
	}
	if out.Name != "signups" || out.Width != "phone" || out.Revision != 1 || out.Screens != 4 || !out.Sample ||
		out.WiderBy != 30 || out.Errors != 2 || out.Blocked != 1 || len(out.Images) != 2 ||
		out.Images[1].Screen != 3 || string(out.Images[1].Data) != "jpeg 3" || out.Images[1].MIMEType != "image/jpeg" {
		t.Errorf("got %+v", out)
	}
	if len(out.Shown) != 2 || out.Shown[0] != 2 || len(out.PageSaid) != 1 {
		t.Errorf("shown %v, page said %q", out.Shown, out.PageSaid)
	}
	for _, want := range []string{"phone width", "screens 2 to 3 of 4", "30 px wider", "sample_data", "2 errors",
		"1 request it made was refused", "at both widths"} {
		if !strings.Contains(out.Report, want) {
			t.Errorf("the report lacks %q: %s", want, out.Report)
		}
	}
	// The page's words are never in the hub's own.
	if strings.Contains(out.Report, "boom") {
		t.Errorf("the report quotes the page: %s", out.Report)
	}

	// Left out, a desktop's width and the first screen.
	if _, err := hub.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "signups"}); err != nil {
		t.Fatal(err)
	}
	if d.size != look.Sizes["desktop"] || d.first != 1 || d.count != 1 {
		t.Errorf("drew %+v from %d, %d screens", d.size, d.first, d.count)
	}
}

// What goes wrong in the browser is said in words an agent can act on.
func TestViewPageSaysWhatWentWrong(t *testing.T) {
	d := &drawer{}
	hub := previewOn(t, d)
	hub.CreatePage(t, "signups")
	for _, c := range []struct {
		err  error
		want any
	}{
		{look.ErrBusy, new(*pages.PreviewError)},
		{look.ErrStopping, new(*pages.PreviewError)},
		{look.ErrTimeout, new(*pages.InputError)},
		{look.ErrCrashed, new(*pages.InputError)},
		{look.ErrLeft, new(*pages.InputError)},
		{look.ErrTooBig, new(*pages.InputError)},
		{errors.New("Target.createTarget: something inside Chrome"), new(*pages.PreviewError)},
	} {
		d.err = c.err
		_, err := hub.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "signups"})
		if !errors.As(err, c.want) {
			t.Errorf("%v: got %T %v", c.err, err, err)
		}
		if strings.Contains(err.Error(), "something inside") {
			t.Errorf("the browser's own words reached the agent: %v", err)
		}
	}
	d.err = context.Canceled
	if _, err := hub.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "signups"}); !errors.Is(err, context.Canceled) {
		t.Errorf("a call given up: %v", err)
	}
}

// A page whose code no longer compiles isn't drawn: what to fix is said instead.
func TestViewPageSaysABrokenPageCantBeDrawn(t *testing.T) {
	d := &drawer{}
	hub := previewOn(t, d)
	hub.CreatePage(t, "signups") // imports usePageData from "hitokoma"
	lesser := map[string][]string{}
	for spec, names := range testutil.KitExports {
		lesser[spec] = names
	}
	lesser["hitokoma"] = []string{"Markdown", "mount"}
	upgraded(hub, lesser)
	if _, failed, err := hub.Pages.Recompile(t.Context()); err != nil || failed != 1 {
		t.Fatalf("%d failed, %v", failed, err)
	}
	var bad *pages.InputError
	// The compiler's words quote the page's code, so they stay out of the hub's own: get_page
	// has them.
	if _, err := hub.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "signups"}); !errors.As(err, &bad) ||
		strings.Contains(bad.Msg, "usePageData") || !strings.Contains(bad.Msg, "compile_error") ||
		!strings.Contains(bad.Msg, "update_page") {
		t.Errorf("got %v", err)
	}
	if d.calls != 0 {
		t.Error("a broken page was drawn")
	}
}

// The owner can turn the preview off while a render waits for its turn: it doesn't start.
func TestTurningThePreviewOffStopsWhatWaits(t *testing.T) {
	d := &drawer{}
	hub := previewOn(t, d)
	hub.CreatePage(t, "signups")
	d.wait = func() {
		if err := os.Remove(hub.Pages.PreviewFile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := hub.Pages.ViewPage(t.Context(), pages.ViewIn{Name: "signups"}); !errors.Is(err, pages.ErrPreviewOff) {
		t.Errorf("got %v", err)
	}
	if d.calls != 1 || d.drawn != 0 {
		t.Errorf("asked %d times, drawn %d times", d.calls, d.drawn)
	}
}
