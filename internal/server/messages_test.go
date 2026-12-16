package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
)

// ownerSends is the owner's chat posting a message.
func (th *testHub) ownerSends(t *testing.T, name, body string) *httptest.ResponseRecorder {
	t.Helper()
	return th.do(t, req{method: http.MethodPost, path: "/p/" + name + "/messages", cookie: th.cookie, headers: jsonBody, body: body})
}

func collected(t *testing.T, rec *httptest.ResponseRecorder) []pages.MessageOut {
	t.Helper()
	var out struct {
		Messages []pages.MessageOut `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || out.Messages == nil {
		t.Fatalf("a collect: %d %s", rec.Code, rec.Body.String())
	}
	return out.Messages
}

func TestTheOwnersChatOverHTTP(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	rec := th.ownerSends(t, "signups", `{"id":"`+p.ID+`","key":"m-1","text":"Why did it drop?"}`)
	var sent pages.ChatMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &sent); err != nil || rec.Code != http.StatusCreated || sent.From != "you" || sent.ID == 0 {
		t.Fatalf("a send: %d %s", rec.Code, rec.Body.String())
	}
	var chat pages.Chat
	rec = th.asOwner(t, "/p/signups/messages?id="+p.ID)
	if err := json.Unmarshal(rec.Body.Bytes(), &chat); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("the chat: %d %s", rec.Code, rec.Body.String())
	}
	if chat.PageID != p.ID || chat.Answers != pages.AnswersNever || chat.Waiting != 1 || len(chat.Messages) != 1 || chat.Messages[0].Text != "Why did it drop?" {
		t.Errorf("the chat: %+v", chat)
	}
	if rec := th.asOwner(t, "/p/signups/messages?id="+p.ID+"&after="+strconv.FormatInt(sent.ID, 10)); !strings.Contains(rec.Body.String(), `"messages":[]`) {
		t.Errorf("the chat after its last message: %s", rec.Body.String())
	}

	send := `{"id":"` + p.ID + `","key":"m-2","text":"hello"}`
	refused := map[string]struct {
		r    req
		want int
	}{
		"signed out":                     {req{method: "POST", path: "/p/signups/messages", headers: jsonBody, body: send}, 401},
		"reading, signed out":            {req{path: "/p/signups/messages?id=" + p.ID}, 401},
		"the hub's key, not the session": {req{method: "POST", path: "/p/signups/messages", headers: map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + th.Key}, body: send}, 401},
		"a form, as another site sends":  {req{method: "POST", path: "/p/signups/messages", cookie: th.cookie, body: "text=hello", headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}}, 415},
		"from another site":              {req{method: "POST", path: "/p/signups/messages", cookie: th.cookie, body: send, headers: map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site", "Origin": "https://attacker.example"}}, 403},
		"another page's id":              {req{method: "POST", path: "/p/signups/messages", cookie: th.cookie, headers: jsonBody, body: `{"id":"pg_other","key":"m-2","text":"hello"}`}, 400},
		"reading with another page's id": {req{path: "/p/signups/messages?id=pg_other", cookie: th.cookie}, 400},
		"reading with no id":             {req{path: "/p/signups/messages", cookie: th.cookie}, 400},
		"after that isn't an id":         {req{path: "/p/signups/messages?id=" + p.ID + "&after=soon", cookie: th.cookie}, 400},
		"a field the hub doesn't know":   {req{method: "POST", path: "/p/signups/messages", cookie: th.cookie, headers: jsonBody, body: `{"id":"` + p.ID + `","key":"m-2","text":"hello","from":"agent"}`}, 400},
		"no page":                        {req{method: "POST", path: "/p/nope/messages", cookie: th.cookie, headers: jsonBody, body: send}, 404},
		"by another name":                {req{path: "/p/signups/messages?id=" + p.ID, cookie: th.cookie, host: "rebound.attacker.example:8080"}, 421},
	}
	for name, tc := range refused {
		if rec := th.do(t, tc.r); rec.Code != tc.want {
			t.Errorf("%s: %d, want %d: %s", name, rec.Code, tc.want, rec.Body.String())
		}
	}
	if rec := th.asOwner(t, "/p/signups/messages?id="+p.ID); strings.Count(rec.Body.String(), `"from":"you"`) != 1 {
		t.Errorf("a refused send was stored: %s", rec.Body.String())
	}
	// The home list says a message waits, and the page's screen has the chat's place.
	if home := th.asOwner(t, "/").Body.String(); !strings.Contains(home, "1 message waits for an answer") {
		t.Error("the home list should say a message waits")
	}
	screen := th.asOwner(t, "/p/signups").Body.String()
	for _, want := range []string{`id="ask"`, "Ask scanner", `id="chat"`, `data-agent="scanner"`} {
		if !strings.Contains(screen, want) {
			t.Errorf("the owner's page screen should contain %q", want)
		}
	}
}

func TestAnAgentCollectsAndRepliesOverHTTP(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	th.ownerSends(t, "signups", `{"id":"`+p.ID+`","key":"m-1","text":"Why did it drop?"}`)
	const collect = "/api/v1/pages/signups/messages/collect"

	// Collecting reserves what it returns, so only a POST does it: a GET or a HEAD of the
	// address finds no such route and reserves nothing.
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		if rec := th.asAgent(t, method, collect, ""); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s of the collect address: %d", method, rec.Code)
		}
	}
	msgs := collected(t, th.asAgent(t, http.MethodPost, collect, ""))
	if len(msgs) != 1 || msgs[0].Page != "signups" || msgs[0].Text != "Why did it drop?" || msgs[0].History == nil {
		t.Fatalf("the collect after a GET and a HEAD: %+v", msgs)
	}
	if again := collected(t, th.asAgent(t, http.MethodPost, collect+"?wait=0&limit=5", "")); len(again) != 0 {
		t.Errorf("a held message was handed out again: %+v", again)
	}
	id := strconv.FormatInt(msgs[0].ID, 10)

	first := th.asAgent(t, http.MethodPost, "/api/v1/messages/"+id+"/reply", `{"text":"The campaign ended.","key":"r-1"}`)
	var out pages.ReplyOut
	if err := json.Unmarshal(first.Body.Bytes(), &out); err != nil || first.Code != http.StatusCreated || out.ReplyTo != msgs[0].ID || out.Page != "signups" {
		t.Fatalf("a reply: %d %s", first.Code, first.Body.String())
	}
	// The same reply again, as the Python package sends after a lost answer: 200, and the
	// very same body.
	if again := th.asAgent(t, http.MethodPost, "/api/v1/messages/"+id+"/reply", `{"text":"The campaign ended.","key":"r-1"}`); again.Code != http.StatusOK || again.Body.String() != first.Body.String() {
		t.Errorf("the reply again: %d %s", again.Code, again.Body.String())
	}
	cases := map[string]struct {
		method, path, body string
		want               int
		say                string
	}{
		"another reply":             {"POST", "/api/v1/messages/" + id + "/reply", `{"text":"Something else"}`, 409, "already answered"},
		"a reply to no message":     {"POST", "/api/v1/messages/99999/reply", `{"text":"hello"}`, 404, "none of the owner's messages"},
		"a reply to the reply":      {"POST", "/api/v1/messages/" + strconv.FormatInt(out.ID, 10) + "/reply", `{"text":"hello"}`, 404, ""},
		"an id that isn't a number": {"POST", "/api/v1/messages/first/reply", `{"text":"hello"}`, 404, ""},
		"a reply with no text":      {"POST", "/api/v1/messages/" + id + "/reply", `{}`, 400, "empty"},
		"a collect from no page":    {"POST", "/api/v1/pages/nope/messages/collect", "", 404, ""},
		"a wait that isn't a count": {"POST", collect + "?wait=soon", "", 400, "wait must be a whole number"},
		"a negative limit":          {"POST", collect + "?limit=-1", "", 400, "limit must be a whole number"},
		"an action that isn't one":  {"POST", collect + "?action=Do+It", "", 400, "action"},
	}
	for name, tc := range cases {
		rec := th.asAgent(t, tc.method, tc.path, tc.body)
		if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.say) {
			t.Errorf("%s: %d %s, want %d containing %q", name, rec.Code, rec.Body.String(), tc.want, tc.say)
		}
	}
	// The owner reads the reply, tied to its question.
	var chat pages.Chat
	_ = json.Unmarshal(th.asOwner(t, "/p/signups/messages?id="+p.ID).Body.Bytes(), &chat)
	if len(chat.Messages) != 2 || chat.Messages[1].From != "agent" || chat.Messages[1].ReplyTo != msgs[0].ID || chat.Waiting != 0 || chat.Answers != pages.AnswersBefore {
		t.Errorf("the owner's chat after the reply: %+v", chat)
	}
}

// A collect that's told to wait is answered the moment the owner writes.
func TestACollectOverHTTPWaitsForTheOwner(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- th.asAgent(t, http.MethodPost, "/api/v1/pages/signups/messages/collect?wait=5", "") }()
	time.Sleep(80 * time.Millisecond)
	var chat pages.Chat
	_ = json.Unmarshal(th.asOwner(t, "/p/signups/messages?id="+p.ID).Body.Bytes(), &chat)
	if chat.Answers != pages.AnswersNow {
		t.Errorf("while an agent waits, the chat says %q", chat.Answers)
	}
	start := time.Now()
	th.ownerSends(t, "signups", `{"id":"`+p.ID+`","key":"m-1","text":"Anyone there?"}`)
	select {
	case rec := <-done:
		if msgs := collected(t, rec); len(msgs) != 1 || msgs[0].Text != "Anyone there?" || time.Since(start) > 2*time.Second {
			t.Errorf("the waiting collect: %+v after %v", msgs, time.Since(start))
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the collect wasn't woken")
	}
}

// The conversation is the owner's and the agent's. A visitor's screen is told nothing of
// it: not its words, and not that anything was said.
func TestAVisitorHearsNothingOfTheChat(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	th.asAgent(t, http.MethodPut, "/api/v1/pages/signups/data", pushed)
	visitor := th.openLink(t, "signups", th.share(t, "signups", p.ID, "on"))
	events, _ := th.streamAt(t, "/shared/signups/events", visitor)
	next(t, events) // how things stand

	// A whole exchange, with an agent waiting for it: send, collect, reply.
	done := make(chan struct{})
	go func() {
		defer close(done)
		msgs := collected(t, th.asAgent(t, http.MethodPost, "/api/v1/pages/signups/messages/collect?wait=5", ""))
		th.asAgent(t, http.MethodPost, "/api/v1/messages/"+strconv.FormatInt(msgs[0].ID, 10)+"/reply", `{"text":"A private answer."}`)
	}()
	time.Sleep(60 * time.Millisecond)
	th.ownerSends(t, "signups", `{"id":"`+p.ID+`","key":"m-1","text":"A private question."}`)
	<-done
	select {
	case e := <-events:
		t.Errorf("the visitor's stream said %q while the owner and the agent talked", e)
	case <-time.After(400 * time.Millisecond):
	}

	for name, r := range map[string]req{
		"a visitor's data":             {path: "/shared/signups/data", cookie: visitor},
		"a visitor's screen":           {path: "/s/signups", cookie: visitor},
		"a visitor's frame":            visitorFrame("signups", p.ID, 1, visitor),
		"the chat, asked by a visitor": {path: "/p/signups/messages?id=" + p.ID, cookie: visitor},
		"a visitor sending":            {method: "POST", path: "/p/signups/messages", cookie: visitor, headers: jsonBody, body: `{"id":"` + p.ID + `","key":"v-1","text":"From a visitor"}`},
	} {
		rec := th.do(t, r)
		if b := rec.Body.String(); strings.Contains(b, "private") || strings.Contains(b, `"messages"`) {
			t.Errorf("%s carries the conversation: %s", name, b)
		}
		if strings.HasPrefix(r.path, "/p/") && rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", name, rec.Code)
		}
	}
	// And the hub's log has the routes, never the words.
	if logs := th.logs.String(); strings.Contains(logs, "private") {
		t.Errorf("the log carries the conversation:\n%s", logs)
	}
}
