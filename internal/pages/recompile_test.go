package pages_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/compile"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// upgraded gives the hub another kit, as a new version of Hitokoma does: its marker
// changes, and with exports its modules offer other names.
func upgraded(hub *testutil.Hub, exports map[string][]string) {
	hub.Pages.KitHash = pages.Marker("a-newer-kit")
	if exports != nil {
		hub.Pages.Compiler = compile.New(exports)
	}
}

// After an upgrade every page is compiled again for the new kit: it moves on one
// revision, so a tab left open loads it afresh, and keeps its data.
func TestPagesAreCompiledAgainForANewKit(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	hub.CreatePage(t, "signups")
	hub.CreatePage(t, "incidents")
	if _, err := hub.Pages.Push(ctx, "signups", push("57")); err != nil {
		t.Fatal(err)
	}
	// Nothing to do while the kit is the one the pages were compiled for.
	if again, failed, err := hub.Pages.Recompile(ctx); err != nil || again != 0 || failed != 0 {
		t.Fatalf("with the same kit: %d again, %d failed, %v", again, failed, err)
	}

	upgraded(hub, nil)
	again, failed, err := hub.Pages.Recompile(ctx)
	if err != nil || again != 2 || failed != 0 {
		t.Fatalf("after an upgrade: %d again, %d failed, %v", again, failed, err)
	}
	p, view, _ := hub.Pages.ViewOf(ctx, "signups", true)
	if p.KitHash != hub.Pages.KitHash || p.LayoutRev != 2 || p.CompileError != "" || view.Broken {
		t.Errorf("the page after the upgrade: kit %q, revision %d, error %q", p.KitHash, p.LayoutRev, p.CompileError)
	}
	if string(view.Delivery.Data) != `{"n":57}` || view.DataRev != 1 {
		t.Errorf("its data should be untouched: %+v", view)
	}
	// Done once: the next start has nothing to compile.
	if again, _, _ := hub.Pages.Recompile(ctx); again != 0 {
		t.Errorf("a second start compiled %d pages again", again)
	}
}

// A page that no longer compiles with the new kit keeps its source, its data and its
// link, and says what's wrong: to the owner and the agent in words, to a visitor only
// that it's unavailable. The other pages, and the hub, carry on.
func TestAPageThatNoLongerCompilesSaysSo(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups") // imports usePageData from "hitokoma"
	if _, err := hub.Pages.Create(ctx, pages.CreateIn{
		Name: "plain", Agent: "scanner", Title: "Plain", Style: "brief",
		Source:     `export default function Page() { return <p>hello</p>; }`,
		DataSchema: json.RawMessage(`{"type":"object"}`), SampleData: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Pages.Push(ctx, "signups", push("57")); err != nil {
		t.Fatal(err)
	}

	// The new kit's "hitokoma" module no longer exports usePageData.
	lesser := map[string][]string{}
	for spec, names := range testutil.KitExports {
		lesser[spec] = names
	}
	lesser["hitokoma"] = []string{"Markdown", "mount"}
	upgraded(hub, lesser)
	again, failed, err := hub.Pages.Recompile(ctx)
	if err != nil || again != 2 || failed != 1 {
		t.Fatalf("after the upgrade: %d again, %d failed, %v", again, failed, err)
	}

	broken, view, _ := hub.Pages.ViewOf(ctx, "signups", true)
	if !view.Broken || !strings.Contains(view.CompileError, "usePageData") || broken.LayoutRev != 2 {
		t.Errorf("the owner's view: broken %v, %q, revision %d", view.Broken, view.CompileError, broken.LayoutRev)
	}
	if broken.Source != p.Source || string(view.Delivery.Data) != `{"n":57}` || broken.KitHash == hub.Pages.KitHash {
		t.Errorf("its source and data are kept, and it's still marked for the old kit: %q", broken.KitHash)
	}
	if _, visitor, _ := hub.Pages.ViewOf(ctx, "signups", false); !visitor.Broken || visitor.CompileError != "" {
		t.Errorf("a visitor is told it's unavailable, never why: %+v", visitor)
	}
	if got, _ := hub.Pages.Get(ctx, "signups"); !strings.Contains(got.CompileError, "usePageData") {
		t.Errorf("get_page should say what's wrong: %q", got.CompileError)
	}
	if _, fine, _ := hub.Pages.ViewOf(ctx, "plain", true); fine.Broken {
		t.Error("the page that still compiles was marked broken")
	}

	// Still failing at the next start: tried again, and its revision stays where it is.
	if again, failed, _ := hub.Pages.Recompile(ctx); again != 1 || failed != 1 {
		t.Errorf("the next start: %d again, %d failed", again, failed)
	}
	if now, _ := hub.Store.Page(ctx, p.ID); now.LayoutRev != 2 {
		t.Errorf("a page that fails at every start moved to revision %d", now.LayoutRev)
	}

	// The hub is put back to the version before: the page's code was for that kit all
	// along, and it works again.
	back := testutil.New(t)
	hub.Pages.KitHash, hub.Pages.Compiler = back.Pages.KitHash, back.Pages.Compiler
	if again, failed, _ := hub.Pages.Recompile(ctx); again != 2 || failed != 0 {
		t.Errorf("back on the earlier kit: %d again, %d failed", again, failed)
	}
	if _, view, _ := hub.Pages.ViewOf(ctx, "signups", true); view.Broken || view.CompileError != "" {
		t.Errorf("back on the earlier kit the page should work: %+v", view)
	}
	// And forward again, to carry on.
	upgraded(hub, lesser)
	if _, failed, _ := hub.Pages.Recompile(ctx); failed != 1 {
		t.Errorf("forward again: %d failed", failed)
	}
	rev, _ := hub.Store.PageByName(ctx, "signups")

	// The agent fixes it with an edit built on the revision get_page shows.
	if _, err := hub.Pages.Update(ctx, "signups", pages.UpdateIn{
		BaseRevision: rev.LayoutRev, Source: ptr(`export default function Page() { return <p>fixed</p>; }`),
	}); err != nil {
		t.Fatalf("the edit that fixes it: %v", err)
	}
	if fixed, view, _ := hub.Pages.ViewOf(ctx, "signups", true); view.Broken || fixed.CompileError != "" || fixed.KitHash != hub.Pages.KitHash {
		t.Errorf("after the fix: broken %v, %q", view.Broken, fixed.CompileError)
	}
	if again, _, _ := hub.Pages.Recompile(ctx); again != 0 {
		t.Errorf("after the fix, the next start compiled %d pages again", again)
	}
}

// A page edited while the hub was compiling pages again keeps the edit.
func TestAnEditMadeMeanwhileWins(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	saved, err := hub.Store.SaveRecompiled(ctx, p.ID, p.LayoutRev+5, "stale code", "another-kit", "")
	if err != nil || saved {
		t.Fatalf("saving for a revision the page isn't at: %v, %v", saved, err)
	}
	if now, _ := hub.Store.Page(ctx, p.ID); now.CompiledJS != p.CompiledJS || now.LayoutRev != p.LayoutRev {
		t.Error("the page was overwritten")
	}
}
