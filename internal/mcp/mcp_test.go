package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/guide"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// keyTransport adds the key to every request and, when host is set, sends that Host
// header, as a proxy in front of the hub does.
type keyTransport struct{ auth, host string }

func (k keyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if k.auth != "" {
		r.Header.Set("Authorization", k.auth)
	}
	if k.host != "" {
		r.Host = k.host
	}
	return http.DefaultTransport.RoundTrip(r)
}

// connect opens an MCP session sending auth as the Authorization header and host as Host.
func connect(t *testing.T, url, auth, host string) (*sdk.ClientSession, error) {
	t.Helper()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	return client.Connect(t.Context(), &sdk.StreamableClientTransport{
		Endpoint: url, HTTPClient: &http.Client{Transport: keyTransport{auth: auth, host: host}},
	}, nil)
}

var quiet = slog.New(slog.DiscardHandler)

func guides() guide.Guides {
	var specs []string
	for s := range testutil.KitExports {
		specs = append(specs, s)
	}
	sort.Strings(specs)
	return guide.Load(specs)
}

func setup(t *testing.T) (*testutil.Hub, *sdk.ClientSession, string) {
	t.Helper()
	hub := testutil.New(t)
	ts := httptest.NewServer(Handler(hub.Pages, guides(), quiet))
	t.Cleanup(ts.Close)
	session, err := connect(t, ts.URL, "Bearer "+hub.Key, "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return hub, session, ts.URL
}

func call(t *testing.T, s *sdk.ClientSession, name string, args any) *sdk.CallToolResult {
	t.Helper()
	res, err := s.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return res
}

func text(res *sdk.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// into decodes a tool's structured answer.
func into(t *testing.T, res *sdk.CallToolResult, v any) {
	t.Helper()
	if res.IsError {
		t.Fatalf("the tool refused: %s", text(res))
	}
	b, err := json.Marshal(res.StructuredContent)
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func createArgs() map[string]any {
	var schema, sample any
	_ = json.Unmarshal([]byte(testutil.StyledSchema), &schema)
	_ = json.Unmarshal([]byte(testutil.StyledSample), &sample)
	return map[string]any{
		"title": "Weekly signups", "agent": "growth-bot", "style": "brief",
		"source": testutil.StyledSource, "data_schema": schema, "sample_data": sample,
	}
}

func TestNeedsTheKey(t *testing.T) {
	hub, _, url := setup(t)
	if _, err := connect(t, url, "Bearer hk_wrong", ""); err == nil {
		t.Fatal("a wrong key should be refused")
	}
	if _, err := connect(t, url, "", ""); err == nil {
		t.Fatal("no key should be refused")
	}
	// The scheme's case doesn't matter.
	s, err := connect(t, url, "bearer "+hub.Key, "")
	if err != nil {
		t.Fatalf("a key sent as lower-case bearer: %v", err)
	}
	_ = s.Close()

	// A replaced key stops working on the next request.
	if _, err := hub.Store.ReplaceKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := connect(t, url, "Bearer "+hub.Key, ""); err == nil {
		t.Fatal("the old key should be refused once it's replaced")
	}
}

// Clients built on MCP 2 show a refused key's body only when it's a JSON-RPC error, so the
// 401 is one, saying what to do, with a WWW-Authenticate challenge saying why.
func TestARefusedKeySaysWhy(t *testing.T) {
	_, _, url := setup(t)
	for name, tc := range map[string]struct{ auth, challenge, message string }{
		"a wrong key": {"Bearer hk_wrong", `error="invalid_token"`, "doesn't know that key"},
		"no key":      {"", `Bearer realm="hitokoma"`, "send the hub's key as an Authorization: Bearer header"},
	} {
		t.Run(name, func(t *testing.T) {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, url,
				strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), tc.challenge) {
				t.Errorf("status %d, challenge %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
			}
			var rpc struct {
				JSONRPC string `json:"jsonrpc"`
				Error   struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(body, &rpc); err != nil || rpc.JSONRPC != "2.0" || !strings.Contains(rpc.Error.Message, tc.message) {
				t.Errorf("the body should be a JSON-RPC error saying %q: %s", tc.message, body)
			}
			if !strings.Contains(rpc.Error.Message, "hitokoma key") {
				t.Errorf("the message should say which command helps: %s", rpc.Error.Message)
			}
		})
	}
}

// Behind a proxy on the same machine the request names the hub's public host, which the
// guard lets through; any other name on a loopback address is refused.
func TestRebindingGuard(t *testing.T) {
	hub, _, url := setup(t) // the test hub's public URL is http://127.0.0.1:8080
	s, err := connect(t, url, "Bearer "+hub.Key, "127.0.0.1:8080")
	if err != nil {
		t.Fatalf("the hub's own public host: %v", err)
	}
	_ = s.Close()
	if _, err := connect(t, url, "Bearer "+hub.Key, "rebound.attacker.example"); err == nil {
		t.Error("another host on a loopback address should be refused")
	}
}

// Every operation in pages.Ops that MCP offers is a tool here, and there's no tool that
// isn't an operation.
func TestToolsAreTheOperations(t *testing.T) {
	_, s, _ := setup(t)
	res, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, tool := range res.Tools {
		got = append(got, tool.Name)
	}
	for _, op := range pages.Ops {
		want = append(want, op.Tool)
	}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("tools %v, operations %v", got, want)
	}
}

// The tools that only read say so, and no other tool does: wait_for_messages reserves
// what it hands out, so it isn't one of them.
func TestReadOnlyTools(t *testing.T) {
	_, s, _ := setup(t)
	res, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tool := range res.Tools {
		if tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
			got = append(got, tool.Name)
		}
	}
	sort.Strings(got)
	if want := []string{"get_page", "list_pages", "page_guide", "view_page"}; !slices.Equal(got, want) {
		t.Errorf("read-only tools %v, want %v", got, want)
	}
}

func TestCreateGetAndList(t *testing.T) {
	_, s, _ := setup(t)
	var made pages.PageOut
	into(t, call(t, s, "create_page", createArgs()), &made)
	if made.Name != "weekly-signups" || made.Agent != "growth-bot" || made.Revision != 1 || len(made.Warnings) != 0 {
		t.Errorf("create_page: %+v", made)
	}
	if made.PageURL != testutil.PublicURL+"/p/weekly-signups" || made.Next == "" || made.SendData.Curl == "" {
		t.Errorf("create_page's links and next: %+v", made)
	}

	var got pages.GetOut
	into(t, call(t, s, "get_page", map[string]any{"name": "weekly-signups"}), &got)
	if got.Source != testutil.StyledSource || got.Style != "brief" || !got.ShowsSample || got.Revision != 1 {
		t.Errorf("get_page: %+v", got)
	}
	var list pages.ListOut
	into(t, call(t, s, "list_pages", map[string]any{}), &list)
	if len(list.Pages) != 1 || list.Pages[0].Name != "weekly-signups" {
		t.Errorf("list_pages: %+v", list)
	}
}

// An assistant that has the page's data sends it with the page: one tool call, and the
// tool's schema doesn't ask for a sample it has no use for.
func TestCreateWithItsData(t *testing.T) {
	_, s, _ := setup(t)
	res, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "create_page" {
			continue
		}
		b, _ := json.Marshal(tool.InputSchema)
		var sch struct {
			Required   []string                   `json:"required"`
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(b, &sch); err != nil {
			t.Fatal(err)
		}
		sort.Strings(sch.Required)
		if want := []string{"agent", "data_schema", "source", "style", "title"}; !slices.Equal(sch.Required, want) {
			t.Errorf("create_page requires %v, want %v: a sample or the data, never both by rule", sch.Required, want)
		}
		for _, field := range []string{"sample_data", "data", "data_as_of"} {
			if sch.Properties[field] == nil {
				t.Errorf("create_page's schema has no %s", field)
			}
		}
	}

	args := createArgs()
	delete(args, "sample_data")
	// Keys in the agent's order and an id past 2^53: kept exactly, as a push keeps them.
	const sent = `{"n":57,"headline":"57 people signed up this week, 15 more than last","id":9007199254740993}`
	args["data"], args["data_as_of"] = json.RawMessage(sent), "now"
	var made pages.PageOut
	into(t, call(t, s, "create_page", args), &made)
	if made.ShowsSample || made.Revision != 1 || len(made.Warnings) != 0 || !strings.Contains(made.Next, "nothing more to push and nothing to read back") {
		t.Errorf("create_page with data: %+v", made)
	}
	got := call(t, s, "get_page", map[string]any{"name": "weekly-signups"})
	if !strings.Contains(text(got), `"data":`+sent) || !strings.Contains(text(got), `"sample_data":`+sent) {
		t.Errorf("get_page should hold the data exactly as sent, as the data and as the kept sample: %s", text(got))
	}

	// With neither, the hub says which to send.
	neither := createArgs()
	delete(neither, "sample_data")
	neither["name"] = "nothing-to-show"
	refused := call(t, s, "create_page", neither)
	if !refused.IsError || !strings.Contains(text(refused), "send what the page shows") {
		t.Errorf("a page with nothing to show: %v %s", refused.IsError, text(refused))
	}
}

// What a model can fix reaches it as a tool error that says what to change.
func TestRefusalsReachTheModel(t *testing.T) {
	_, s, _ := setup(t)
	bad := createArgs()
	bad["source"] = `import { max } from "d3"; export default () => <p>{max([1])}</p>;`
	res := call(t, s, "create_page", bad)
	if !res.IsError || !strings.Contains(text(res), `import "d3" is not allowed`) {
		t.Errorf("a refused page: %v %s", res.IsError, text(res))
	}
	res = call(t, s, "get_page", map[string]any{"name": "nope"})
	if !res.IsError || !strings.Contains(text(res), "list_pages shows every page's name") {
		t.Errorf("a missing page: %v %s", res.IsError, text(res))
	}
	// The style is one of seven: the tool's schema says so before the hub is asked.
	noStyle := createArgs()
	delete(noStyle, "style")
	res, err := s.CallTool(t.Context(), &sdk.CallToolParams{Name: "create_page", Arguments: noStyle})
	if err == nil && (!res.IsError || !strings.Contains(text(res), "style")) {
		t.Errorf("create_page without a style should be refused, naming the style: %s", text(res))
	}
}

func TestGuide(t *testing.T) {
	_, s, _ := setup(t)
	// With no style: a short list to choose from, not the guide itself.
	chooser := text(call(t, s, "page_guide", map[string]any{}))
	if !strings.Contains(chooser, "**monitor:**") || !strings.Contains(chooser, "Call page_guide again with `style`") ||
		strings.Contains(chooser, "# Writing a Hitokoma page") {
		t.Errorf("the guide without a style: %.300s", chooser)
	}
	monitor := text(call(t, s, "page_guide", map[string]any{"style": "monitor"}))
	if !strings.Contains(monitor, "## Style: monitor") || !strings.Contains(monitor, "`hitokoma/blocks`") {
		t.Errorf("the monitor guide: %.200s", monitor)
	}
	prompt, err := s.GetPrompt(t.Context(), &sdk.GetPromptParams{Name: "write_page", Arguments: map[string]string{"style": "brief"}})
	if err != nil || len(prompt.Messages) != 1 {
		t.Fatalf("the write_page prompt: %v", err)
	}
	if tc, ok := prompt.Messages[0].Content.(*sdk.TextContent); !ok || !strings.Contains(tc.Text, "## Style: brief") {
		t.Error("the prompt should carry the brief guide")
	}
}

// Each tool call gets a log line naming the tool and the page, and a refusal's reason.
func TestToolCallsAreLogged(t *testing.T) {
	hub := testutil.New(t)
	var logs bytes.Buffer
	ts := httptest.NewServer(Handler(hub.Pages, guides(), slog.New(slog.NewJSONHandler(&logs, nil))))
	t.Cleanup(ts.Close)
	s, err := connect(t, ts.URL, "Bearer "+hub.Key, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	call(t, s, "create_page", createArgs())
	call(t, s, "get_page", map[string]any{"name": "nope"})
	out := logs.String()
	for _, want := range []string{
		`"msg":"mcp tool","tool":"create_page","page":"weekly-signups"`,
		`"msg":"mcp tool refused","tool":"get_page","page":"nope"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the log should contain %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, hub.Key) {
		t.Error("the key must never reach the log")
	}

	// A refusal's words quote what was sent, the page's data among it, and none of that
	// belongs in a log: the log says the call was refused, and the caller has the reason.
	logs.Reset()
	res0 := call(t, s, "push_data", map[string]any{
		"name": "weekly-signups", "data_as_of": "2026-11-16T09:00:00Z",
		"data": map[string]any{"headline": "h", "n": "a-private-value"},
	})
	if !res0.IsError || !strings.Contains(text(res0), "a-private-value") {
		t.Errorf("the model should be told which value was wrong: %s", text(res0))
	}
	if strings.Contains(logs.String(), "a-private-value") || strings.Contains(logs.String(), "reason") ||
		!strings.Contains(logs.String(), `"msg":"mcp tool refused","tool":"push_data","page":"weekly-signups"`) {
		t.Errorf("the log should say the push was refused, and not with what:\n%s", logs.String())
	}

	// The same for arguments the tool's own schema refuses, which the refusal quotes: a
	// secret pasted where the style goes.
	logs.Reset()
	args := createArgs()
	args["name"], args["style"] = "another-page", "hk_a-key-pasted-into-the-wrong-field"
	res1, err := s.CallTool(t.Context(), &sdk.CallToolParams{Name: "create_page", Arguments: args})
	if err == nil && !res1.IsError {
		t.Error("a style that isn't one should be refused")
	}
	if strings.Contains(logs.String(), "hk_a-key-pasted") {
		t.Errorf("what was sent in a refused call reached the log:\n%s", logs.String())
	}

	// An argument is whatever the model sent. A key pasted where a page's name goes is
	// logged neither as the page nor in the refusal's reason.
	logs.Reset()
	res := call(t, s, "get_page", map[string]any{"name": hub.Key})
	if !res.IsError || strings.Contains(text(res), hub.Key) {
		t.Errorf("the refusal repeats what was sent: %s", text(res))
	}
	if strings.Contains(logs.String(), hub.Key) || !strings.Contains(logs.String(), `"msg":"mcp tool refused","tool":"get_page"`) {
		t.Errorf("a key sent as a page's name reached the log, or the call wasn't logged:\n%s", logs.String())
	}
}

func TestUpdateAndPush(t *testing.T) {
	_, s, _ := setup(t)
	var made pages.PageOut
	into(t, call(t, s, "create_page", createArgs()), &made)

	// Data arrives through a tool, as it does through the API.
	var pushed pages.PushOut
	into(t, call(t, s, "push_data", map[string]any{
		"name": "weekly-signups", "data_as_of": "2026-11-16T09:00:00Z",
		"data": map[string]any{"zeta": 1, "headline": "57 people signed up", "n": 57, "id": 9007199254740993},
	}), &pushed)
	if pushed.Freshness.DataAsOf != "2026-11-16T09:00:00Z" || pushed.Freshness.RunStatus != "complete" {
		t.Errorf("push_data: %+v", pushed)
	}
	// Data dated days before the push is stored, and the answer asks whether that's right.
	var old pages.PushOut
	into(t, call(t, s, "push_data", map[string]any{
		"name": "weekly-signups", "data_as_of": time.Now().Add(-72 * time.Hour).UTC().Format(time.RFC3339),
		"data": map[string]any{"zeta": 1, "headline": "57 people signed up", "n": 57, "id": 9007199254740993},
	}), &old)
	if len(old.Warnings) != 1 || !strings.Contains(old.Warnings[0], `If the data is current, send it again with push_data and data_as_of "now"`) {
		t.Errorf("push_data with data from 3 days ago: %+v", old)
	}
	res := call(t, s, "push_data", map[string]any{
		"name": "weekly-signups", "data_as_of": "2026-11-16T09:00:00Z", "data": map[string]any{"headline": 7, "n": "many"},
	})
	namesAField := strings.Contains(text(res), "- headline: ") || strings.Contains(text(res), "- n: ")
	if !res.IsError || !strings.Contains(text(res), "doesn't match the page's data shape") || !namesAField {
		t.Errorf("data of the wrong shape should be refused with its reasons: %s", text(res))
	}

	// An exact edit, built on the revision create_page returned.
	var edited pages.PageOut
	into(t, call(t, s, "update_page", map[string]any{
		"name": "weekly-signups", "base_revision": made.Revision,
		"edits": []map[string]any{{"old": "<p>{d.n} signups</p>", "new": "<p>{d.n} people</p>"}},
	}), &edited)
	if edited.Revision != made.Revision+1 || edited.ShowsSample {
		t.Errorf("update_page: %+v", edited)
	}
	res = call(t, s, "update_page", map[string]any{"name": "weekly-signups", "base_revision": made.Revision, "title": "x"})
	if !res.IsError || !strings.Contains(text(res), "another edit arrived") {
		t.Errorf("a stale revision: %s", text(res))
	}

	// get_page answers with the data as it was sent: its keys in the agent's order, and
	// every digit of its numbers. Read as the text the hub wrote: the test's own client
	// decodes numbers the lossy way.
	got := text(call(t, s, "get_page", map[string]any{"name": "weekly-signups"}))
	if !strings.Contains(got, `"id":9007199254740993`) {
		t.Errorf("get_page lost digits of a large number: %s", got)
	}
	if !strings.Contains(got, "{d.n} people") {
		t.Errorf("get_page should carry the edited source: %s", got)
	}
}

// A freeform page goes through the tools like any other, with {} as its data, and its
// guide is freeform's.
func TestAFreeformPage(t *testing.T) {
	_, s, _ := setup(t)
	guide := text(call(t, s, "page_guide", map[string]any{"style": "freeform"}))
	if !strings.Contains(guide, "## Style: freeform") || strings.Contains(guide, "## Show numbers as shapes") {
		t.Errorf("the freeform guide: %.200s", guide)
	}
	var made pages.PageOut
	into(t, call(t, s, "create_page", map[string]any{
		"name": "studio", "agent": "site-builder", "title": "Kiln and Tide", "style": "freeform",
		"source":      `export default function Studio() { return <div className="min-h-screen bg-[#f3ece1]"><h1>Clay by the harbour</h1></div>; }`,
		"data_schema": map[string]any{"type": "object"}, "data": map[string]any{}, "data_as_of": "now",
	}), &made)
	if made.Revision != 1 || len(made.Warnings) != 0 || made.ShowsSample {
		t.Errorf("create_page: %+v", made)
	}
	var changed pages.PageOut
	into(t, call(t, s, "update_page", map[string]any{"name": "studio", "base_revision": 1,
		"edits": []map[string]string{{"old": "Clay by the harbour", "new": "Clay by the sea"}}}), &changed)
	if changed.Revision != 2 || len(changed.Warnings) != 0 {
		t.Errorf("update_page: %+v", changed)
	}
	var got pages.GetOut
	into(t, call(t, s, "get_page", map[string]any{"name": "studio"}), &got)
	if got.Style != "freeform" || string(got.Data) != `{}` || !strings.Contains(got.Source, "Clay by the sea") {
		t.Errorf("get_page: %+v", got)
	}
}

// hints are what each tool says calling it does: read-only, destructive. Every one stays on
// the hub (openWorldHint false) and none says it's safe to call twice.
var hints = map[string][2]bool{
	"page_guide": {true, false}, "get_page": {true, false}, "view_page": {true, false}, "list_pages": {true, false},
	"create_page": {false, false}, "wait_for_messages": {false, false}, "reply": {false, false},
	"update_page": {false, true}, "push_data": {false, true},
}

// checkHints checks every tool's title and hints against hints, and that there's no tool
// without them.
func checkHints(t *testing.T, tools []*sdk.Tool) {
	t.Helper()
	if len(tools) != len(hints) {
		t.Errorf("%d tools, %d with hints", len(tools), len(hints))
	}
	for _, tool := range tools {
		want, ok := hints[tool.Name]
		a := tool.Annotations
		if !ok || tool.Title == "" || a == nil || a.ReadOnlyHint != want[0] || a.DestructiveHint == nil ||
			*a.DestructiveHint != want[1] || a.IdempotentHint || a.OpenWorldHint == nil || *a.OpenWorldHint {
			t.Errorf("%s: %q %+v, want read-only %v, destructive %v", tool.Name, tool.Title, a, want[0], want[1])
		}
	}
}

// Each tool tells a client what calling it does, and the hub names itself with a title and
// an icon that travel in the answer.
func TestToolsSayWhatTheyDo(t *testing.T) {
	_, s, _ := setup(t)
	res, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	checkHints(t, res.Tools)
	id := s.InitializeResult().ServerInfo
	if id.Title != "Hitokoma" || id.WebsiteURL == "" || len(id.Icons) != 1 {
		t.Fatalf("the hub's name for itself: %+v", id)
	}
	png, ok := strings.CutPrefix(id.Icons[0].Source, "data:image/png;base64,")
	if b, err := base64.StdEncoding.DecodeString(png); !ok || err != nil || !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Errorf("the icon is a PNG in the answer: %.40q", id.Icons[0].Source)
	}
}
