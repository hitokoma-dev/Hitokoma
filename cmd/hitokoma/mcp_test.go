package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/guide"
	"github.com/hitokoma-dev/hitokoma/internal/local"
	hubmcp "github.com/hitokoma-dev/hitokoma/internal/mcp"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/server"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
	"github.com/hitokoma-dev/hitokoma/internal/version"
)

// localHub is a hub listening on this machine, with its data folder's two files written
// as the real hub writes them.
type localHub struct {
	*testutil.Hub
	dir string
	srv *httptest.Server
}

func startLocalHub(t *testing.T) *localHub {
	t.Helper()
	hub := testutil.New(t)
	h := &localHub{Hub: hub, dir: t.TempDir()}
	h.srv = httptest.NewServer(server.New(server.Options{
		Log: slog.New(slog.DiscardHandler), Pages: hub.Pages, Kit: hub.Kit, PublicURL: testutil.PublicURL,
	}))
	t.Cleanup(h.srv.Close)
	t.Cleanup(hub.Pages.CloseWaits)
	if err := local.WriteURL(h.dir, h.srv.URL); err != nil {
		t.Fatal(err)
	}
	if err := local.WriteKey(h.dir, hub.Key); err != nil {
		t.Fatal(err)
	}
	return h
}

// wire records what `hitokoma mcp` wrote to its stdout, as written: a client reads it into
// its own values, which is no way to tell whether a number arrived whole.
type wire struct {
	mu sync.Mutex
	b  bytes.Buffer
	io.ReadCloser
}

func (w *wire) Read(p []byte) (int, error) {
	n, err := w.ReadCloser.Read(p)
	w.mu.Lock()
	w.b.Write(p[:n])
	w.mu.Unlock()
	return n, err
}

func (w *wire) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

// assistant runs `hitokoma mcp` for a data folder and connects to it as an assistant
// does, over its stdin and stdout.
func assistant(t *testing.T, dir string) *sdk.ClientSession {
	t.Helper()
	cs, _ := assistantAndWire(t, dir)
	return cs
}

func assistantAndWire(t *testing.T, dir string) (*sdk.ClientSession, *wire) {
	t.Helper()
	toCmd, fromAssistant := io.Pipe()
	fromCmdPipe, fromCmd := io.Pipe()
	toAssistant := &wire{ReadCloser: fromCmdPipe}
	done := make(chan int, 1)
	var stderr bytes.Buffer
	go func() { done <- mcpCommand([]string{"-data-dir", dir}, toCmd, fromCmd, &stderr) }()
	client := sdk.NewClient(&sdk.Implementation{Name: "assistant", Version: "0"}, nil)
	// An assistant that offers MCP events calls these.
	if err := sdk.AddSendingCustomMethod[*hubmcp.ListEventsParams, *hubmcp.ListEventsResult](client, "events/list"); err != nil {
		t.Fatal(err)
	}
	if err := sdk.AddSendingCustomMethod[*hubmcp.PollEventsParams, *hubmcp.PollEventsResult](client, "events/poll"); err != nil {
		t.Fatal(err)
	}
	cs, err := client.Connect(t.Context(), &sdk.IOTransport{Reader: toAssistant, Writer: fromAssistant, MaxLineLength: -1}, nil)
	if err != nil {
		t.Fatalf("connect over stdio: %v\n%s", err, stderr.String())
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = fromAssistant.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("hitokoma mcp didn't stop when its assistant left")
		}
	})
	return cs, toAssistant
}

func toolText(res *sdk.CallToolResult) string {
	if res == nil {
		return ""
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// An assistant connected with `hitokoma mcp` gets what one connected to the hub's own
// address gets: the same tools, whole, the same instructions and prompt, and every answer
// as the hub wrote it.
func TestMCPOverStdioIsTheHubsMCP(t *testing.T) {
	hub := startLocalHub(t)
	cs, written := assistantAndWire(t, hub.dir)
	ctx := t.Context()

	if got := cs.InitializeResult().Instructions; !strings.Contains(got, "create_page") {
		t.Errorf("the hub's instructions should be passed on: %q", got)
	}
	listed, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*sdk.Tool{}
	for _, tool := range listed.Tools {
		byName[tool.Name] = tool
	}
	for _, op := range pages.Ops {
		tool := byName[op.Tool]
		if tool == nil || tool.Description == "" || tool.InputSchema == nil {
			t.Errorf("%s should be offered whole: %+v", op.Tool, tool)
		}
	}
	if len(byName) != len(pages.Ops) {
		t.Errorf("tools: %d, want the hub's %d", len(byName), len(pages.Ops))
	}
	// Whole means its output schema too: a client checks answers against it.
	if byName["get_page"] != nil && byName["get_page"].OutputSchema == nil {
		t.Error("get_page lost its output schema on the way")
	}
	prompts, err := cs.ListPrompts(ctx, nil)
	if err != nil || len(prompts.Prompts) != 1 || prompts.Prompts[0].Name != "write_page" {
		t.Fatalf("prompts: %+v, %v", prompts, err)
	}
	if got, err := cs.GetPrompt(ctx, &sdk.GetPromptParams{Name: "write_page", Arguments: map[string]string{"style": "brief"}}); err != nil || len(got.Messages) == 0 {
		t.Errorf("the prompt: %+v, %v", got, err)
	}

	// A page made through it is a page on the hub.
	var schema, sample any
	_ = json.Unmarshal([]byte(`{"type":"object","properties":{"id":{"type":"integer"},"zeta":{"type":"number"},"alpha":{"type":"number"}}}`), &schema)
	_ = json.Unmarshal([]byte(`{"zeta":1,"alpha":2,"id":1}`), &sample)
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "create_page", Arguments: map[string]any{
		"name": "signups", "agent": "growth-bot", "title": "Weekly signups", "style": "brief",
		"source": testutil.PageSource, "data_schema": schema, "sample_data": sample,
	}})
	if err != nil || res.IsError {
		t.Fatalf("create_page: %v %s", err, toolText(res))
	}
	if _, err := hub.Store.PageByName(ctx, "signups"); err != nil {
		t.Fatalf("the page isn't on the hub: %v", err)
	}

	// Answers arrive exactly as the hub wrote them: every digit of a number past 2^53, and
	// the keys in the agent's order, in the text and in the structured content alike.
	if _, err := hub.Pages.Push(ctx, "signups", pages.PushIn{
		Data: json.RawMessage(`{"zeta":1,"alpha":2,"id":9007199254740993}`), DataAsOf: "2026-11-16T09:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	res, err = cs.CallTool(ctx, &sdk.CallToolParams{Name: "get_page", Arguments: map[string]any{"name": "signups"}})
	if err != nil || res.IsError {
		t.Fatalf("get_page: %v %s", err, toolText(res))
	}
	const exact = `{"zeta":1,"alpha":2,"id":9007199254740993}`
	if !strings.Contains(toolText(res), exact) {
		t.Errorf("the text changed on the way: %s", toolText(res))
	}
	if res.StructuredContent == nil || !strings.Contains(written.String(), `"structuredContent":{`) ||
		!strings.Contains(written.String(), `"data":`+exact) {
		t.Errorf("the structured content changed on the way; written to the assistant:\n%s", written.String())
	}

	// A refusal reaches the assistant as the tool's error, in the hub's words.
	res, err = cs.CallTool(ctx, &sdk.CallToolParams{Name: "get_page", Arguments: map[string]any{"name": "nope"}})
	if err != nil || !res.IsError || !strings.Contains(toolText(res), "list_pages") {
		t.Errorf("a refusal: %v, error %v, %q", err, res != nil && res.IsError, toolText(res))
	}
	// Arguments the hub would refuse are refused by the hub, not swallowed on the way.
	res, err = cs.CallTool(ctx, &sdk.CallToolParams{Name: "push_data", Arguments: map[string]any{"name": "signups", "data": map[string]any{}}})
	if err == nil && (res == nil || !res.IsError) {
		t.Errorf("a push with no time should be refused: %q", toolText(res))
	}
}

// The page_message event works through `hitokoma mcp` as it does on the hub: the list,
// a subscription from now, the hint when the owner writes, and the hub's refusals with
// their codes.
func TestEventsOverStdio(t *testing.T) {
	hub := startLocalHub(t)
	p := hub.CreatePage(t, "signups")
	cs := assistant(t, hub.dir)
	ctx := t.Context()
	if caps := cs.InitializeResult().Capabilities; caps == nil || caps.Extensions[hubmcp.EventsExtension] == nil {
		t.Fatalf("the events extension isn't offered: %+v", caps)
	}
	list, err := sdk.CallCustomMethod[*hubmcp.ListEventsParams, *hubmcp.ListEventsResult](ctx, cs, "events/list", &hubmcp.ListEventsParams{})
	if err != nil || len(list.Events) != 1 || list.Events[0].Name != "page_message" || list.ResultType != "complete" {
		t.Fatalf("events/list: %+v, %v", list, err)
	}
	poll := func(cursor *string) (*hubmcp.PollEventsResult, error) {
		return sdk.CallCustomMethod[*hubmcp.PollEventsParams, *hubmcp.PollEventsResult](ctx, cs, "events/poll",
			&hubmcp.PollEventsParams{Name: "page_message", Arguments: json.RawMessage(`{"page":"signups"}`), Cursor: cursor})
	}
	first, err := poll(nil)
	if err != nil || len(first.Events) != 0 || first.Cursor == nil || first.NextPollMs != 2000 {
		t.Fatalf("the first poll: %+v, %v", first, err)
	}
	sent, err := hub.Pages.Send(ctx, "signups", pages.SendIn{ID: p.ID, Key: "m-1", Text: "Why did it drop?"})
	if err != nil {
		t.Fatal(err)
	}
	next, err := poll(first.Cursor)
	if err != nil || len(next.Events) != 1 || next.Events[0].Data.MessageID != sent.ID || next.Events[0].Data.Page != "signups" {
		t.Fatalf("the poll after a message: %+v, %v", next, err)
	}
	bad := "nope"
	_, err = poll(&bad)
	var wire *jsonrpc.Error
	if !errors.As(err, &wire) || wire.Code != -32602 || !strings.Contains(wire.Message, "poll again with no cursor") {
		t.Errorf("a bad cursor: %v", err)
	}
}

// A page at the hub's limits comes through `hitokoma mcp` whole. Its data and sample are
// characters JSON escapes, so the answer, which carries the page twice (structured and as
// text), is far bigger than the limits themselves: over the MCP library's own 16 MiB.
func TestAPageAtTheLimitsOverStdio(t *testing.T) {
	hub := startLocalHub(t)
	ctx := t.Context()
	// One string of '<', which Go writes as \u003c, filling MaxJSONBytes.
	big := `{"s":"` + strings.Repeat("<", pages.MaxJSONBytes-len(`{"s":""}`)) + `"}`
	if _, err := hub.Pages.Create(ctx, pages.CreateIn{
		Name: "big", Agent: "scanner", Title: "Big", Style: "brief", Source: testutil.PageSource,
		DataSchema: json.RawMessage(`{"type":"object","properties":{"s":{"type":"string"}}}`),
		SampleData: json.RawMessage(big),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Pages.Push(ctx, "big", pages.PushIn{Data: json.RawMessage(big), DataAsOf: "2026-11-16T09:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	cs, written := assistantAndWire(t, hub.dir)
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "get_page", Arguments: map[string]any{"name": "big"}})
	if err != nil || res.IsError {
		t.Fatalf("get_page: %v %.300s", err, toolText(res))
	}
	var got struct {
		Data   struct{ S string }
		Sample struct{ S string } `json:"sample_data"`
	}
	if err := json.Unmarshal([]byte(toolText(res)), &got); err != nil {
		t.Fatalf("the answer's text isn't JSON: %v", err)
	}
	if want := pages.MaxJSONBytes - len(`{"s":""}`); len(got.Data.S) != want || len(got.Sample.S) != want {
		t.Errorf("the page's data and sample didn't arrive whole: %d and %d characters, want %d", len(got.Data.S), len(got.Sample.S), want)
	}
	if n := len(written.String()); n <= 16<<20 {
		t.Errorf("the answer was %d bytes: this test is meant to pass the library's 16 MiB", n)
	}
}

// A wait through `hitokoma mcp` is woken when the owner writes, and other calls go
// through while it waits.
func TestAWaitOverStdio(t *testing.T) {
	hub := startLocalHub(t)
	p := hub.CreatePage(t, "signups")
	cs := assistant(t, hub.dir)
	ctx := t.Context()
	type result struct {
		res *sdk.CallToolResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "wait_for_messages", Arguments: map[string]any{"page": "signups", "seconds": 10}})
		done <- result{res, err}
	}()
	time.Sleep(150 * time.Millisecond)
	// The wait doesn't hold the line.
	if res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_pages", Arguments: map[string]any{}}); err != nil || res.IsError {
		t.Errorf("a call during a wait: %v", err)
	}
	if chat, _ := hub.Pages.ChatOf(ctx, "signups", p.ID, 0); chat.Answers != pages.AnswersNow {
		t.Errorf("while the assistant waits, the chat says %q", chat.Answers)
	}
	sent := time.Now()
	if _, err := hub.Pages.Send(ctx, "signups", pages.SendIn{ID: p.ID, Key: "m-1", Text: "Why did it drop?"}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil || r.res.IsError || !strings.Contains(toolText(r.res), "Why did it drop?") || time.Since(sent) > 3*time.Second {
			t.Errorf("the wait: %v, %q, %v after the message", r.err, toolText(r.res), time.Since(sent))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait wasn't woken")
	}
}

// A wait and a tool call can leave two connections to the old hub. When one
// breaks, the next call must start fresh even if the other still looks open.
func TestHubLinkDropsStaleConnections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/drop" {
			panic(http.ErrAbortHandler)
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	link := &hubLink{dir: t.TempDir(), key: "test"}
	var reused atomic.Bool
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused.Store(info.Reused) },
	})
	post := func(path string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		return link.RoundTrip(req)
	}

	// Hold the first response open until the second request has its own connection.
	first, err := post("/wait")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Body.Close() }()
	second, err := post("/call")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Body.Close() }()
	for _, body := range []io.Reader{first.Body, second.Body} {
		if _, err := io.Copy(io.Discard, body); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := post("/drop"); err == nil {
		_ = res.Body.Close()
		t.Fatal("the interrupted call should fail")
	}
	if !reused.Load() {
		t.Fatal("the interrupted call didn't use a pooled connection")
	}
	next, err := post("/next")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = next.Body.Close() }()
	if reused.Load() {
		t.Error("the next call reused a connection from before the interruption")
	}
}

// When the hub restarts under a connected assistant, a call made meanwhile fails and isn't
// sent again, and the next call works.
func TestTheHubRestartsUnderAnAssistant(t *testing.T) {
	hub := startLocalHub(t)
	hub.CreatePage(t, "signups")
	cs := assistant(t, hub.dir)
	ctx := t.Context()
	list := func() (*sdk.CallToolResult, error) {
		return cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_pages", Arguments: map[string]any{}})
	}
	if res, err := list(); err != nil || res.IsError {
		t.Fatalf("before the restart: %v", err)
	}
	// The hub goes away, and comes back at the same address.
	addr := hub.srv.Listener.Addr().String()
	handler := hub.srv.Config.Handler
	hub.srv.Close()
	if res, err := list(); err == nil && !res.IsError {
		t.Error("a call with the hub down should fail")
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		t.Skipf("the address was taken before the hub came back: %v", err)
	}
	again := &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}
	go func() { _ = again.Serve(ln) }()
	t.Cleanup(func() { _ = again.Close() })
	if res, err := list(); err != nil || res.IsError || !strings.Contains(toolText(res), "signups") {
		t.Errorf("after the restart: %v, %q", err, toolText(res))
	}
}

// What `hitokoma mcp` says when it can't start: each time, what to do.
func TestMCPSaysWhatToDo(t *testing.T) {
	hub := startLocalHub(t)
	run := func(dir string) (int, string) {
		t.Helper()
		in, w := io.Pipe()
		_ = w.Close()
		var stderr bytes.Buffer
		done := make(chan int, 1)
		go func() { done <- mcpCommand([]string{"-data-dir", dir}, in, nopWriteCloser{io.Discard}, &stderr) }()
		select {
		case code := <-done:
			return code, stderr.String()
		case <-time.After(10 * time.Second):
			t.Fatal("hitokoma mcp didn't stop")
			return 0, ""
		}
	}

	if code, said := run(t.TempDir()); code != 1 || !strings.Contains(said, "Start the hub first") {
		t.Errorf("a folder no hub has run on: %d %q", code, said)
	}
	// A hub from before it kept its key in a file.
	old := t.TempDir()
	_ = local.WriteURL(old, hub.srv.URL)
	if code, said := run(old); code != 1 || !strings.Contains(said, "hitokoma key") {
		t.Errorf("no key file: %d %q", code, said)
	}
	// A key the hub doesn't know: the file and the hub disagree.
	wrong := t.TempDir()
	_ = local.WriteURL(wrong, hub.srv.URL)
	_ = local.WriteKey(wrong, "hk_not-the-hubs-key")
	code, said := run(wrong)
	if code != 1 || !strings.Contains(said, "refused the key") || !strings.Contains(said, "hitokoma key") {
		t.Errorf("a refused key: %d %q", code, said)
	}
	if strings.Contains(said, "hk_not-the-hubs-key") {
		t.Errorf("the key is never printed: %q", said)
	}
	// Nothing listens where the hub last did.
	down := t.TempDir()
	gone := httptest.NewServer(nil)
	_ = local.WriteURL(down, gone.URL)
	_ = local.WriteKey(down, hub.Key)
	gone.Close()
	if code, said := run(down); code != 1 || !strings.Contains(said, "isn't running") || !strings.Contains(said, "hitokoma") {
		t.Errorf("no hub at the address: %d %q", code, said)
	}
	// What to do is told from what the connection reported, not from words in an error: a
	// port can read like a status code. And each command names this hub's data folder, so
	// following the advice never acts on another hub.
	portLike401 := t.TempDir()
	_ = local.WriteURL(portLike401, "http://127.0.0.1:40123")
	_ = local.WriteKey(portLike401, hub.Key)
	if ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:40123"); err == nil {
		_ = ln.Close() // it was free: nothing listens there now
		if code, said := run(portLike401); code != 1 || !strings.Contains(said, "isn't running") || strings.Contains(said, "refused the key") {
			t.Errorf("a refused connection on a port with 401 in it: %d %q", code, said)
		}
	}
	for dir, said := range map[string]string{wrong: said, old: func() string { _, s := run(old); return s }()} {
		if !strings.Contains(said, `hitokoma key -data-dir "`+dir+`"`) {
			t.Errorf("the advice should name this hub's data folder %s: %q", dir, said)
		}
	}

	// Something that takes the connection and says nothing: the command gives up, and
	// doesn't sit there for good after its assistant has gone.
	was := startWithin
	startWithin = 300 * time.Millisecond
	t.Cleanup(func() { startWithin = was })
	silent, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = silent.Close() })
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }() // held open, never answered
		}
	}()
	stalls := t.TempDir()
	_ = local.WriteURL(stalls, "http://"+silent.Addr().String())
	_ = local.WriteKey(stalls, hub.Key)
	if code, said := run(stalls); code != 1 || !strings.Contains(said, "didn't answer") {
		t.Errorf("a listener that never answers: %d %q", code, said)
	}
}

// A key replaced with `hitokoma key` is picked up by an assistant that's already
// connected: the command reads the key for each request.
func TestANewKeyReachesAConnectedAssistant(t *testing.T) {
	hub := startLocalHub(t)
	hub.CreatePage(t, "signups")
	cs := assistant(t, hub.dir)
	list := func() (*sdk.CallToolResult, error) {
		return cs.CallTool(t.Context(), &sdk.CallToolParams{Name: "list_pages", Arguments: map[string]any{}})
	}
	if res, err := list(); err != nil || res.IsError {
		t.Fatalf("before the new key: %v", err)
	}
	// What `hitokoma key` does: the database and the file change together.
	fresh, err := hub.Store.ReplaceKeyAnd(t.Context(), func(key string) error { return local.WriteKey(hub.dir, key) })
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := hub.Store.KeyValid(t.Context(), hub.Key); ok || fresh == hub.Key {
		t.Fatal("the old key should have stopped working")
	}
	if res, err := list(); err != nil || res.IsError || !strings.Contains(toolText(res), "signups") {
		t.Errorf("after the new key, with no reconnecting: %v, %q", err, toolText(res))
	}
}

// A call the hub accepted and then dropped is not sent again: the assistant is told it
// failed, and what the call would have done is done at most once.
func TestACallCutOffIsNotSentAgain(t *testing.T) {
	hub := testutil.New(t)
	hub.CreatePage(t, "signups")
	real := server.New(server.Options{Log: slog.New(slog.DiscardHandler), Pages: hub.Pages, Kit: hub.Kit, PublicURL: testutil.PublicURL})
	var pushes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		// The first push is taken and the connection dropped before any answer.
		if bytes.Contains(body, []byte(`"push_data"`)) && pushes.Add(1) == 1 {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		real.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(hub.Pages.CloseWaits)
	dir := t.TempDir()
	_ = local.WriteURL(dir, srv.URL)
	_ = local.WriteKey(dir, hub.Key)
	cs := assistant(t, dir)
	push := func() (*sdk.CallToolResult, error) {
		return cs.CallTool(t.Context(), &sdk.CallToolParams{Name: "push_data", Arguments: map[string]any{
			"name": "signups", "data": map[string]any{"n": 57}, "data_as_of": "2026-11-16T09:00:00Z",
		}})
	}
	if res, err := push(); err == nil && !res.IsError {
		t.Error("a call whose answer never came should fail")
	}
	if n := pushes.Load(); n != 1 {
		t.Errorf("the cut-off call reached the hub %d times, want once", n)
	}
	// The next call is a new one, and works.
	if res, err := push(); err != nil || res.IsError {
		t.Errorf("the next call: %v %s", err, toolText(res))
	}
	if n := pushes.Load(); n != 2 {
		t.Errorf("two calls reached the hub %d times", n)
	}
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// The key goes to the hub's own address and nowhere else: a hub that answers with a
// redirect doesn't send the assistant's key on to wherever it points.
func TestTheKeyIsNotSentAfterARedirect(t *testing.T) {
	var got string
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
	}))
	t.Cleanup(elsewhere.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/mcp", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirecting.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	in, w := io.Pipe()
	_ = w.Close()
	err := forward(ctx, redirecting.URL, &hubLink{key: "hk_secret"}, in, nopWriteCloser{io.Discard})
	if err == nil {
		t.Error("a hub that redirects isn't a hub to connect to")
	}
	if got != "" {
		t.Errorf("the key followed a redirect to another address: %q", got)
	}
}

// Another program listening where the hub last ran, such as a web server someone is
// developing on the hub's port, never gets the key: the command stops and says why.
func TestTheKeyIsNotSentToAnotherProgram(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		keys = append(keys, r.Header.Get("Authorization"))
		http.NotFound(w, r)
	}))
	t.Cleanup(other.Close)
	dir := t.TempDir()
	if err := local.WriteKey(dir, "hk_secret"); err != nil {
		t.Fatal(err)
	}
	if err := local.WriteURL(dir, other.URL); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	code := mcpCommand([]string{"-data-dir", dir}, io.NopCloser(strings.NewReader("")), nopWriteCloser{io.Discard}, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "Something other than the hub is listening at "+other.URL) {
		t.Errorf("the command: %d %q", code, stderr.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if slices.ContainsFunc(keys, func(k string) bool { return k != "" }) {
		t.Errorf("the key went to another program: %q", keys)
	}
}

// rawStdio runs `hitokoma mcp` for a data folder and talks to it in JSON lines, as a
// client that sends whatever it likes does. ask sends one request and returns the answer.
func rawStdio(t *testing.T, dir string) (ask func(line string) map[string]any) {
	t.Helper()
	toCmd, fromTest := io.Pipe()
	fromCmd, toTest := io.Pipe()
	done := make(chan int, 1)
	var stderr bytes.Buffer
	go func() { done <- mcpCommand([]string{"-data-dir", dir}, toCmd, toTest, &stderr) }()
	t.Cleanup(func() {
		_ = fromTest.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("hitokoma mcp didn't stop")
		}
	})
	lines := bufio.NewScanner(fromCmd)
	lines.Buffer(make([]byte, 1<<20), 1<<24)
	return func(line string) map[string]any {
		t.Helper()
		if _, err := io.WriteString(fromTest, line+"\n"); err != nil {
			t.Fatalf("write: %v\n%s", err, stderr.String())
		}
		for lines.Scan() {
			var m map[string]any
			if json.Unmarshal(lines.Bytes(), &m) == nil && m["id"] != nil {
				return m
			}
		}
		t.Fatalf("hitokoma mcp stopped: %v\n%s", lines.Err(), stderr.String())
		return nil
	}
}

func rpcCode(m map[string]any) float64 {
	if e, ok := m["error"].(map[string]any); ok {
		code, _ := e["code"].(float64)
		return code
	}
	return 0
}

const meta2026 = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
	`"io.modelcontextprotocol/clientCapabilities":{},"io.modelcontextprotocol/clientInfo":{"name":"raw","version":"0"}}`

// Through `hitokoma mcp`, events/* is for clients of 2026-07-28 and later, each request
// carrying its own revision; anything else is refused, and the proxy goes on serving.
func TestEventsOverStdioAreForTheirRevision(t *testing.T) {
	hub := startLocalHub(t)
	hub.CreatePage(t, "signups")

	old := rawStdio(t, hub.dir)
	init := old(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"old","version":"0"}}}`)
	result, _ := init["result"].(map[string]any)
	if caps, _ := result["capabilities"].(map[string]any); caps == nil || caps["extensions"] != nil || caps["tools"] == nil {
		t.Errorf("an older client's initialize: %v", init)
	}
	old(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if got := old(`{"jsonrpc":"2.0","id":3,"method":"events/list","params":{}}`); rpcCode(got) != -32601 {
		t.Errorf("events/list from an older client: %v", got)
	}

	ask := rawStdio(t, hub.dir)
	if got := ask(`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{` + meta2026 + `}}`); got["result"] == nil {
		t.Fatalf("discover: %v", got)
	}
	for _, line := range []string{
		`{"jsonrpc":"2.0","id":2,"method":"events/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"events/poll","params":null}`,
		`{"jsonrpc":"2.0","id":4,"method":"events/poll","params":{"name":"page_message","arguments":{"page":"signups"}}}`,
	} {
		if got := ask(line); rpcCode(got) != -32601 {
			t.Errorf("%s: %v", line, got)
		}
	}
	got := ask(`{"jsonrpc":"2.0","id":5,"method":"events/poll","params":{` + meta2026 + `,"name":"page_message","arguments":{"page":"signups"}}}`)
	if res, _ := got["result"].(map[string]any); res == nil || res["cursor"] == nil {
		t.Errorf("a poll after the refusals: %v", got)
	}
	got = ask(`{"jsonrpc":"2.0","id":6,"method":"events/poll","params":{` + meta2026 + `,"name":"page_message"}}`)
	if rpcCode(got) != -32602 {
		t.Errorf("a poll with no arguments, refused by the hub: %v", got)
	}
}

// olderHub is a running 0.3.0 hub, its health and MCP, and returns its data folder.
func olderHub(t *testing.T) (dir string) {
	t.Helper()
	plain := sdk.NewServer(&sdk.Implementation{Name: "hitokoma", Version: "0.3.0"}, nil)
	plain.AddTool(&sdk.Tool{Name: "list_pages", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{}, nil
		})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","version":"0.3.0"}`))
	})
	mux.Handle("/", sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return plain },
		&sdk.StreamableHTTPOptions{Stateless: true}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	dir = t.TempDir()
	if err := local.WriteURL(dir, srv.URL); err != nil {
		t.Fatal(err)
	}
	if err := local.WriteKey(dir, "hk_any"); err != nil {
		t.Fatal(err)
	}
	return dir
}

// An assistant still works with a hub of another version. An older hub may have been
// running since before an update, and the assistant is told how the owner brings it to this
// one. A newer hub is never to be taken back.
func TestAHubOfAnotherVersion(t *testing.T) {
	dir := olderHub(t)
	was := version.Version
	t.Cleanup(func() { version.Version = was })
	for this, want := range map[string]string{
		"0.4.1":      "and this is 0.4.1. To bring the hub to this version, run: " + command(dir, "setup") + "\n",
		"0.3.0-rc.1": "and this is 0.3.0-rc.1. Update this one: the hub is newer.\n",
		"dev":        "and this is dev.\n",
	} {
		version.Version = this
		var stderr bytes.Buffer
		code := mcpCommand([]string{"-data-dir", dir}, io.NopCloser(strings.NewReader("")), nopWriteCloser{io.Discard}, &stderr)
		if code != 0 || stderr.String() != "The running hub is Hitokoma 0.3.0, "+want {
			t.Errorf("%s: %d %q, want %q", this, code, stderr.String(), want)
		}
	}
}

// A hub without events, an older one, gets a proxy that offers none.
func TestAnOlderHubOffersNoEvents(t *testing.T) {
	cs := assistant(t, olderHub(t))
	if caps := cs.InitializeResult().Capabilities; caps == nil || caps.Extensions[hubmcp.EventsExtension] != nil {
		t.Errorf("events offered for a hub without them: %+v", caps)
	}
}

// The proxy writes an event's name in Mcp-Name as the hub reads it back: the hub finds
// the header and the request agree, whatever the name, and says it has no such event.
func TestAnyEventNameReachesTheHub(t *testing.T) {
	hub := startLocalHub(t)
	ask := rawStdio(t, hub.dir)
	if got := ask(`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{` + meta2026 + `}}`); got["result"] == nil {
		t.Fatalf("discover: %v", got)
	}
	for i, name := range []string{"page_changed", "ページ", " padded", "tab\tin", "=?base64?eA==?=", "Name"} {
		q, _ := json.Marshal(name)
		got := ask(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"events/poll","params":{%s,"name":%s,"arguments":{"page":"x"}}}`,
			i+2, meta2026, q))
		if rpcCode(got) != -32023 {
			t.Errorf("%q: %v", name, got)
		}
	}
}

// The assistant sees the hub's tools as the hub describes them, hints and titles included,
// and the hub's name for itself.
func TestTheProxyShowsWhatTheHubSays(t *testing.T) {
	hub := startLocalHub(t)
	cs := assistant(t, hub.dir)
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// The hub's own tools, from its MCP server.
	ct, st := sdk.NewInMemoryTransports()
	if _, err := hubmcp.NewServer(hub.Pages, guide.Load(nil)).Connect(t.Context(), st, nil); err != nil {
		t.Fatal(err)
	}
	direct, err := sdk.NewClient(&sdk.Implementation{Name: "direct", Version: "0"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = direct.Close() })
	own, err := direct.ListTools(t.Context(), nil)
	if err != nil || len(own.Tools) != len(res.Tools) {
		t.Fatalf("the hub's tools: %d, %v", len(own.Tools), err)
	}
	for i, tool := range res.Tools {
		if tool.Title == "" || !reflect.DeepEqual(tool.Annotations, own.Tools[i].Annotations) || tool.Title != own.Tools[i].Title {
			t.Errorf("%s arrived as %q %+v, the hub says %q %+v", tool.Name, tool.Title, tool.Annotations,
				own.Tools[i].Title, own.Tools[i].Annotations)
		}
	}
	if id := cs.InitializeResult().ServerInfo; id.Title != "Hitokoma" || len(id.Icons) != 1 {
		t.Errorf("the proxy's name for itself: %+v", id)
	}
}
