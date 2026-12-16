package pages_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// tokenOf is the secret in a share link: what follows the #.
func tokenOf(t *testing.T, link, name string) string {
	t.Helper()
	token, ok := strings.CutPrefix(link, testutil.PublicURL+"/s/"+name+"#")
	if !ok || len(token) < 40 {
		t.Fatalf("a share link is the page's address with the token after a #: %q", link)
	}
	return token
}

func TestSharingAPage(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	if st := hub.Pages.ShareOf(p); st.Shared || st.URL != "" {
		t.Errorf("a new page: %+v", st)
	}

	on, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on"})
	if err != nil || !on.Shared {
		t.Fatalf("sharing: %+v, %v", on, err)
	}
	first := tokenOf(t, on.URL, "signups")
	if again, _ := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on"}); again != on {
		t.Errorf("sharing a shared page keeps its link: %+v", again)
	}
	if got, err := hub.Pages.OpenShared(ctx, "signups", first); err != nil || got.ID != p.ID {
		t.Errorf("the link opens its page: %v", err)
	}
	// A wrong token, no token and a name no page has all look the same.
	for _, c := range [][2]string{{"signups", first + "x"}, {"signups", ""}, {"nope", first}, {"Not A Name", first}} {
		if _, err := hub.Pages.OpenShared(ctx, c[0], c[1]); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("%q with a token that isn't its own: %v", c[0], err)
		}
	}

	renewed, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "new"})
	if err != nil || !renewed.Shared || renewed.URL == on.URL {
		t.Fatalf("a new link: %+v, %v", renewed, err)
	}
	if _, err := hub.Pages.OpenShared(ctx, "signups", first); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("the old link after a new one: %v", err)
	}

	off, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "off"})
	if err != nil || off.Shared || off.URL != "" {
		t.Errorf("stopping: %+v, %v", off, err)
	}
	if _, err := hub.Pages.OpenShared(ctx, "signups", tokenOf(t, renewed.URL, "signups")); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("the link after sharing stopped: %v", err)
	}
	// "New link" pressed on a screen left open, after sharing was stopped elsewhere: it
	// doesn't turn sharing back on.
	if _, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "new"}); !errors.Is(err, pages.ErrNotShared) {
		t.Errorf("a new link after stopping: %v, want ErrNotShared", err)
	}
	if now, _ := hub.Store.Page(ctx, p.ID); now.Shared() {
		t.Error("the page is shared again")
	}

	var in *pages.InputError
	if _, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "maybe"}); !errors.As(err, &in) {
		t.Errorf("an unknown action: %v", err)
	}
	if _, err := hub.Pages.SetShare(ctx, "nope", pages.ShareChange{ID: p.ID, Action: "on"}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("no such page: %v", err)
	}
}

// A Share dialog left open on a page that was since deleted and made again shares nothing:
// it names the page it was opened for.
func TestSharingNamesThePageItMeant(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	old := hub.CreatePage(t, "signups")
	if err := hub.Pages.Delete(ctx, "signups", old.ID); err != nil {
		t.Fatal(err)
	}
	hub.CreatePage(t, "signups")
	var in *pages.InputError
	for _, id := range []string{old.ID, ""} {
		if _, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: id, Action: "on"}); !errors.As(err, &in) {
			t.Errorf("sharing with the id %q: %v, want a refusal", id, err)
		}
	}
	if now, _ := hub.Store.PageByName(ctx, "signups"); now.Shared() {
		t.Error("the page that took the name was shared")
	}
}

// An agent learns that a page is shared and nothing more: the link is the owner's.
func TestAnAgentNeverSeesTheLink(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	on, _ := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on"})
	token := tokenOf(t, on.URL, "signups")

	got, _ := hub.Pages.Get(ctx, "signups")
	list, _ := hub.Pages.List(ctx)
	_, view, _ := hub.Pages.ViewOf(ctx, "signups", false)
	if !got.Shared || !list.Pages[0].Shared {
		t.Error("an agent is told the page is shared")
	}
	for name, v := range map[string]any{"get_page": got, "list_pages": list, "a visitor's view": view} {
		b, err := json.Marshal(v)
		if err != nil || strings.Contains(string(b), token) || strings.Contains(string(b), "/s/signups") {
			t.Errorf("%s carries the link: %s", name, b)
		}
	}
	for _, op := range pages.Ops {
		if strings.Contains(op.Tool, "share") || strings.Contains(op.Path, "share") {
			t.Errorf("sharing is the owner's alone: %+v", op)
		}
	}
}

// A change to who can open a page ends a wait, though the page's stamp is as it was, and
// the wait then finds its own access gone.
func TestAChangeInSharingEndsAWait(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	on, _ := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on"})
	token := tokenOf(t, on.URL, "signups")
	holdsLink := func() bool {
		now, err := hub.Store.Page(ctx, p.ID)
		return err == nil && now.OpensWith(token)
	}
	seen, err := hub.Pages.WaitChange(ctx, p.ID, store.Stamp{}, time.Second, holdsLink)
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		st  store.Stamp
		err error
	}
	waiting := func() <-chan result {
		done := make(chan result, 1)
		go func() {
			st, err := hub.Pages.WaitChange(ctx, p.ID, seen, 5*time.Second, holdsLink)
			done <- result{st, err}
		}()
		time.Sleep(50 * time.Millisecond) // let it start waiting
		return done
	}
	// Sharing a shared page changes nothing, but rings: the wait returns the same stamp.
	done := waiting()
	if _, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on"}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil || r.st != seen {
			t.Errorf("after a ring that changed nothing: %+v, %v", r.st, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the ring didn't end the wait")
	}
	// A new link: the wait ends, and a visitor on the old one may not wait again.
	done = waiting()
	if _, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "new"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a new link didn't end the wait")
	}
	if _, err := hub.Pages.WaitChange(ctx, p.ID, seen, 5*time.Second, holdsLink); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("waiting on a link that stopped working: %v, want not found", err)
	}
}

// Access is asked about once the wait is listening. Here it ends at the very moment it's
// asked about, the worst case: asked any earlier, the ring would go unheard and the wait
// would sleep its full time while the page stays on a visitor's screen.
func TestAccessThatEndsAsAWaitBeginsIsNoticed(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	if _, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on"}); err != nil {
		t.Fatal(err)
	}
	seen, _ := hub.Pages.WaitChange(ctx, p.ID, store.Stamp{}, time.Second, anyone)
	start := time.Now()
	_, err := hub.Pages.WaitChange(ctx, p.ID, seen, 5*time.Second, func() bool {
		// Still allowed when asked; sharing stops before the wait goes on.
		if _, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "off"}); err != nil {
			t.Error(err)
		}
		return true
	})
	if took := time.Since(start); err != nil || took > 2*time.Second {
		t.Errorf("the wait slept through the change: %v, after %v", err, took)
	}
}

// anyone may see the page: a wait with no access to lose.
func anyone() bool { return true }

// What visitors see of what the owner did on a page is the owner's choice, off unless they
// make it. While it's off, nothing the owner does reaches a visitor, not even as a new
// revision; turning it on or off tells every open tab at once. A choice is made only on the
// sharing the owner's screen saw.
func TestTheOwnerChoosesWhetherVisitorsSeeTheirState(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	if _, err := hub.Pages.Push(ctx, "signups", push("57")); err != nil {
		t.Fatal(err)
	}
	save := func(state string) {
		t.Helper()
		if _, err := hub.Pages.SaveState(ctx, "signups", pages.StateIn{ID: p.ID, LayoutRev: 1, State: state}); err != nil {
			t.Fatal(err)
		}
	}
	visitor := func() (string, int64) {
		t.Helper()
		_, v, err := hub.Pages.ViewOf(ctx, "signups", false)
		if err != nil {
			t.Fatal(err)
		}
		return string(v.State), v.StateRev
	}
	stamp := func() store.Stamp {
		t.Helper()
		st, err := hub.Store.StampOf(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	choose := func(show bool, rev int64) (pages.ShareState, error) {
		return hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "show_state", ShowState: &show, ShareRev: &rev})
	}
	yes := true

	if _, err := choose(true, 0); !errors.Is(err, pages.ErrNotShared) {
		t.Errorf("choosing for a page that isn't shared: %v, want ErrNotShared", err)
	}
	save(`{"picks":["oats"]}`)
	on, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on"})
	if err != nil || !on.Shared || on.ShowState || on.SharedBeforeChoice {
		t.Fatalf("a new link hides the owner's state: %+v, %v", on, err)
	}
	if state, rev := visitor(); state != "" || rev != 0 {
		t.Errorf("a visitor of a new link: %s rev %d", state, rev)
	}
	// The owner keeps working: visitors learn nothing of it, not even that it happened.
	before := stamp()
	save(`{"picks":["oats","milk"]}`)
	save(`{"picks":["milk"]}`)
	if state, rev := visitor(); state != "" || rev != 0 {
		t.Errorf("a visitor after the owner's saves, hidden: %s rev %d", state, rev)
	}
	if after := stamp(); after.VisitorStateRev != before.VisitorStateRev || after.StateRev != before.StateRev+2 {
		t.Errorf("the stamp after saves while hidden: %+v, before %+v", after, before)
	}

	// Shown: visitors get it, with a revision that rose, so an open tab takes it.
	if _, err := choose(true, on.ShareRev-1); !errors.Is(err, pages.ErrShareChanged) {
		t.Errorf("a choice made on sharing that has changed since: %v, want ErrShareChanged", err)
	}
	shown, err := choose(true, on.ShareRev)
	if err != nil || !shown.ShowState || shown.ShareRev <= on.ShareRev || shown.URL != on.URL {
		t.Fatalf("showing the state: %+v, %v", shown, err)
	}
	if state, rev := visitor(); state != `{"picks":["milk"]}` || rev != 1 {
		t.Errorf("a visitor once shown: %s rev %d", state, rev)
	}
	save(`{"picks":["bread"]}`)
	if state, rev := visitor(); state != `{"picks":["bread"]}` || rev != 2 {
		t.Errorf("a visitor after a save, shown: %s rev %d", state, rev)
	}
	// The dialog left open in another tab still names the sharing before that choice.
	if _, err := choose(false, on.ShareRev); !errors.Is(err, pages.ErrShareChanged) {
		t.Errorf("a stale dialog's choice: %v, want ErrShareChanged", err)
	}
	if state, _ := visitor(); state != `{"picks":["bread"]}` {
		t.Error("a refused choice changed what visitors see")
	}

	// A new link keeps the choice; an edit, even a change of style, doesn't touch it, and
	// an edit that clears the state tells visitors.
	renewed, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "new"})
	if err != nil || !renewed.ShowState || renewed.ShareRev <= shown.ShareRev {
		t.Fatalf("a new link: %+v, %v", renewed, err)
	}
	if _, err := hub.Pages.Update(ctx, "signups", pages.UpdateIn{BaseRevision: 1, Style: ptr("monitor"), ClearState: true}); err != nil {
		t.Fatal(err)
	}
	if now, _ := hub.Store.Page(ctx, p.ID); !now.ShowsState || now.ShareRev != renewed.ShareRev {
		t.Errorf("after an edit: shows %v, share rev %d", now.ShowsState, now.ShareRev)
	}
	if state, rev := visitor(); state != "" || rev != 3 {
		t.Errorf("a visitor after an edit cleared the state, shown: %s rev %d", state, rev)
	}

	// Hidden again: visitors' tabs are handed nothing in its place, with a revision that rose.
	save2 := func(state string) {
		t.Helper()
		if _, err := hub.Pages.SaveState(ctx, "signups", pages.StateIn{ID: p.ID, LayoutRev: 2, State: state}); err != nil {
			t.Fatal(err)
		}
	}
	save2(`{"picks":["tea"]}`)
	hidden, err := choose(false, renewed.ShareRev)
	if err != nil || hidden.ShowState {
		t.Fatalf("hiding: %+v, %v", hidden, err)
	}
	if state, rev := visitor(); state != "" || rev != 5 {
		t.Errorf("a visitor once hidden: %s rev %d", state, rev)
	}

	// Stopping sharing clears the choice: sharing again starts hidden, unless the owner
	// shares with it shown.
	if _, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "show_state"}); err == nil {
		t.Error("a choice without show_state and share_rev")
	}
	if _, err := choose(true, hidden.ShareRev); err != nil {
		t.Fatal(err)
	}
	if off, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "off"}); err != nil || off.Shared || off.ShowState {
		t.Fatalf("stopping: %+v, %v", off, err)
	}
	if again, _ := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on"}); again.ShowState {
		t.Error("sharing again after stopping shows the owner's state")
	}
	_, _ = hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "off"})
	if withIt, _ := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on", ShowState: &yes}); !withIt.ShowState {
		t.Error("sharing with the owner's state shown")
	}
	if state, _ := visitor(); state != `{"picks":["tea"]}` {
		t.Errorf("a visitor of a link shared with the state shown: %s", state)
	}
	// "Create link" pressed again on a screen left open changes nothing.
	no := false
	if again, _ := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on", ShowState: &no}); !again.ShowState {
		t.Error("sharing a shared page changed its choice")
	}

	// Whatever the choice, an agent's answers never carry it: it's the owner's.
	got, _ := hub.Pages.Get(ctx, "signups")
	list, _ := hub.Pages.List(ctx)
	for name, v := range map[string]any{"get_page": got, "list_pages": list} {
		if b, _ := json.Marshal(v); strings.Contains(string(b), "show_state") || strings.Contains(string(b), "share_rev") {
			t.Errorf("%s carries the owner's choice: %s", name, b)
		}
	}
}

// Choices sent at once on the same sharing, as a double-click or two tabs would: one is
// made, the others are refused, and visitors are told once.
func TestChoicesSentAtOnceMakeOneChange(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	on, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "on"})
	if err != nil {
		t.Fatal(err)
	}
	const n = 6
	errs := make(chan error, n)
	for i := range n {
		go func() {
			show, rev := i%2 == 0, on.ShareRev
			_, err := hub.Pages.SetShare(ctx, "signups", pages.ShareChange{ID: p.ID, Action: "show_state", ShowState: &show, ShareRev: &rev})
			errs <- err
		}()
	}
	made := 0
	for range n {
		switch err := <-errs; {
		case err == nil:
			made++
		case !errors.Is(err, pages.ErrShareChanged):
			t.Errorf("a choice refused for another reason: %v", err)
		}
	}
	after, _ := hub.Store.Page(ctx, p.ID)
	if made != 1 || after.ShareRev != on.ShareRev+1 || after.VisitorStateRev > 1 {
		t.Errorf("%d choices made, share rev %d, visitors' rev %d", made, after.ShareRev, after.VisitorStateRev)
	}
}
