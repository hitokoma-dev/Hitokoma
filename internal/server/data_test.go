package server

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

const pushed = `{"data":{"n":57},"data_as_of":"2026-11-16T09:00:00Z","change_note":"9 more than last week."}`

func TestPushingDataOverHTTP(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	rec := th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", pushed)
	var out pages.PushOut
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("a push: %d %s", rec.Code, rec.Body.String())
	}
	if out.Name != "signups" || out.Freshness.DataAsOf != "2026-11-16T09:00:00Z" || out.Freshness.ChangeNote != "9 more than last week." {
		t.Errorf("the push's answer: %+v", out)
	}
	// The owner's page now gets the data, not the sample, with its freshness beside it.
	var view pages.View
	_ = json.Unmarshal(th.asOwner(t, "/p/signups/data").Body.Bytes(), &view)
	if view.Sample || string(view.Delivery.Data) != `{"n":57}` || view.DataRev != 1 || view.Freshness == nil || view.Freshness.RunStatus != "complete" {
		t.Errorf("the owner's data after a push: %+v", view)
	}

	cases := map[string]struct {
		body string
		code int
		want string
	}{
		"the wrong shape, with reasons": {`{"data":{"n":"many"},"data_as_of":"2026-11-16T09:00:00Z"}`, 422, `"reasons":["n: `},
		"no time":                       {`{"data":{"n":1}}`, 400, "data_as_of is required"},
		"a misspelled field":            {`{"data":{"n":1},"data_asof":"2026-11-16T09:00:00Z"}`, 400, "data_asof"},
		"not JSON":                      {`{`, 400, "isn't the JSON"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rec := th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", tc.body)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("status %d, want %d containing %q: %s", rec.Code, tc.code, tc.want, rec.Body.String())
			}
		})
	}
	if rec := th.asAgent(t, http.MethodPut, "/api/v1/pages/nope/data", pushed); rec.Code != http.StatusNotFound {
		t.Errorf("a push to no page: %d", rec.Code)
	}
	// The owner's session can't push, and nothing refused changed the page.
	rec = th.do(t, req{method: http.MethodPut, path: "/api/v1/pages/signups/data", body: pushed, cookie: th.cookie,
		headers: map[string]string{"Content-Type": "application/json"}})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("a push with a session: %d", rec.Code)
	}
	_ = json.Unmarshal(th.asOwner(t, "/p/signups/data").Body.Bytes(), &view)
	if string(view.Delivery.Data) != `{"n":57}` || view.DataRev != 1 {
		t.Errorf("after refused pushes: %+v", view)
	}
}

func TestEditingOverHTTP(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	rec := th.asAgent(t, http.MethodPatch, "/api/v1/pages/signups",
		`{"base_revision":1,"edits":[{"old":"return <p>{d.n}</p>","new":"return <p>{d.n} signups</p>"}]}`)
	var out pages.PageOut
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || out.Revision != 2 {
		t.Fatalf("an edit: %d %s", rec.Code, rec.Body.String())
	}
	for name, body := range map[string]string{
		"a stale revision": `{"base_revision":1,"title":"x"}`,
		"nothing":          `{"base_revision":2}`,
		"a broken page":    `{"base_revision":2,"source":"export default ("}`,
	} {
		if rec := th.asAgent(t, http.MethodPatch, "/api/v1/pages/signups", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d: %s", name, rec.Code, rec.Body.String())
		}
	}
	// The frame an open page holds is for the old layout now: it's told so, and the new
	// address gets the new code.
	p, _ := th.Store.PageByName(t.Context(), "signups")
	if rec := th.do(t, *th.frame(t, "signups", p.ID, 1)); !strings.Contains(rec.Body.String(), "ui/stale") {
		t.Error("the frame for the old layout should say it's stale")
	}
	if rec := th.do(t, *th.frame(t, "signups", p.ID, 2)); !strings.Contains(rec.Body.String(), "signups") || strings.Contains(rec.Body.String(), "ui/stale") {
		t.Error("the frame for the new layout should carry the new code")
	}
}

func TestDeletingAPage(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	body := `{"id":"` + p.ID + `"}`
	del := func(r req) *httptest.ResponseRecorder {
		r.method, r.path = http.MethodPost, "/p/signups/delete"
		if r.headers == nil {
			r.headers = map[string]string{"Content-Type": "application/json"}
		}
		return th.do(t, r)
	}
	for name, tc := range map[string]struct {
		r    req
		code int
	}{
		"signed out":    {req{body: body}, 401},
		"the hub's key": {req{body: body, headers: map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + th.Key}}, 401},
		// The page a screen was showing is named by its hidden id: another page's, or
		// none, deletes nothing.
		"another page's id":                  {req{body: `{"id":"pg_another"}`, cookie: th.cookie}, 400},
		"no id":                              {req{body: `{}`, cookie: th.cookie}, 400},
		"a form, as another site would send": {req{body: `id=` + p.ID, cookie: th.cookie, headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}}, 415},
		"from another site": {req{body: body, cookie: th.cookie,
			headers: map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site", "Origin": "https://attacker.example"}}, 403},
	} {
		if rec := del(tc.r); rec.Code != tc.code {
			t.Errorf("%s: status %d, want %d: %s", name, rec.Code, tc.code, rec.Body.String())
		}
	}
	if rec := th.asOwner(t, "/p/signups"); rec.Code != http.StatusOK {
		t.Fatalf("the page should still be there: %d", rec.Code)
	}
	if rec := del(req{body: body, cookie: th.cookie}); rec.Code != http.StatusNoContent {
		t.Fatalf("deleting it: %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/p/signups", "/p/signups/data", "/p/signups/events"} {
		if rec := th.asOwner(t, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s after the delete: %d", path, rec.Code)
		}
	}
	if rec := del(req{body: body, cookie: th.cookie}); rec.Code != http.StatusNotFound {
		t.Errorf("deleting it twice: %d", rec.Code)
	}
}

// stream opens a page's event stream on a real server and returns its events as they
// arrive: each one's "data:" line, or "tick".
func (th *testHub) stream(t *testing.T, name string, cookie *http.Cookie) (events <-chan string, status int) {
	t.Helper()
	return th.streamAt(t, "/p/"+name+"/events", cookie)
}

func (th *testHub) streamAt(t *testing.T, path string, cookies ...*http.Cookie) (events <-chan string, status int) {
	t.Helper()
	srv := httptest.NewServer(th.h)
	t.Cleanup(srv.Close)
	hr, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, nil)
	hr.Host = host
	for _, c := range cookies {
		if c != nil {
			hr.AddCookie(c)
		}
	}
	resp, err := http.DefaultClient.Do(hr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	ch := make(chan string, 16)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			switch line := sc.Text(); {
			case strings.HasPrefix(line, "event: tick"):
				ch <- "tick"
			case strings.HasPrefix(line, "data: {"):
				ch <- strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return ch, resp.StatusCode
}

func next(t *testing.T, events <-chan string) string {
	t.Helper()
	select {
	case e, ok := <-events:
		if !ok {
			return "(the stream ended)"
		}
		return e
	case <-time.After(3 * time.Second):
		t.Fatal("no event arrived")
		return ""
	}
}

// An open page hears when its page changed, and never what changed: an event carries the
// stamp, and the page fetches the data through the same check as before.
func TestThePagesEventStream(t *testing.T) {
	streamTick = 150 * time.Millisecond
	t.Cleanup(func() { streamTick = 25 * time.Second })
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	events, status := th.stream(t, "signups", th.cookie)
	if status != http.StatusOK {
		t.Fatalf("the stream: status %d", status)
	}
	// The first event says how things stand.
	if e := next(t, events); e != `{"page_id":"`+p.ID+`","layout_rev":1}` {
		t.Errorf("the first event: %s", e)
	}
	// With nothing to say, a tick keeps the stream open and tells the page it's alive.
	if e := next(t, events); e != "tick" {
		t.Errorf("want a tick, got %s", e)
	}

	th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", pushed)
	e := next(t, events)
	for e == "tick" {
		e = next(t, events)
	}
	if e != `{"page_id":"`+p.ID+`","layout_rev":1,"data_rev":1}` || strings.Contains(e, "57") {
		t.Errorf("after a push: %s", e)
	}
	th.asAgent(t, http.MethodPatch, "/api/v1/pages/signups", `{"base_revision":1,"title":"Signups"}`)
	for e = next(t, events); e == "tick"; e = next(t, events) {
	}
	if e != `{"page_id":"`+p.ID+`","layout_rev":2,"data_rev":1}` {
		t.Errorf("after an edit: %s", e)
	}

	// Deleted: the stream says so and ends.
	_ = th.Pages.Delete(t.Context(), "signups", p.ID)
	for e = next(t, events); e == "tick"; e = next(t, events) {
	}
	if e != `{"gone":true}` {
		t.Errorf("after a delete: %s", e)
	}
	if e := next(t, events); e != "(the stream ended)" {
		t.Errorf("the stream should end after the page is gone, got %s", e)
	}
}

func TestTheEventStreamNeedsTheOwner(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	if rec := th.do(t, req{path: "/p/signups/events"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", rec.Code)
	}
	if rec := th.asOwner(t, "/p/nope/events"); rec.Code != http.StatusNotFound {
		t.Errorf("a missing page: %d", rec.Code)
	}
	if rec := th.do(t, req{path: "/p/signups/events", cookie: th.cookie, host: "rebound.attacker.example:8080"}); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("by another name: %d", rec.Code)
	}
}

// Signing out ends an open stream before anything more is written to it.
func TestSigningOutEndsTheStream(t *testing.T) {
	streamTick = 100 * time.Millisecond
	t.Cleanup(func() { streamTick = 25 * time.Second })
	th := newHub(t)
	th.CreatePage(t, "signups")
	events, _ := th.stream(t, "signups", th.cookie)
	next(t, events) // how things stand
	if err := th.Store.SignOut(t.Context(), th.cookie.Value); err != nil {
		t.Fatal(err)
	}
	th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", pushed)
	for {
		e := next(t, events)
		if e == "(the stream ended)" {
			break
		}
		if e != "tick" {
			t.Fatalf("an event reached a signed-out stream: %s", e)
		}
	}
}

// The stream ends by itself after a while, so the browser reconnects and access is
// checked afresh.
func TestTheEventStreamEnds(t *testing.T) {
	streamTick, streamFor = 50*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { streamTick, streamFor = 25*time.Second, 5*time.Minute })
	th := newHub(t)
	th.CreatePage(t, "signups")
	events, _ := th.stream(t, "signups", th.cookie)
	start := time.Now()
	for next(t, events) != "(the stream ended)" {
	}
	if d := time.Since(start); d < 150*time.Millisecond || d > 2*time.Second {
		t.Errorf("the stream ended after %v, want about 200ms", d)
	}
}

var _ = testutil.PublicURL
