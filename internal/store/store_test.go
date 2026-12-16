package store_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

func open(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, dir
}

var layout = store.Layout{
	Title: "Signups", Style: "brief", Source: "src", CompiledJS: "js", KitHash: "k1",
	DataSchema: json.RawMessage(`{"type":"object"}`),
	SampleData: json.RawMessage(`{"headline":"42 people signed up","n":42}`),
}

func TestTheKeyIsMadeOnceAndReplaced(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	first, err := st.EnsureKey(ctx)
	if err != nil || first == "" {
		t.Fatalf("the first key: %q, %v", first, err)
	}
	// A second hub starting on the same database finds the key in place and is shown none.
	if again, err := st.EnsureKey(ctx); err != nil || again != "" {
		t.Errorf("a second EnsureKey: %q, %v; want no key", again, err)
	}
	if ok, _ := st.KeyValid(ctx, first); !ok {
		t.Error("the hub's key should be valid")
	}
	for _, bad := range []string{"", "hk_wrong", first[3:], "Bearer " + first} {
		if ok, _ := st.KeyValid(ctx, bad); ok {
			t.Errorf("%q should not be valid", bad)
		}
	}
	second, err := st.ReplaceKey(ctx)
	if err != nil || second == first {
		t.Fatalf("a new key: %q, %v", second, err)
	}
	if ok, _ := st.KeyValid(ctx, first); ok {
		t.Error("the old key should stop working when it's replaced")
	}
	if ok, _ := st.KeyValid(ctx, second); !ok {
		t.Error("the new key should be valid")
	}
}

// A new key is kept somewhere else too, while the database is held: if that fails the old
// key stays, so the two never disagree.
func TestANewKeyAndWhereItIsKeptChangeTogether(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	first, _ := st.EnsureKey(ctx)
	var kept string
	second, err := st.ReplaceKeyAnd(ctx, func(key string) error { kept = key; return nil })
	if err != nil || kept != second || second == first {
		t.Fatalf("a new key: kept %q, returned %q, %v", kept, second, err)
	}
	if ok, _ := st.KeyValid(ctx, first); ok {
		t.Error("the old key should stop working")
	}
	_, err = st.ReplaceKeyAnd(ctx, func(string) error { return errors.New("the disk is full") })
	if err == nil {
		t.Fatal("a key that couldn't be kept should not replace the old one")
	}
	if ok, _ := st.KeyValid(ctx, second); !ok {
		t.Error("the key in force should still work after a replacement that failed")
	}
}

func TestASignInLinkWorksOnce(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	link, err := st.NewSignInLink(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	session, err := st.SignIn(ctx, link, time.Hour)
	if err != nil || session == "" || session == link {
		t.Fatalf("sign in: %q, %v", session, err)
	}
	if live, _ := st.SessionLive(ctx, session); !live {
		t.Error("the session should be live")
	}
	if _, err := st.SignIn(ctx, link, time.Hour); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a used link: %v, want ErrNotFound", err)
	}
	// The link's token is not a session, and an unknown token is neither.
	for _, bad := range []string{link, "", "nope"} {
		if live, _ := st.SessionLive(ctx, bad); live {
			t.Errorf("%q should not be a session", bad)
		}
	}

	expired, _ := st.NewSignInLink(ctx, -time.Second)
	if _, err := st.SignIn(ctx, expired, time.Hour); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an expired link: %v, want ErrNotFound", err)
	}
	short, _ := st.NewSignInLink(ctx, time.Minute)
	gone, _ := st.SignIn(ctx, short, -time.Second)
	if live, _ := st.SessionLive(ctx, gone); live {
		t.Error("an expired session should not be live")
	}
}

func TestSigningOut(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	var sessions []string
	for range 2 {
		link, _ := st.NewSignInLink(ctx, time.Minute)
		s, err := st.SignIn(ctx, link, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, s)
	}
	if err := st.SignOut(ctx, sessions[0]); err != nil {
		t.Fatal(err)
	}
	if live, _ := st.SessionLive(ctx, sessions[0]); live {
		t.Error("a signed-out session should not be live")
	}
	if live, _ := st.SessionLive(ctx, sessions[1]); !live {
		t.Error("signing out one browser should leave the other signed in")
	}
	unused, _ := st.NewSignInLink(ctx, time.Minute)
	n, err := st.SignOutEverywhere(ctx)
	if err != nil || n != 1 {
		t.Errorf("signing out everywhere ended %d sessions, %v; want 1", n, err)
	}
	if live, _ := st.SessionLive(ctx, sessions[1]); live {
		t.Error("signing out everywhere should end every session")
	}
	if _, err := st.SignIn(ctx, unused, time.Hour); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("signing out everywhere should void unused links: %v", err)
	}
}

func TestPages(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	p, err := st.CreatePage(ctx, "signups", "growth-bot", layout)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == "" || p.Name != "signups" || p.Agent != "growth-bot" || p.LayoutRev != 1 || p.Shared() {
		t.Errorf("the new page: %+v", p)
	}
	if _, err := st.CreatePage(ctx, "signups", "other", layout); !errors.Is(err, store.ErrNameTaken) {
		t.Errorf("a name in use: %v, want ErrNameTaken", err)
	}
	byName, err := st.PageByName(ctx, "signups")
	if err != nil || byName.ID != p.ID || string(byName.SampleData) != string(layout.SampleData) {
		t.Errorf("by name: %+v, %v", byName, err)
	}
	if _, err := st.PageByName(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a missing page: %v, want ErrNotFound", err)
	}

	// Until data arrives, a list shows the sample's headline and no data.
	listed, err := st.ListPages(ctx)
	if err != nil || len(listed) != 1 {
		t.Fatalf("the list: %v, %v", listed, err)
	}
	if l := listed[0]; l.HasData || l.Headline != "42 people signed up" || l.RunStatus != "" {
		t.Errorf("listed before data: %+v", l)
	}
	if _, _, found, err := st.PageWithData(ctx, "signups"); err != nil || found {
		t.Errorf("before data: found %v, %v", found, err)
	}
}

// A page made with its data is one write: the page and the data are there together, each
// at its first revision, and a page whose data can't be stored isn't made.
func TestCreatePageWithData(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	asOf := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	first := store.DataUpdate{
		Data: json.RawMessage(`{"headline":"57 people signed up","n":57}`), DataAsOf: asOf, RunStatus: store.RunComplete,
	}
	p, d, err := st.CreatePageWithData(ctx, "signups", "growth-bot", layout, &first)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "signups" || p.LayoutRev != 1 || string(p.SampleData) != string(layout.SampleData) {
		t.Errorf("the new page: %+v", p)
	}
	if string(d.Data) != string(first.Data) || !d.DataAsOf.Equal(asOf) || d.Revision != 1 || d.ReceivedAt.IsZero() ||
		d.RunStatus != store.RunComplete {
		t.Errorf("its data: %+v", d)
	}
	// A list shows the data's headline at once, not the sample's.
	listed, err := st.ListPages(ctx)
	if err != nil || len(listed) != 1 || !listed[0].HasData || listed[0].Headline != "57 people signed up" {
		t.Errorf("listed: %+v, %v", listed, err)
	}
	// A later push is the data's second revision and leaves the layout's alone.
	next := first
	next.Data = json.RawMessage(`{"headline":"61 people signed up","n":61}`)
	d2, err := st.PutData(ctx, p.ID, 1, next)
	if err != nil || d2.Revision != 2 {
		t.Errorf("a push after create: %+v, %v", d2, err)
	}
	if again, _ := st.PageByName(ctx, "signups"); again.LayoutRev != 1 {
		t.Errorf("a push changed the layout's revision: %d", again.LayoutRev)
	}

	// The control: with no data, a page is made alone.
	alone, none, err := st.CreatePageWithData(ctx, "alone", "growth-bot", layout, nil)
	if err != nil || alone.LayoutRev != 1 || none.Data != nil || none.Revision != 0 {
		t.Errorf("a page without data: %+v, %+v, %v", alone, none, err)
	}
	// Data the store refuses (a run status it doesn't know) takes the page with it.
	bad := first
	bad.RunStatus = "nonsense"
	if _, _, err := st.CreatePageWithData(ctx, "half", "growth-bot", layout, &bad); err == nil {
		t.Fatal("data the store can't keep should fail the create")
	}
	if _, err := st.PageByName(ctx, "half"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a page whose data wasn't stored was kept: %v", err)
	}
	// And the name is free again.
	if _, _, err := st.CreatePageWithData(ctx, "half", "growth-bot", layout, &first); err != nil {
		t.Errorf("the name of a page that wasn't made: %v", err)
	}
	// A taken name is still ErrNameTaken, and stores no data for anyone.
	if _, _, err := st.CreatePageWithData(ctx, "signups", "other", layout, &next); !errors.Is(err, store.ErrNameTaken) {
		t.Errorf("a name in use: %v, want ErrNameTaken", err)
	}
	if kept, _ := st.PageData(ctx, p.ID); string(kept.Data) != string(next.Data) || kept.Revision != 2 {
		t.Errorf("a refused create changed another page's data: %+v", kept)
	}
}

func TestData(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	p, _ := st.CreatePage(ctx, "signups", "growth-bot", layout)
	asOf := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)

	d, err := st.PutData(ctx, p.ID, 1, store.DataUpdate{
		Data: json.RawMessage(`{"headline":"57 people signed up","n":57}`), DataAsOf: asOf, RunStatus: store.RunComplete,
	})
	if err != nil || d.Revision != 1 || !d.DataAsOf.Equal(asOf) {
		t.Fatalf("the first push: %+v, %v", d, err)
	}
	// A failed run keeps the last good data and when it was from.
	d, err = st.PutData(ctx, p.ID, 1, store.DataUpdate{RunStatus: store.RunFailed, ChangeNote: "The source was down."})
	if err != nil || d.Revision != 2 || d.RunStatus != store.RunFailed || !d.DataAsOf.Equal(asOf) ||
		string(d.Data) != `{"headline":"57 people signed up","n":57}` {
		t.Errorf("after a failed run: %+v, %v", d, err)
	}
	// A push checked against a layout that has since changed is refused.
	if _, err := st.PutData(ctx, p.ID, 2, store.DataUpdate{Data: json.RawMessage(`{}`), DataAsOf: asOf, RunStatus: store.RunComplete}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a push for another layout: %v, want ErrConflict", err)
	}
	if _, err := st.PutData(ctx, "pg_nope", 1, store.DataUpdate{RunStatus: store.RunFailed}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a push to no page: %v, want ErrNotFound", err)
	}

	page, got, found, err := st.PageWithData(ctx, "signups")
	if err != nil || !found || page.ID != p.ID || got.Revision != 2 {
		t.Errorf("the page with its data: %+v %+v %v %v", page.ID, got, found, err)
	}
	stamp, err := st.StampOf(ctx, p.ID)
	if err != nil || stamp.LayoutRev != 1 || stamp.DataRev != 2 {
		t.Errorf("the stamp: %+v, %v", stamp, err)
	}
	listed, _ := st.ListPages(ctx)
	if l := listed[0]; !l.HasData || l.Headline != "57 people signed up" || l.RunStatus != store.RunFailed {
		t.Errorf("listed with data: %+v", l)
	}
}

func TestSettings(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	if v, err := st.Setting(ctx, store.SettingPublicURL); err != nil || v != "" {
		t.Errorf("a setting never set: %q, %v", v, err)
	}
	for _, want := range []string{"http://127.0.0.1:8080", "https://pages.example.com"} {
		if err := st.SetSetting(ctx, store.SettingPublicURL, want); err != nil {
			t.Fatal(err)
		}
		if v, _ := st.Setting(ctx, store.SettingPublicURL); v != want {
			t.Errorf("the setting is %q, want %q", v, want)
		}
	}
}

// A command run beside the hub never makes a database: run in the wrong directory, it
// would otherwise print a link to an empty hub that isn't running.
func TestACommandNeedsTheHubsDatabase(t *testing.T) {
	if _, err := store.OpenForCommand(t.Context(), t.TempDir()); !errors.Is(err, store.ErrNoDatabase) {
		t.Fatalf("no database: %v, want ErrNoDatabase", err)
	}
	_, dir := open(t)
	cmd, err := store.OpenForCommand(t.Context(), dir)
	if err != nil {
		t.Fatalf("beside the hub: %v", err)
	}
	_ = cmd.Close()

	// A file the hub never set up isn't its database, and a command writes nothing to it.
	empty := t.TempDir()
	path := filepath.Join(empty, store.File)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenForCommand(t.Context(), empty); !errors.Is(err, store.ErrNoDatabase) {
		t.Errorf("an empty file: %v, want ErrNoDatabase", err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Errorf("a command wrote to a file that wasn't the hub's: %v, %v", info, err)
	}
}

// The hub and a command write at once without either failing: transactions take the write
// lock when they start, so each waits its turn.
func TestTheHubAndACommandTakeTurns(t *testing.T) {
	hub, dir := open(t)
	cmd, err := store.OpenForCommand(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Close() })

	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for _, st := range []*store.Store{hub, cmd} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				link, err := st.NewSignInLink(context.Background(), time.Minute)
				if err == nil {
					_, err = st.SignIn(context.Background(), link, time.Hour)
				}
				if err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("a write failed: %v", err)
	}
}

// Only the hub upgrades a database, and nothing runs on one from a newer Hitokoma.
func TestOlderAndNewerDatabases(t *testing.T) {
	hub, dir := open(t)
	_ = hub.Close()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, store.File))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// A migration this binary has that the database hasn't applied: an older database.
	if _, err := db.ExecContext(t.Context(), `DELETE FROM schema_migrations`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenForCommand(t.Context(), dir); !errors.Is(err, store.ErrOlderDatabase) {
		t.Errorf("a command on an older database: %v, want ErrOlderDatabase", err)
	}
	// A migration the database applied that this binary doesn't know: a newer database.
	if _, err := db.ExecContext(t.Context(),
		`INSERT INTO schema_migrations (name, applied_at) VALUES ('999_future.sql', '2030-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	for name, openIt := range map[string]func(context.Context, string) (*store.Store, error){
		"the hub": store.Open, "a command": store.OpenForCommand,
	} {
		if _, err := openIt(t.Context(), dir); !errors.Is(err, store.ErrNewerDatabase) {
			t.Errorf("%s on a newer database: %v, want ErrNewerDatabase", name, err)
		}
	}
}

func TestAnEdit(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	p, _ := st.CreatePage(ctx, "signups", "growth-bot", layout)
	asOf := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	always := func(json.RawMessage) bool { return true }
	never := func(json.RawMessage) bool { return false }
	next := layout
	next.Title, next.Source = "Signups, weekly", "src2"

	// With no data yet there's nothing to keep or clear, whatever the new shape.
	got, _, found, err := st.UpdateLayout(ctx, p.ID, 1, store.LayoutChange{Layout: next}, never)
	if err != nil || found || got.LayoutRev != 2 || got.Title != "Signups, weekly" || got.Source != "src2" {
		t.Fatalf("the first edit: %+v, %v", got, err)
	}
	// An edit built on a layout that has since changed is refused, and changes nothing.
	if _, _, _, err := st.UpdateLayout(ctx, p.ID, 1, store.LayoutChange{Layout: layout}, always); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a stale edit: %v, want ErrConflict", err)
	}
	if _, _, _, err := st.UpdateLayout(ctx, "pg_nope", 1, store.LayoutChange{Layout: layout}, always); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an edit to no page: %v, want ErrNotFound", err)
	}

	data := json.RawMessage(`{"headline":"57 people signed up","n":57}`)
	if _, err := st.PutData(ctx, p.ID, 2, store.DataUpdate{Data: data, DataAsOf: asOf, RunStatus: store.RunComplete}); err != nil {
		t.Fatal(err)
	}
	// Data that still fits is kept.
	// The answer carries the page and its data as this edit left them.
	if after, d, found, err := st.UpdateLayout(ctx, p.ID, 2, store.LayoutChange{Layout: next}, always); err != nil ||
		after.LayoutRev != 3 || !found || string(d.Data) != string(data) {
		t.Fatalf("an edit the data fits: %+v %+v %v %v", after.LayoutRev, d, found, err)
	}
	if d, _ := st.PageData(ctx, p.ID); string(d.Data) != string(data) || d.Revision != 1 {
		t.Errorf("data that fits should be untouched: %+v", d)
	}
	// Data that no longer fits refuses the edit, and nothing is written: not even the layout.
	if _, _, _, err := st.UpdateLayout(ctx, p.ID, 3, store.LayoutChange{Layout: layout}, never); !errors.Is(err, store.ErrDataUnfit) {
		t.Errorf("an edit that orphans the data: %v, want ErrDataUnfit", err)
	}
	if now, _ := st.Page(ctx, p.ID); now.LayoutRev != 3 || now.Title != "Signups, weekly" {
		t.Errorf("a refused edit changed the page: %+v", now)
	}
	// With data in the new shape, layout and data change together.
	fresh := json.RawMessage(`{"headline":"new shape","rows":[]}`)
	got, withIt, _, err := st.UpdateLayout(ctx, p.ID, 3, store.LayoutChange{
		Layout: layout, Data: &store.DataUpdate{Data: fresh, DataAsOf: asOf.Add(time.Hour), RunStatus: store.RunComplete},
	}, never)
	if err != nil || got.LayoutRev != 4 || string(withIt.Data) != string(fresh) {
		t.Fatalf("an edit with its data: %+v, %v", got, err)
	}
	if d, _ := st.PageData(ctx, p.ID); string(d.Data) != string(fresh) || d.Revision != 2 || d.ClearedAtRev != 0 {
		t.Errorf("the data after an edit that brought its own: %+v", d)
	}
	// Told to clear, the edit goes through and the data is gone, with a note of which edit.
	if _, gone, found, err := st.UpdateLayout(ctx, p.ID, 4, store.LayoutChange{Layout: next, Clear: true}, never); err != nil ||
		!found || gone.Data != nil || gone.ClearedAtRev != 5 {
		t.Fatalf("an edit told to clear: %+v %v %v", gone, found, err)
	}
	d, err := st.PageData(ctx, p.ID)
	if err != nil || d.Data != nil || d.ClearedAtRev != 5 || d.Revision != 3 || !d.DataAsOf.IsZero() {
		t.Errorf("cleared data: %+v, %v", d, err)
	}
	// A push in the new shape brings the page back, and forgets the clearing.
	if d, _ := st.PutData(ctx, p.ID, 5, store.DataUpdate{Data: data, DataAsOf: asOf, RunStatus: store.RunComplete}); d.ClearedAtRev != 0 {
		t.Errorf("a push after a clearing: %+v", d)
	}
}

func TestDeletingAPageRemovesEverything(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	p, _ := st.CreatePage(ctx, "signups", "growth-bot", layout)
	if _, err := st.PutData(ctx, p.ID, 1, store.DataUpdate{Data: json.RawMessage(`{}`), DataAsOf: time.Now(), RunStatus: store.RunComplete}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeletePage(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PageByName(ctx, "signups"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the page after deleting it: %v", err)
	}
	if _, err := st.PageData(ctx, p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("its data after deleting it: %v", err)
	}
	if err := st.DeletePage(ctx, p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleting it twice: %v, want ErrNotFound", err)
	}
	// The name is free again, and the new page is another page: its id differs.
	again, err := st.CreatePage(ctx, "signups", "growth-bot", layout)
	if err != nil || again.ID == p.ID || again.LayoutRev != 1 {
		t.Errorf("a new page under the old name: %+v, %v", again, err)
	}
}

func TestSharing(t *testing.T) {
	st, _ := open(t)
	ctx := t.Context()
	p, _ := st.CreatePage(ctx, "signups", "growth-bot", layout)
	if p.OpensWith("") || p.ShareToken() != "" {
		t.Error("a page that isn't shared opens with nothing")
	}
	// A new link is for a page that has one: pressed late, it can't turn sharing on.
	if _, err := st.Share(ctx, p.ID, true, false); !errors.Is(err, store.ErrNotShared) {
		t.Errorf("a new link for a page that isn't shared: %v, want ErrNotShared", err)
	}
	shared, err := st.Share(ctx, p.ID, false, false)
	first := shared.ShareToken()
	if err != nil || len(first) < 40 {
		t.Fatalf("sharing: %q, %v", first, err)
	}
	if again, _ := st.Share(ctx, p.ID, false, true); again.ShareToken() != first || again.ShowsState {
		t.Error("a page that's shared keeps its link and its choice")
	}
	p, _ = st.Page(ctx, p.ID)
	if !p.Shared() || !p.OpensWith(first) || p.OpensWith(first+"x") || p.OpensWith("") || p.ShareToken() != first {
		t.Errorf("the shared page: shared %v", p.Shared())
	}
	if listed, _ := st.ListPages(ctx); len(listed) != 1 || !listed[0].Shared {
		t.Errorf("the list: %+v", listed)
	}

	renewed, err := st.Share(ctx, p.ID, true, false)
	second := renewed.ShareToken()
	if err != nil || second == first {
		t.Fatalf("a new link: %v", err)
	}
	p, _ = st.PageByName(ctx, "signups")
	if p.OpensWith(first) || !p.OpensWith(second) {
		t.Error("the old link should stop and the new one work")
	}

	if off, err := st.Unshare(ctx, p.ID); err != nil || off.Shared() {
		t.Fatal(err)
	}
	p, _, _, _ = st.PageWithData(ctx, "signups")
	if p.Shared() || p.OpensWith(second) {
		t.Error("an unshared page opens with nothing")
	}
	if listed, _ := st.ListPages(ctx); listed[0].Shared {
		t.Error("the list still says shared")
	}
	if _, err := st.Share(ctx, "pg_nope", false, false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("sharing no page: %v", err)
	}
	if _, err := st.Unshare(ctx, "pg_nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unsharing no page: %v", err)
	}
}

// A database made before share links existed is brought up to date by the hub, and keeps
// what it held. It's built here from the first migration as it was released, not from
// today's schema.
func TestADatabaseFromBeforeShareLinks(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	first, err := os.ReadFile("migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, store.File)+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		string(first),
		`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`,
		`INSERT INTO schema_migrations VALUES ('001_init.sql', '2026-11-20T10:00:00Z')`,
		`INSERT INTO pages (id, name, agent, title, style, source, compiled_js, kit_hash, data_schema, sample_data, created_at, updated_at)
			VALUES ('pg_old', 'signups', 'growth-bot', 'Signups', 'brief', 'src', 'js', 'k1', '{"type":"object"}', '{"n":42}',
				'2026-11-20T10:00:00Z', '2026-11-20T10:00:00Z')`,
		`INSERT INTO page_data (page_id, data, data_as_of, run_status, received_at, revision)
			VALUES ('pg_old', '{"n":57}', '2026-11-20T11:00:00Z', 'complete', '2026-11-20T11:00:05Z', 3)`,
		`INSERT INTO messages (page_id, role, body, created_at) VALUES ('pg_old', 'owner', 'Why did it drop?', '2026-11-20T12:00:00Z')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("building the older database: %v\n%.80s", err, q)
		}
	}
	_ = db.Close()

	if _, err := store.OpenForCommand(ctx, dir); !errors.Is(err, store.ErrOlderDatabase) {
		t.Errorf("a command before the hub has upgraded it: %v, want ErrOlderDatabase", err)
	}
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatalf("the hub on a database from before share links: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p, d, found, err := st.PageWithData(ctx, "signups")
	if err != nil || p.ID != "pg_old" || p.Shared() || !found || string(d.Data) != `{"n":57}` || d.Revision != 3 {
		t.Fatalf("the page after the upgrade: %v, shared %v, data %s", err, p.Shared(), d.Data)
	}
	shared, err := st.Share(ctx, p.ID, false, false)
	if err != nil || shared.ShareToken() == "" {
		t.Errorf("sharing after the upgrade: %v", err)
	}
	listed, err := st.ListPages(ctx)
	if err != nil || len(listed) != 1 || !listed[0].Shared || listed[0].Waiting != 1 {
		t.Errorf("the list after the upgrade, with its message still waiting: %+v, %v", listed, err)
	}
	// A command opens it now.
	cmd, err := store.OpenForCommand(ctx, dir)
	if err != nil {
		t.Fatalf("a command after the upgrade: %v", err)
	}
	_ = cmd.Close()
}

// A database from 0.2.0, before what visitors see of the owner's state was a choice: a
// link already out keeps showing it, and is marked as shared before the choice, so the
// owner's dialog can say so; a page that wasn't shared starts hidden. Visitors' revisions
// start at the state's own, so a tab left open across the upgrade sees none fall. It's
// built from the migrations 0.2.0 shipped, not from today's schema.
func TestADatabaseFromBeforeTheChoiceOfWhatVisitorsSee(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, store.File)+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	qs := []string{`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`}
	for _, name := range []string{"001_init.sql", "002_share_link.sql", "003_page_state.sql", "004_oauth.sql"} {
		body, err := os.ReadFile(filepath.Join("migrations", name)) //nolint:gosec // one of the four names above
		if err != nil {
			t.Fatal(err)
		}
		qs = append(qs, string(body), `INSERT INTO schema_migrations VALUES ('`+name+`', '2026-12-01T10:00:00Z')`)
	}
	for _, id := range []string{"pg_shared", "pg_private"} {
		qs = append(qs,
			`INSERT INTO pages (id, name, agent, title, style, source, compiled_js, kit_hash, data_schema, sample_data, created_at, updated_at)
				VALUES ('`+id+`', '`+strings.TrimPrefix(id, "pg_")+`', 'bot', 'T', 'app', 'src', 'js', 'k1', '{"type":"object"}', '{}',
					'2026-12-01T10:00:00Z', '2026-12-01T10:00:00Z')`,
			`INSERT INTO page_data (page_id, data, data_as_of, run_status, received_at, revision)
				VALUES ('`+id+`', '{}', '2026-12-01T11:00:00Z', 'complete', '2026-12-01T11:00:05Z', 1)`,
			`INSERT INTO page_state (page_id, state, revision, saved_at) VALUES ('`+id+`', '{"picks":["oats"]}', 7, '2026-12-01T12:00:00Z')`)
	}
	qs = append(qs, `UPDATE pages SET share_token = 'a-token-from-before-the-upgrade-0123456789abcdef' WHERE id = 'pg_shared'`)
	for _, q := range qs {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("building the 0.2.0 database: %v\n%.80s", err, q)
		}
	}
	_ = db.Close()

	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatalf("the hub on a 0.2.0 database: %v", err)
	}
	shared, _ := st.PageByName(ctx, "shared")
	if !shared.Shared() || !shared.ShowsState || !shared.ShareLegacy || shared.VisitorStateRev != 7 {
		t.Errorf("a link shared before the upgrade: shows %v, legacy %v, visitors' rev %d",
			shared.ShowsState, shared.ShareLegacy, shared.VisitorStateRev)
	}
	private, _ := st.PageByName(ctx, "private")
	if private.Shared() || private.ShowsState || private.ShareLegacy || private.VisitorStateRev != 0 {
		t.Errorf("a page that wasn't shared: shows %v, legacy %v, visitors' rev %d",
			private.ShowsState, private.ShareLegacy, private.VisitorStateRev)
	}
	// The owner's next save reaches the old link's visitors as before.
	if _, err := st.PutState(ctx, shared.ID, 1, []byte(`{"picks":[]}`)); err != nil {
		t.Fatal(err)
	}
	if stamp, _ := st.StampOf(ctx, shared.ID); stamp.StateRev != 8 || stamp.VisitorStateRev != 8 {
		t.Errorf("after a save on the old link: %+v", stamp)
	}
	// A new link keeps the choice and the mark; making the choice clears the mark.
	renewed, err := st.Share(ctx, shared.ID, true, false)
	if err != nil || !renewed.ShowsState || !renewed.ShareLegacy {
		t.Errorf("a new link for the old one: shows %v, legacy %v, %v", renewed.ShowsState, renewed.ShareLegacy, err)
	}
	chosen, err := st.ShowState(ctx, shared.ID, true, renewed.ShareRev)
	if err != nil || !chosen.ShowsState || chosen.ShareLegacy || chosen.VisitorStateRev != 8 {
		t.Errorf("choosing to keep it shown: legacy %v, visitors' rev %d, %v", chosen.ShareLegacy, chosen.VisitorStateRev, err)
	}
	_ = st.Close()
	again, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatalf("opening it again: %v", err)
	}
	_ = again.Close()
	cmd, err := store.OpenForCommand(ctx, dir)
	if err != nil {
		t.Fatalf("a command after the upgrade: %v", err)
	}
	_ = cmd.Close()
}

// ownerSession signs the owner in and returns the session's cookie value.
func ownerSession(t *testing.T, st *store.Store) string {
	t.Helper()
	link, err := st.NewSignInLink(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	session, err := st.SignIn(t.Context(), link, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

const pkceVerifier = "a-verifier-long-enough-for-pkce-0123456789abcdefghijk"

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// oauthGrant allows an app and returns its code and the verifier that goes with it.
func oauthGrant(t *testing.T, st *store.Store, codeTTL time.Duration) (code, verifier string) {
	t.Helper()
	code, err := st.Grant(t.Context(), ownerSession(t, st), store.OAuthGrant{ClientID: "c", ClientName: "ChatGPT",
		RedirectHost: "chatgpt.com", Resource: "https://hub.example/mcp"}, pkceChallenge(pkceVerifier),
		"https://chatgpt.com/cb", codeTTL)
	if err != nil {
		t.Fatal(err)
	}
	return code, pkceVerifier
}

// An Allow pressed in a session that has since ended makes nothing.
func TestAGrantNeedsALiveSession(t *testing.T) {
	st, _ := open(t)
	session := ownerSession(t, st)
	if _, err := st.SignOutEverywhere(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, err := st.Grant(t.Context(), session, store.OAuthGrant{ClientID: "c", ClientName: "ChatGPT",
		RedirectHost: "chatgpt.com", Resource: "https://hub.example/mcp"}, pkceChallenge(pkceVerifier), "https://chatgpt.com/cb", time.Minute)
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a grant after signing out: %v", err)
	}
	if grants, _ := st.Grants(t.Context()); len(grants) != 0 {
		t.Errorf("grants: %+v", grants)
	}
}

// A copy of a used code without the app's verifier ends nothing; with it, it ends the
// grant. A verifier too short to be one is refused, even when it hashes right.
func TestAUsedCodeEndsItsGrantOnlyWithTheVerifier(t *testing.T) {
	st, _ := open(t)
	code, verifier := oauthGrant(t, st, time.Minute)
	tokens, err := st.ExchangeCode(t.Context(), code, "c", "", verifier, "", time.Hour, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ExchangeCode(t.Context(), code, "c", "", "not-the-verifier-0123456789abcdefghijklmnopqrstuv", "", time.Hour, time.Hour); !errors.Is(err, store.ErrInvalidGrant) {
		t.Errorf("a used code with a wrong verifier: %v", err)
	}
	if _, _, err := st.AccessLive(t.Context(), tokens.Access, "https://hub.example/mcp"); err != nil {
		t.Errorf("a wrong verifier ended the app's access: %v", err)
	}
	if _, err := st.ExchangeCode(t.Context(), code, "c", "", verifier, "", time.Hour, time.Hour); !errors.Is(err, store.ErrInvalidGrant) {
		t.Errorf("a used code with its verifier: %v", err)
	}
	if _, _, err := st.AccessLive(t.Context(), tokens.Access, "https://hub.example/mcp"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the code's replay left the app's access: %v", err)
	}

	short := "x"
	code, err = st.Grant(t.Context(), ownerSession(t, st), store.OAuthGrant{ClientID: "c", ClientName: "ChatGPT",
		RedirectHost: "chatgpt.com", Resource: "https://hub.example/mcp"}, pkceChallenge(short), "https://chatgpt.com/cb", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ExchangeCode(t.Context(), code, "c", "", short, "", time.Hour, time.Hour); !errors.Is(err, store.ErrInvalidGrant) {
		t.Errorf("a one-character verifier: %v", err)
	}
}

// A refresh token a thief renewed is still caught when the app presents it after its own
// expiry: a used refresh token is kept a refresh lifetime past its use.
func TestAStolenRefreshIsCaughtAfterTheOriginalExpires(t *testing.T) {
	st, _ := open(t)
	code, verifier := oauthGrant(t, st, time.Minute)
	original, err := st.ExchangeCode(t.Context(), code, "c", "", verifier, "", time.Hour, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	stolen, err := st.ExchangeRefresh(t.Context(), original.Refresh, "c", "", time.Hour, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2100 * time.Millisecond) // past the original's own expiry
	oauthGrant(t, st, time.Minute)      // another Allow sweeps what has expired
	if _, err := st.ExchangeRefresh(t.Context(), original.Refresh, "c", "", time.Hour, time.Hour); !errors.Is(err, store.ErrInvalidGrant) {
		t.Errorf("the original, presented again: %v", err)
	}
	if _, _, err := st.AccessLive(t.Context(), stolen.Access, "https://hub.example/mcp"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the thief's token outlived the replay: %v", err)
	}
}

// Two trades of one code at once: one gets tokens, and the other, a copy of the code, ends
// the grant, so neither app keeps access.
func TestACodeTradedTwiceAtOnceEndsItsGrant(t *testing.T) {
	st, _ := open(t)
	code, verifier := oauthGrant(t, st, time.Minute)
	var wg sync.WaitGroup
	results := make([]store.OAuthTokens, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			results[i], errs[i] = st.ExchangeCode(t.Context(), code, "c", "", verifier, "", time.Hour, time.Hour)
		})
	}
	wg.Wait()
	won := 0
	for i, err := range errs {
		switch {
		case err == nil:
			won++
			if _, _, err := st.AccessLive(t.Context(), results[i].Access, "https://hub.example/mcp"); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("the winner's token after the replay: %v", err)
			}
		case !errors.Is(err, store.ErrInvalidGrant):
			t.Errorf("the loser: %v", err)
		}
	}
	if won != 1 {
		t.Errorf("%d trades of one code worked", won)
	}
	if grants, _ := st.Grants(t.Context()); len(grants) != 0 {
		t.Errorf("the grant outlived the replay: %+v", grants)
	}
}

// Codes and access tokens expire; a wrong resource is refused.
func TestOAuthExpiry(t *testing.T) {
	st, _ := open(t)
	code, verifier := oauthGrant(t, st, -time.Second)
	if _, err := st.ExchangeCode(t.Context(), code, "c", "", verifier, "", time.Hour, time.Hour); !errors.Is(err, store.ErrInvalidGrant) {
		t.Errorf("an expired code: %v", err)
	}
	code, verifier = oauthGrant(t, st, time.Minute)
	if _, err := st.ExchangeCode(t.Context(), code, "c", "", verifier, "https://other.example/mcp", time.Hour, time.Hour); !errors.Is(err, store.ErrInvalidGrant) {
		t.Errorf("another resource: %v", err)
	}
	tokens, err := st.ExchangeCode(t.Context(), code, "c", "", verifier, "", -time.Second, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AccessLive(t.Context(), tokens.Access, "https://hub.example/mcp"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an expired access token: %v", err)
	}
}

// Signing out everywhere disconnects every app too: its tokens and its unused codes.
func TestSignOutEverywhereEndsApps(t *testing.T) {
	st, _ := open(t)
	code, verifier := oauthGrant(t, st, time.Minute)
	tokens, err := st.ExchangeCode(t.Context(), code, "c", "", verifier, "", time.Hour, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	unused, verifier2 := oauthGrant(t, st, time.Minute)
	if _, err := st.SignOutEverywhere(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AccessLive(t.Context(), tokens.Access, "https://hub.example/mcp"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an app's token after signing out everywhere: %v", err)
	}
	if _, err := st.ExchangeRefresh(t.Context(), tokens.Refresh, "c", "", time.Hour, time.Hour); !errors.Is(err, store.ErrInvalidGrant) {
		t.Errorf("an app's refresh after signing out everywhere: %v", err)
	}
	if _, err := st.ExchangeCode(t.Context(), unused, "c", "", verifier2, "", time.Hour, time.Hour); !errors.Is(err, store.ErrInvalidGrant) {
		t.Errorf("an unused code after signing out everywhere: %v", err)
	}
}
