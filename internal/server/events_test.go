package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// A subscribed client polls every few seconds: a poll that found nothing is logged only
// when debugging, and every other request as before, with its route.
func TestAnEmptyPollIsLoggedOnlyWhenDebugging(t *testing.T) {
	hub := testutil.New(t)
	logs := &logBuffer{}
	h := New(Options{
		Log:   slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Pages: hub.Pages, Kit: hub.Kit, PublicURL: testutil.PublicURL,
	})
	p := hub.CreatePage(t, "signups")
	poll := func(cursor any) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "events/poll", "params": map[string]any{
			"name": "page_message", "arguments": map[string]any{"page": "signups"}, "cursor": cursor,
			"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
				"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test", "version": "0"},
			},
		}})
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", bytes.NewReader(body))
		r.Host = strings.TrimPrefix(testutil.PublicURL, "http://")
		r.Header.Set("Authorization", "Bearer "+hub.Key)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Mcp-Protocol-Version", "2026-07-28")
		r.Header.Set("Mcp-Method", "events/poll")
		r.Header.Set("Mcp-Name", "page_message")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct {
			Result struct {
				Cursor string `json:"cursor"`
			} `json:"result"`
		}
		text := w.Body.String()
		if i := strings.Index(text, "data: "); i >= 0 {
			text = strings.SplitN(text[i+len("data: "):], "\n", 2)[0]
		}
		if err := json.Unmarshal([]byte(text), &out); err != nil || out.Result.Cursor == "" {
			t.Fatalf("a poll: %d %q", w.Code, w.Body.String())
		}
		return out.Result.Cursor
	}
	lines := func() []map[string]any {
		var out []map[string]any
		for line := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(line), &m) == nil && m["msg"] == "request" {
				out = append(out, m)
			}
		}
		return out
	}

	cursor := poll(nil)
	if _, err := hub.Pages.Send(t.Context(), "signups", pages.SendIn{ID: p.ID, Key: "m-1", Text: "Why?"}); err != nil {
		t.Fatal(err)
	}
	poll(cursor)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/pages", nil)
	r.Header.Set("Authorization", "Bearer "+hub.Key)
	h.ServeHTTP(httptest.NewRecorder(), r)

	got := lines()
	want := []struct{ level, route string }{
		{"DEBUG", "/mcp"}, {"INFO", "/mcp"}, {"INFO", "GET /api/v1/pages"},
	}
	if len(got) != len(want) {
		t.Fatalf("request lines: %v", got)
	}
	for i, w := range want {
		if got[i]["level"] != w.level || got[i]["route"] != w.route {
			t.Errorf("line %d: %v, want %s %s", i, got[i], w.level, w.route)
		}
	}
}

// A handler that panics answers 500, and the log says which route it was.
func TestAPanicIsLoggedWithItsRoute(t *testing.T) {
	var logs bytes.Buffer
	mux := http.NewServeMux()
	mux.HandleFunc("GET /boom/{name}", func(http.ResponseWriter, *http.Request) { panic("boom") })
	rec := httptest.NewRecorder()
	guard(slog.New(slog.NewTextHandler(&logs, nil)), mux).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/boom/x", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status %d", rec.Code)
	}
	if !strings.Contains(logs.String(), `msg=panic route="GET /boom/{name}"`) ||
		!strings.Contains(logs.String(), `route="GET /boom/{name}" status=500`) {
		t.Errorf("the log:\n%s", logs.String())
	}
}
