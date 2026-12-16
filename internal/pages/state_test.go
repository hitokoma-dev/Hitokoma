package pages_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// What a page's code keeps for its owner is kept exactly, rises in revision with every
// save, reaches the agent in get_page and the owner's view, and survives an edit that
// doesn't clear it.
func TestPageState(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	save := func(state string) (pages.StateOut, error) {
		return hub.Pages.SaveState(ctx, "signups", pages.StateIn{ID: p.ID, LayoutRev: 1, State: state})
	}

	// Kept while the page shows its sample: a page no agent sends data to still keeps what
	// its owner did on it.
	kept := `{"ticks":["oats", "milk"],"n":1.50}`
	out, err := save(kept)
	if err != nil || out.StateRev != 1 {
		t.Fatalf("the first save: %+v, %v", out, err)
	}
	if out, _ = save(kept); out.StateRev != 2 {
		t.Errorf("every save raises the revision: %d", out.StateRev)
	}
	got, _ := hub.Pages.Get(ctx, "signups")
	if string(got.State) != kept || got.StateSavedAt == "" {
		t.Errorf("get_page shows what's kept, exactly: %s at %q", got.State, got.StateSavedAt)
	}
	_, view, _ := hub.Pages.ViewOf(ctx, "signups", true)
	if string(view.State) != kept || view.StateRev != 2 || !view.Sample {
		t.Errorf("the owner's view of the sample has the state: %s rev %d sample %v", view.State, view.StateRev, view.Sample)
	}
	if string(view.Delivery.Data) == kept {
		t.Error("state never counts as data the agent sent")
	}

	// An edit keeps it, and says so; one that asks clears it, and its revision still rises.
	edited, err := hub.Pages.Update(ctx, "signups", pages.UpdateIn{BaseRevision: 1, Title: ptr("Signups")})
	if err != nil || !strings.Contains(edited.Next, "clear_state: true") {
		t.Fatalf("an edit: %v, %q", err, edited.Next)
	}
	if got, _ := hub.Pages.Get(ctx, "signups"); string(got.State) != kept {
		t.Errorf("an edit keeps the state: %s", got.State)
	}
	if _, err := hub.Pages.Update(ctx, "signups", pages.UpdateIn{BaseRevision: 2, ClearState: true}); err != nil {
		t.Fatalf("clear_state alone is a change: %v", err)
	}
	got, _ = hub.Pages.Get(ctx, "signups")
	_, view, _ = hub.Pages.ViewOf(ctx, "signups", true)
	if got.State != nil || view.State != nil || view.StateRev != 3 {
		t.Errorf("cleared: get_page %s, view %s rev %d", got.State, view.State, view.StateRev)
	}
}

// A save from a frame of the page's old layout isn't kept: that frame ran code the page
// no longer has, and an edit may have cleared what it would overwrite.
func TestStateFromAnOldLayoutIsRefused(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	if _, err := hub.Pages.Update(ctx, "signups", pages.UpdateIn{BaseRevision: 1, Title: ptr("Signups")}); err != nil {
		t.Fatal(err)
	}
	_, err := hub.Pages.SaveState(ctx, "signups", pages.StateIn{ID: p.ID, LayoutRev: 1, State: `{"a":1}`})
	if !errors.Is(err, pages.ErrStateStale) {
		t.Errorf("a save for layout 1 of a page at 2: %v", err)
	}
	if _, err := hub.Pages.SaveState(ctx, "signups", pages.StateIn{ID: p.ID, LayoutRev: 2, State: `{"a":1}`}); err != nil {
		t.Errorf("the current layout's save: %v", err)
	}
}

func TestSaveStateRefuses(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	big := `{"a":"` + strings.Repeat("x", pages.MaxState) + `"}`
	deep := strings.Repeat(`{"a":`, pages.MaxJSONDepth+1) + "1" + strings.Repeat("}", pages.MaxJSONDepth+1)
	for name, tc := range map[string]struct {
		name, id, state, want string
	}{
		"over the limit":            {"signups", p.ID, big, "over the 32 KB a page can"},
		"not JSON":                  {"signups", p.ID, `{"a":`, "must be a JSON object"},
		"not an object":             {"signups", p.ID, `["a"]`, "must be a JSON object"},
		"nested too deep":           {"signups", p.ID, deep, "nested more than"},
		"another page's id":         {"signups", "pg_other", `{}`, "isn't the page you were looking at"},
		"a page that doesn't exist": {"nope", p.ID, `{}`, "no page named"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := hub.Pages.SaveState(ctx, tc.name, pages.StateIn{ID: tc.id, LayoutRev: 1, State: tc.state})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("want an error containing %q, got %v", tc.want, err)
			}
		})
	}
	if got, _ := hub.Pages.Get(ctx, "signups"); got.State != nil {
		t.Errorf("nothing refused is kept: %s", got.State)
	}
}

// A visitor of a link shared with the owner's state shown sees it only once the page has
// data, as they see nothing of its sample; and a delete takes the state along. A link
// shared without it is in share_test.go.
func TestAVisitorSeesStateWithData(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	show := true
	if _, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on", ShowState: &show}); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Pages.SaveState(ctx, "signups", pages.StateIn{ID: p.ID, LayoutRev: 1, State: `{"a":1}`}); err != nil {
		t.Fatal(err)
	}
	if _, view, _ := hub.Pages.ViewOf(ctx, "signups", false); view.State != nil || view.StateRev != 0 {
		t.Errorf("a visitor of a page that waits for data: %s rev %d", view.State, view.StateRev)
	}
	st, _ := hub.Store.StampOf(ctx, p.ID)
	if st.HasData || st.StateRev != 1 {
		t.Errorf("the stamp before data: %+v", st)
	}
	if _, err := hub.Pages.Push(ctx, "signups", push("57")); err != nil {
		t.Fatal(err)
	}
	// The visitors' revision is their own: it rose when the state was shown and again with
	// the save.
	if _, view, _ := hub.Pages.ViewOf(ctx, "signups", false); string(view.State) != `{"a":1}` || view.StateRev != 2 {
		t.Errorf("a visitor of a page with data: %s rev %d", view.State, view.StateRev)
	}
	if err := hub.Pages.Delete(ctx, "signups", p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Store.PutState(ctx, p.ID, 1, []byte(`{}`)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a deleted page keeps nothing: %v", err)
	}
}
