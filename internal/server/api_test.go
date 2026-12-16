package server

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/mcp"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

func TestAgentsNeedTheKey(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	for _, r := range []req{
		{path: "/api/v1/pages"}, {path: "/api/v1/pages/signups"}, {path: "/api/v1/guide"},
		{method: http.MethodPost, path: "/api/v1/pages", body: createBody(t, "x"), headers: map[string]string{"Content-Type": "application/json"}},
	} {
		// No key, a wrong key, and the owner's session: a session is never a key.
		for name, with := range map[string]req{
			"no key":      {},
			"a wrong key": {headers: map[string]string{"Authorization": "Bearer hk_wrong"}},
			"a session":   {cookie: th.cookie},
		} {
			try := r
			try.cookie = with.cookie
			if with.headers != nil {
				try.headers = map[string]string{"Authorization": with.headers["Authorization"], "Content-Type": "application/json"}
			}
			rec := th.do(t, try)
			if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "hitokoma key") ||
				!strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), `Bearer realm="hitokoma"`) {
				t.Errorf("%s %s with %s: status %d, %s", r.method, r.path, name, rec.Code, rec.Body.String())
			}
		}
	}
	// And the key opens no screen.
	rec := th.do(t, req{path: "/p/signups", headers: map[string]string{"Authorization": "Bearer " + th.Key}})
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "hitokoma login") {
		t.Errorf("a screen with the key: status %d", rec.Code)
	}
}

func TestPagesOverHTTP(t *testing.T) {
	th := newHub(t)
	rec := th.asAgent(t, http.MethodPost, "/api/v1/pages", createBody(t, ""))
	var made pages.PageOut
	if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	if made.Name != "weekly-signups" || made.Revision != 1 || made.PageURL != testutil.PublicURL+"/p/weekly-signups" {
		t.Errorf("the new page: %+v", made)
	}

	rec = th.asAgent(t, http.MethodGet, "/api/v1/pages/weekly-signups", "")
	var got pages.GetOut
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got.Source != testutil.StyledSource {
		t.Errorf("get: %d %s", rec.Code, rec.Body.String())
	}
	rec = th.asAgent(t, http.MethodGet, "/api/v1/pages", "")
	var list pages.ListOut
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Pages) != 1 {
		t.Errorf("list: %d %s", rec.Code, rec.Body.String())
	}
	rec = th.asAgent(t, http.MethodGet, "/api/v1/guide?style=monitor", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "## Style: monitor") ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") {
		t.Errorf("guide: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// The HTTP door takes a page's data with the page, as the tool does: one request, and the
// page shows it.
func TestCreateWithDataOverHTTP(t *testing.T) {
	th := newHub(t)
	const sent = `{"n":57,"headline":"57 people signed up this week, 15 more than last","id":9007199254740993}`
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(createBody(t, "")), &body); err != nil {
		t.Fatal(err)
	}
	delete(body, "sample_data")
	body["data"], body["data_as_of"] = json.RawMessage(sent), json.RawMessage(`"2026-11-16T09:00:00Z"`)
	b, _ := json.Marshal(body)
	rec := th.asAgent(t, http.MethodPost, "/api/v1/pages", string(b))
	var made pages.PageOut
	if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil || rec.Code != http.StatusCreated || made.ShowsSample {
		t.Fatalf("create with data: %d %s", rec.Code, rec.Body.String())
	}
	rec = th.asAgent(t, http.MethodGet, "/api/v1/pages/weekly-signups", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"data":`+sent) ||
		!strings.Contains(rec.Body.String(), `"data_as_of":"2026-11-16T09:00:00Z"`) || !strings.Contains(rec.Body.String(), `"shows_sample":false`) {
		t.Errorf("the page after a create with data: %d %s", rec.Code, rec.Body.String())
	}
	// The control: data with no time is refused, and no page is left behind.
	body["name"] = json.RawMessage(`"undated"`)
	delete(body, "data_as_of")
	b, _ = json.Marshal(body)
	rec = th.asAgent(t, http.MethodPost, "/api/v1/pages", string(b))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "data_as_of is required") {
		t.Errorf("data without its time: %d %s", rec.Code, rec.Body.String())
	}
	if rec := th.asAgent(t, http.MethodGet, "/api/v1/pages/undated", ""); rec.Code != http.StatusNotFound {
		t.Errorf("a refused page was kept: %d", rec.Code)
	}
}

func TestTheAPIRefuses(t *testing.T) {
	th := newHub(t)
	th.CreatePage(t, "signups")
	key := map[string]string{"Authorization": "Bearer " + th.Key}
	jsonKey := map[string]string{"Authorization": "Bearer " + th.Key, "Content-Type": "application/json"}
	cases := map[string]struct {
		r    req
		code int
		want string
	}{
		"a name in use":                  {req{method: http.MethodPost, path: "/api/v1/pages", headers: jsonKey, body: createBody(t, "signups")}, 400, "already exists"},
		"a body that isn't JSON":         {req{method: http.MethodPost, path: "/api/v1/pages", headers: jsonKey, body: "{"}, 400, "isn't the JSON"},
		"a field the route doesn't take": {req{method: http.MethodPost, path: "/api/v1/pages", headers: jsonKey, body: `{"titel":"x"}`}, 400, "titel"},
		"JSON sent as a form":            {req{method: http.MethodPost, path: "/api/v1/pages", headers: key, body: createBody(t, "y")}, 415, "Content-Type: application/json"},
		"a missing page":                 {req{path: "/api/v1/pages/nope", headers: key}, 404, "list_pages"},
		"a route that isn't there":       {req{path: "/api/v1/nothing", headers: key}, 404, "no such route"},
		// A method the API doesn't offer on a route is an unknown route, in JSON like the rest.
		"another method": {req{method: http.MethodDelete, path: "/api/v1/pages/signups", headers: key}, 404, "no such route"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rec := th.do(t, tc.r)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("status %d, want %d containing %q: %s", rec.Code, tc.code, tc.want, rec.Body.String())
			}
		})
	}
}

// One service, two doors: every operation an agent can do is an MCP tool and an HTTP
// route, and neither door offers anything the list doesn't have.
func TestEveryOperationHasItsToolAndItsRoute(t *testing.T) {
	th := newHub(t)
	p := th.CreatePage(t, "signups")
	sent, err := th.Pages.Send(t.Context(), "signups", pages.SendIn{ID: p.ID, Key: "k1", Text: "Why did it drop?"})
	if err != nil {
		t.Fatal(err)
	}

	server := mcp.NewServer(th.Pages, th.guides(t))
	clientT, serverT := sdk.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	listed, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]bool{}
	for _, tool := range listed.Tools {
		tools[tool.Name] = true
	}

	var names []string
	for _, op := range pages.Ops {
		names = append(names, op.Tool)
		if !tools[op.Tool] {
			t.Errorf("%s has no MCP tool", op.Tool)
		}
		delete(tools, op.Tool)
		// The route exists when the hub answers it with the key as anything but "no such
		// route" or "wrong method".
		path := strings.ReplaceAll(op.Path, "{name}", "signups")
		path = strings.ReplaceAll(path, "{id}", strconv.FormatInt(sent.ID, 10))
		body := ""
		if op.Method != http.MethodGet {
			body = "{}"
		}
		rec := th.asAgent(t, op.Method, path, body)
		if rec.Code == http.StatusNotFound || rec.Code == http.StatusMethodNotAllowed {
			t.Errorf("%s has no route %s %s: status %d %s", op.Tool, op.Method, op.Path, rec.Code, rec.Body.String())
		}
		if rec := th.do(t, req{method: op.Method, path: path, body: body}); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without the key: status %d, want 401", op.Method, op.Path, rec.Code)
		}
	}
	for extra := range tools {
		t.Errorf("the tool %s isn't in pages.Ops, so nothing checks it has a route", extra)
	}
	sort.Strings(names)
	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			t.Errorf("%s is listed twice", names[i])
		}
	}
}

// A freeform page, with no data to update, goes through the agents' routes like any other:
// made with {} as its data, listed, edited, and framed in its own style for its owner and
// for anyone they share it with.
func TestAFreeformPageOverHTTP(t *testing.T) {
	th := newHub(t)
	body := `{"name":"studio","agent":"site-builder","title":"Kiln and Tide","style":"freeform",` +
		`"source":"export default function Studio() { return <div className=\"min-h-screen bg-[#f3ece1]\"><h1>Clay by the harbour</h1></div>; }",` +
		`"data_schema":{"type":"object"},"data":{},"data_as_of":"now"}`
	rec := th.asAgent(t, http.MethodPost, "/api/v1/pages", body)
	var made pages.PageOut
	if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	if len(made.Warnings) != 0 || made.ShowsSample || !strings.Contains(made.Next, "made up") {
		t.Errorf("a freeform page with its data: %+v", made)
	}
	if rec := th.asAgent(t, http.MethodGet, "/api/v1/pages", ""); !strings.Contains(rec.Body.String(), `"name":"studio"`) {
		t.Errorf("the list: %s", rec.Body.String())
	}
	rec = th.asAgent(t, http.MethodPatch, "/api/v1/pages/studio",
		`{"base_revision":1,"edits":[{"old":"Clay by the harbour","new":"Clay by the sea"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revision":2`) {
		t.Fatalf("an edit: %d %s", rec.Code, rec.Body.String())
	}

	p, err := th.Pages.Store.PageByName(t.Context(), "studio")
	if err != nil {
		t.Fatal(err)
	}
	if rec := th.do(t, *th.frame(t, "studio", p.ID, 2)); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `data-style="freeform"`) || !strings.Contains(rec.Body.String(), "Clay by the sea") {
		t.Errorf("the owner's frame: %d", rec.Code)
	}
	visitor := th.openLink(t, "studio", th.share(t, "studio", p.ID, "on"))
	rec = th.do(t, req{path: "/shared/studio/data", cookie: visitor})
	var view pages.View
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil || string(view.Delivery.Data) != `{}` || view.Delivery.Waiting {
		t.Errorf("a visitor's data: %d %s", rec.Code, rec.Body.String())
	}
	if rec := th.do(t, visitorFrame("studio", p.ID, 2, visitor)); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `data-style="freeform"`) {
		t.Errorf("a visitor's frame: %d", rec.Code)
	}
}
