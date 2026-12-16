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

	on, err := hub.Pages.SetShare(ctx, "signups", p.ID, "on")
	if err != nil || !on.Shared {
		t.Fatalf("sharing: %+v, %v", on, err)
	}
	first := tokenOf(t, on.URL, "signups")
	if again, _ := hub.Pages.SetShare(ctx, "signups", p.ID, "on"); again != on {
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

	renewed, err := hub.Pages.SetShare(ctx, "signups", p.ID, "new")
	if err != nil || !renewed.Shared || renewed.URL == on.URL {
		t.Fatalf("a new link: %+v, %v", renewed, err)
	}
	if _, err := hub.Pages.OpenShared(ctx, "signups", first); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("the old link after a new one: %v", err)
	}

	off, err := hub.Pages.SetShare(ctx, "signups", p.ID, "off")
	if err != nil || off.Shared || off.URL != "" {
		t.Errorf("stopping: %+v, %v", off, err)
	}
	if _, err := hub.Pages.OpenShared(ctx, "signups", tokenOf(t, renewed.URL, "signups")); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("the link after sharing stopped: %v", err)
	}
	// "New link" pressed on a screen left open, after sharing was stopped elsewhere: it
	// doesn't turn sharing back on.
	if _, err := hub.Pages.SetShare(ctx, "signups", p.ID, "new"); !errors.Is(err, pages.ErrNotShared) {
		t.Errorf("a new link after stopping: %v, want ErrNotShared", err)
	}
	if now, _ := hub.Store.Page(ctx, p.ID); now.Shared() {
		t.Error("the page is shared again")
	}

	var in *pages.InputError
	if _, err := hub.Pages.SetShare(ctx, "signups", p.ID, "maybe"); !errors.As(err, &in) {
		t.Errorf("an unknown action: %v", err)
	}
	if _, err := hub.Pages.SetShare(ctx, "nope", p.ID, "on"); !errors.Is(err, pages.ErrNotFound) {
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
		if _, err := hub.Pages.SetShare(ctx, "signups", id, "on"); !errors.As(err, &in) {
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
	on, _ := hub.Pages.SetShare(ctx, "signups", p.ID, "on")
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
	on, _ := hub.Pages.SetShare(ctx, "signups", p.ID, "on")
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
	if _, err := hub.Pages.SetShare(ctx, "signups", p.ID, "on"); err != nil {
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
	if _, err := hub.Pages.SetShare(ctx, "signups", p.ID, "new"); err != nil {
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
	if _, err := hub.Pages.SetShare(ctx, "signups", p.ID, "on"); err != nil {
		t.Fatal(err)
	}
	seen, _ := hub.Pages.WaitChange(ctx, p.ID, store.Stamp{}, time.Second, anyone)
	start := time.Now()
	_, err := hub.Pages.WaitChange(ctx, p.ID, seen, 5*time.Second, func() bool {
		// Still allowed when asked; sharing stops before the wait goes on.
		if _, err := hub.Pages.SetShare(ctx, "signups", p.ID, "off"); err != nil {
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
