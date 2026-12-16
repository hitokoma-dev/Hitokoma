package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// rpcAnswer is one JSON-RPC answer, as the hub wrote it.
type rpcAnswer struct {
	status int
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int64  `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// rpc sends one request as a 2026-07-28 client does over streamable HTTP: the protocol
// version in the header and in _meta, Mcp-Method, and Mcp-Name when name isn't empty.
// version "" sends a request of an older revision, with none of those.
func rpc(t *testing.T, url, auth, host, version, method, name string, params map[string]any) rpcAnswer {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	if version >= eventsRevision {
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion":    version,
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test", "version": "0"},
		}
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	return rawRPC(t, url, auth, host, version, method, name, body)
}

// rawRPC sends body as it is, with the headers rpc sends.
func rawRPC(t *testing.T, url, auth, host, version, method, name string, body []byte) rpcAnswer {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if host != "" {
		req.Host = host
	}
	if version != "" {
		req.Header.Set("Mcp-Protocol-Version", version)
	}
	if version >= eventsRevision {
		req.Header.Set("Mcp-Method", method)
		if name != "" {
			req.Header.Set("Mcp-Name", name)
		}
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	// An answer is JSON, or one server-sent event holding it.
	text := string(raw)
	if i := strings.Index(text, "data: "); i >= 0 {
		text = strings.TrimSpace(strings.SplitN(text[i+len("data: "):], "\n", 2)[0])
	}
	out := rpcAnswer{status: res.StatusCode}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: an answer that isn't JSON-RPC (%d): %q", method, res.StatusCode, raw)
	}
	return out
}

func (a rpcAnswer) code() int64 {
	if a.Error == nil {
		return 0
	}
	return a.Error.Code
}

const now = "2026-07-28"

func poll(t *testing.T, url, auth string, args map[string]any, extra map[string]any) rpcAnswer {
	t.Helper()
	params := map[string]any{"name": "page_message", "arguments": args}
	for k, v := range extra {
		params[k] = v
	}
	return rpc(t, url, auth, "", now, "events/poll", "page_message", params)
}

func TestTheEventIsOfferedFrom20260728(t *testing.T) {
	hub, _, url := setup(t)
	key := "Bearer " + hub.Key

	var discover struct {
		Capabilities struct {
			Extensions map[string]any `json:"extensions"`
			Logging    any            `json:"logging"`
			Tools      any            `json:"tools"`
		} `json:"capabilities"`
	}
	a := rpc(t, url, key, "", now, "server/discover", "", nil)
	if err := json.Unmarshal(a.Result, &discover); err != nil || discover.Capabilities.Extensions[EventsExtension] == nil ||
		discover.Capabilities.Tools == nil || discover.Capabilities.Logging != nil {
		t.Errorf("discovery: %s %v", a.Result, err)
	}

	// An older client is offered nothing it can't use, and events/* isn't a method for it.
	a = rpc(t, url, key, "", "", "initialize", "", map[string]any{
		"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "old", "version": "0"},
	})
	if a.Error != nil || strings.Contains(string(a.Result), EventsExtension) || !strings.Contains(string(a.Result), `"tools"`) {
		t.Errorf("an older client's initialize: %s %+v", a.Result, a.Error)
	}
	if a := rpc(t, url, key, "", "2025-11-25", "events/list", "", nil); a.code() != -32601 {
		t.Errorf("events/list for an older client: %+v", a.Error)
	}

	var list ListEventsResult
	a = rpc(t, url, key, "", now, "events/list", "", nil)
	if err := json.Unmarshal(a.Result, &list); err != nil || list.ResultType != "complete" || len(list.Events) != 1 {
		t.Fatalf("events/list: %s %v", a.Result, err)
	}
	ev := list.Events[0]
	if ev.Name != "page_message" || len(ev.Delivery) != 1 || ev.Delivery[0] != "poll" || ev.InputSchema == nil ||
		len(ev.InputSchema.Required) != 1 || ev.InputSchema.Required[0] != "page" || ev.PayloadSchema == nil ||
		!strings.Contains(ev.Description, "wait_for_messages") || !strings.Contains(ev.Description, "seconds 0") {
		t.Errorf("page_message: %+v", ev)
	}
}

func TestPollingOverHTTP(t *testing.T) {
	hub, _, url := setup(t)
	key := "Bearer " + hub.Key
	p := hub.CreatePage(t, "signups")
	args := map[string]any{"page": "signups"}

	var first PollEventsResult
	a := poll(t, url, key, args, map[string]any{"cursor": nil})
	if err := json.Unmarshal(a.Result, &first); err != nil || first.ResultType != "complete" || first.Events == nil ||
		len(first.Events) != 0 || first.Cursor == nil || first.NextPollMs != 2000 {
		t.Fatalf("the first poll: %s %v", a.Result, err)
	}
	sent, err := hub.Pages.Send(t.Context(), "signups", pages.SendIn{ID: p.ID, Key: "m-1", Text: "Why did it drop?"})
	if err != nil {
		t.Fatal(err)
	}
	a = poll(t, url, key, args, map[string]any{"cursor": *first.Cursor, "maxEvents": 5})
	// The payload names the page and the message, and never says what it says.
	if strings.Contains(string(a.Result), "Why did it drop") {
		t.Errorf("the event carries the message's words: %s", a.Result)
	}
	var next PollEventsResult
	if err := json.Unmarshal(a.Result, &next); err != nil || len(next.Events) != 1 {
		t.Fatalf("the poll after a message: %s %v", a.Result, err)
	}
	if e := next.Events[0]; e.Name != "page_message" || e.Data.Page != "signups" || e.Data.MessageID != sent.ID ||
		e.EventID == "" || e.Timestamp != sent.At {
		t.Errorf("the event: %+v", e)
	}

	refused := map[string]struct {
		args  map[string]any
		extra map[string]any
		code  int64
	}{
		"no such page":           {map[string]any{"page": "nope"}, nil, codeNotFound},
		"no arguments":           {nil, nil, -32602},
		"no page":                {map[string]any{}, nil, -32602},
		"an argument too many":   {map[string]any{"page": "signups", "x": 1}, nil, -32602},
		"a cursor the hub never": {args, map[string]any{"cursor": "nope"}, -32602},
		"maxEvents 0":            {args, map[string]any{"maxEvents": 0}, -32602},
		"a negative maxAgeMs":    {args, map[string]any{"maxAgeMs": -1}, -32602},
	}
	for name, c := range refused {
		if a := poll(t, url, key, c.args, c.extra); a.code() != c.code {
			t.Errorf("%s: %+v, want %d", name, a.Error, c.code)
		}
	}
	params := map[string]any{"name": "page_changed", "arguments": args}
	if a := rpc(t, url, key, "", now, "events/poll", "page_changed", params); a.code() != codeNotFound {
		t.Errorf("an event the hub doesn't have: %+v", a.Error)
	}
	// The page deleted, the subscription ends: a new one is for the page now under the name.
	if err := hub.Pages.Delete(t.Context(), "signups", p.ID); err != nil {
		t.Fatal(err)
	}
	if a := poll(t, url, key, args, map[string]any{"cursor": *next.Cursor}); a.code() != codeNotFound ||
		!strings.Contains(a.Error.Message, "Subscribe to page_message again") {
		t.Errorf("a deleted page: %+v", a.Error)
	}
}

// On streamable HTTP, events/poll carries its event's name in Mcp-Name, for whatever routes
// requests on the way; a request whose header and body disagree is refused.
func TestAPollNeedsItsMcpName(t *testing.T) {
	hub, _, url := setup(t)
	key := "Bearer " + hub.Key
	hub.CreatePage(t, "signups")
	params := func() map[string]any {
		return map[string]any{"name": "page_message", "arguments": map[string]any{"page": "signups"}}
	}
	for header, want := range map[string]int64{
		"": codeHeaderMismatch, "page_changed": codeHeaderMismatch, "=?base64?bm9wZQ==?=": codeHeaderMismatch,
		"page_message": 0, "=?base64?cGFnZV9tZXNzYWdl?=": 0,
	} {
		a := rpc(t, url, key, "", now, "events/poll", header, params())
		if a.code() != want || (want != 0 && a.status != http.StatusBadRequest) {
			t.Errorf("Mcp-Name %q: %d %+v, want %d", header, a.status, a.Error, want)
		}
	}
}

// A poll takes the same credential as a tool call, checked on each poll.
func TestAPollNeedsTheKeyOrAnApp(t *testing.T) {
	hub, _, url := setup(t)
	hub.CreatePage(t, "signups")
	args := map[string]any{"page": "signups"}
	if a := poll(t, url, "Bearer hk_wrong", args, nil); a.status != http.StatusUnauthorized {
		t.Errorf("a wrong key: %d", a.status)
	}
	old := "Bearer " + hub.Key
	if _, err := hub.Store.ReplaceKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a := poll(t, url, old, args, nil); a.status != http.StatusUnauthorized {
		t.Errorf("a replaced key: %d", a.status)
	}

	app, appURL, tokens := appHub(t, time.Hour)
	app.CreatePage(t, "signups")
	auth := "Bearer " + tokens.Access
	params := func() map[string]any { return map[string]any{"name": "page_message", "arguments": args} }
	if a := rpc(t, appURL, auth, appHost, now, "events/poll", "page_message", params()); a.Error != nil || a.status != http.StatusOK {
		t.Errorf("an app's poll: %d %+v", a.status, a.Error)
	}
	grants, err := app.Store.Grants(t.Context())
	if err != nil || len(grants) != 1 {
		t.Fatalf("grants: %v, %v", grants, err)
	}
	if err := app.Store.RevokeGrant(t.Context(), grants[0].ID); err != nil {
		t.Fatal(err)
	}
	if a := rpc(t, appURL, auth, appHost, now, "events/poll", "page_message", params()); a.status != http.StatusUnauthorized {
		t.Errorf("a revoked app's poll: %d", a.status)
	}
	other, otherURL, elsewhere := appHubFor(t, time.Hour, "https://another.example/mcp")
	other.CreatePage(t, "signups")
	if a := rpc(t, otherURL, "Bearer "+elsewhere.Access, appHost, now, "events/poll", "page_message", params()); a.status != http.StatusUnauthorized {
		t.Errorf("a token made for another address: %d", a.status)
	}
	_, expiredURL, expired := appHub(t, -time.Second)
	if a := rpc(t, expiredURL, "Bearer "+expired.Access, appHost, now, "events/poll", "page_message", params()); a.status != http.StatusUnauthorized {
		t.Errorf("an expired token's poll: %d", a.status)
	}
}

// A poll that woke an agent is logged by page; one that found nothing isn't logged here
// (the request log has it, at debug); a refused one is, without why.
func TestPollsAreLogged(t *testing.T) {
	hub := testutil.New(t)
	var logs bytes.Buffer
	ts := httptest.NewServer(Handler(hub.Pages, guides(), slog.New(slog.NewJSONHandler(&logs, nil))))
	t.Cleanup(ts.Close)
	key := "Bearer " + hub.Key
	p := hub.CreatePage(t, "signups")
	args := map[string]any{"page": "signups"}

	var first PollEventsResult
	_ = json.Unmarshal(poll(t, ts.URL, key, args, nil).Result, &first)
	if logs.Len() != 0 {
		t.Errorf("an empty poll was logged: %s", logs.String())
	}
	_, _ = hub.Pages.Send(t.Context(), "signups", pages.SendIn{ID: p.ID, Key: "m-1", Text: "Why did it drop?"})
	poll(t, ts.URL, key, args, map[string]any{"cursor": *first.Cursor})
	poll(t, ts.URL, key, args, map[string]any{"cursor": "hk_secret.1.2"})
	out := logs.String()
	for _, want := range []string{
		`"msg":"mcp event","event":"page_message","events":1,"page":"signups"`,
		`"msg":"mcp event refused","event":"events/poll"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the log should contain %s:\n%s", want, out)
		}
	}
	for _, never := range []string{"hk_secret", "Why did it drop", "cursor"} {
		if strings.Contains(out, never) {
			t.Errorf("the log has %q:\n%s", never, out)
		}
	}
}

// An initialize that fails, as a second one does, goes back as it came: no answer to edit.
func TestTheGatePassesAFailedInitializeOn(t *testing.T) {
	failed := errors.New("already initialized")
	next := func(context.Context, string, sdk.Request) (sdk.Result, error) {
		return (*sdk.InitializeResult)(nil), failed
	}
	res, err := EventsGate()(next)(t.Context(), "initialize", &sdk.InitializeRequest{Params: &sdk.InitializeParams{}})
	if !errors.Is(err, failed) || res.(*sdk.InitializeResult) != nil {
		t.Errorf("the failed initialize: %v, %v", res, err)
	}
	// events/* without a revision of its own, or with no params at all, isn't a method.
	for _, req := range []sdk.Request{&sdk.ServerRequest[*ListEventsParams]{}, &sdk.ServerRequest[*ListEventsParams]{Params: &ListEventsParams{}}} {
		_, err := EventsGate()(next)(t.Context(), "events/list", req)
		var wire *jsonrpc.Error
		if !errors.As(err, &wire) || wire.Code != jsonrpc.CodeMethodNotFound {
			t.Errorf("events/list without its own revision: %v", err)
		}
	}
}

// The name check reads params.name exactly as the SDK does: a key in other letters is
// another key, whichever comes first, and a null is no name. A header that only starts like
// the base64 form is the name as written.
func TestTheNameCheckReadsTheKeyTheSDKReads(t *testing.T) {
	hub, _, url := setup(t)
	key := "Bearer " + hub.Key
	hub.CreatePage(t, "signups")
	const meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientCapabilities":{},"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"}}`
	const args = `"arguments":{"page":"signups"}`
	cases := []struct {
		header, params string
		code           int64 // 0: answered
	}{
		{"page_message", `"Name":"page_changed","name":"page_message",` + args, 0},
		{"page_message", `"name":"page_message","Name":"page_changed",` + args, 0},
		{"page_message", `"NAME":"page_message","name":"page_changed",` + args, codeHeaderMismatch},
		{"page_message", `"name":"page_changed","NAME":"page_message",` + args, codeHeaderMismatch},
		{"page_message", `"name":"page_message","name":null,` + args, -32602},
		{"page_message", `"name":null,` + args, -32602},
		{"page_message", `"name":7,` + args, -32602},
		{"=?base64?x", `"name":"=?base64?x",` + args, codeNotFound},
		{"=?base64?!!?=", `"name":"page_message",` + args, codeHeaderMismatch},
	}
	for _, c := range cases {
		body := `{"jsonrpc":"2.0","id":1,"method":"events/poll","params":{` + meta + `,` + c.params + `}}`
		a := rawRPC(t, url, key, "", now, "events/poll", c.header, []byte(body))
		if a.code() != c.code || c.code == 0 && a.Result == nil {
			t.Errorf("%s with Mcp-Name %s: %+v, want %d", c.params, c.header, a.Error, c.code)
		}
	}
	if a := rawRPC(t, url, key, "", now, "events/poll", "page_message", []byte("null")); a.code() != -32700 {
		t.Errorf("a body of null: %+v", a.Error)
	}
	if a := poll(t, url, key, map[string]any{"page": "signups"}, map[string]any{"cursor": ""}); a.code() != -32602 {
		t.Errorf("an empty cursor: %+v", a.Error)
	}
}

// The arguments are the schema's, keys matched exactly.
func TestThePageArgumentIsExact(t *testing.T) {
	hub, _, url := setup(t)
	key := "Bearer " + hub.Key
	hub.CreatePage(t, "signups")
	hub.CreatePage(t, "incidents")
	for _, args := range []map[string]any{
		{"Page": "signups"},
		{"page": "signups", "Page": "incidents"},
		{"page": "signups", "x": 1},
		{"page": nil},
		{"page": ""},
		{},
	} {
		if a := poll(t, url, key, args, nil); a.code() != -32602 {
			t.Errorf("%v: %+v", args, a.Error)
		}
	}
	if a := poll(t, url, key, map[string]any{"page": "signups"}, nil); a.Error != nil {
		t.Errorf("the page by its name: %+v", a.Error)
	}
}
