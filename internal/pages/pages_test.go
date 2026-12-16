package pages_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// jsonOf is JSON as a request carries it, checked to be JSON.
func jsonOf(t *testing.T, s string) json.RawMessage {
	t.Helper()
	if !json.Valid([]byte(s)) {
		t.Fatalf("not JSON: %s", s)
	}
	return json.RawMessage(s)
}

// draft is a valid create_page input, to change one field at a time.
func draft(t *testing.T) pages.CreateIn {
	t.Helper()
	return pages.CreateIn{
		Agent: "signup-counter", Title: "Weekly signups", Style: "brief", Source: testutil.StyledSource,
		DataSchema: jsonOf(t, testutil.StyledSchema), SampleData: jsonOf(t, testutil.StyledSample),
	}
}

func TestCreate(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	out, err := hub.Pages.Create(ctx, draft(t))
	if err != nil {
		t.Fatal(err)
	}
	// The name comes from the title, and the page says which agent made it.
	if out.Name != "weekly-signups" || out.Agent != "signup-counter" || out.Revision != 1 {
		t.Errorf("the new page: %+v", out.PageRef)
	}
	if out.PageURL != testutil.PublicURL+"/p/weekly-signups" ||
		out.DataURL != testutil.PublicURL+"/api/v1/pages/weekly-signups/data" {
		t.Errorf("links: %s %s", out.PageURL, out.DataURL)
	}
	if !out.ShowsSample || out.Shared {
		t.Errorf("a new page shows its sample and isn't shared: %+v", out.PageRef)
	}
	if out.Warnings == nil || len(out.Warnings) != 0 {
		t.Errorf("a clean page has an empty list of warnings, got %#v", out.Warnings)
	}
	// Only real data is pushed: made-up numbers stay the sample.
	for _, want := range []string{"page_url", "push_data", `"now" for data that's true as you send it`, "Only the owner can share",
		"Waiting for the first data", "If you made the numbers up, don't send them as data"} {
		if !strings.Contains(out.Next, want) {
			t.Errorf("next should mention %q: %s", want, out.Next)
		}
	}
	// An app works on its sample for its owner, and next says to send its starting content
	// at once, so a shared link needn't wait for data.
	app := draft(t)
	app.Name, app.Style = "tip-split", "app"
	appOut, err := hub.Pages.Create(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"works on your sample", "Waiting for the first data", "starting content now with push_data",
		"Tell the owner which of the starting content you made up",
		"what a visitor does shows only on their own screen and is gone when they reload"} {
		if !strings.Contains(appOut.Next, want) {
			t.Errorf("an app's next should mention %q: %s", want, appOut.Next)
		}
	}
	if !strings.Contains(out.SendData.Curl, out.DataURL) || !strings.Contains(out.SendData.Curl, `"data_as_of": "now"`) ||
		!strings.Contains(out.SendData.Python, `page("weekly-signups")`) {
		t.Errorf("send_data: %+v", out.SendData)
	}
	// The test hub's address is on its machine only, so code elsewhere is told it needs
	// -public-url, never given an address that would reach that machine itself.
	if !strings.Contains(out.SendData.Key, "on this machine only") || !strings.Contains(out.SendData.Key, "-public-url") ||
		strings.Contains(out.SendData.Key, testutil.PublicURL) {
		t.Errorf("send_data.key on a loopback hub: %s", out.SendData.Key)
	}

	// The same name again is refused, with both ways forward.
	_, err = hub.Pages.Create(ctx, draft(t))
	var in *pages.InputError
	if !errors.As(err, &in) || !strings.Contains(in.Msg, `"weekly-signups" already exists`) || !strings.Contains(in.Msg, "update_page") {
		t.Errorf("a name in use: %v", err)
	}

	named := draft(t)
	named.Name, named.Agent = "signups-2", "  growth-bot "
	out, err = hub.Pages.Create(ctx, named)
	if err != nil || out.Name != "signups-2" || out.Agent != "growth-bot" {
		t.Errorf("a named page: %+v, %v", out.PageRef, err)
	}
}

// A hub with a public address tells code on another machine to use it, with the key.
func TestSendDataFromAnotherMachine(t *testing.T) {
	hub := testutil.New(t)
	hub.Pages.PublicURL = "https://pages.example.com"
	out, err := hub.Pages.Create(t.Context(), draft(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.SendData.Key, `Hub("https://pages.example.com", key=os.environ["HITOKOMA_KEY"])`) ||
		strings.Contains(out.SendData.Key, "on this machine only") {
		t.Errorf("send_data.key on a public hub: %s", out.SendData.Key)
	}
}

func TestCreateWarns(t *testing.T) {
	hub := testutil.New(t)
	d := draft(t)
	d.Source = testutil.PageSource // reads data, but no blocks and no headline
	d.DataSchema, d.SampleData = jsonOf(t, testutil.PageSchema), jsonOf(t, testutil.PageSample)
	out, err := hub.Pages.Create(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Warnings) == 0 || !strings.HasPrefix(out.Next, "Warnings list what a reader would notice") {
		t.Errorf("warnings %q, next %q", out.Warnings, out.Next)
	}
}

func TestCreateRefuses(t *testing.T) {
	hub := testutil.New(t)
	cases := map[string]struct {
		change func(*pages.CreateIn)
		want   string
	}{
		"no title":                             {func(d *pages.CreateIn) { d.Title = " " }, "title is required"},
		"a title with no letters, and no name": {func(d *pages.CreateIn) { d.Title = "§§§" }, "send a name for the page"},
		"a name with capitals":                 {func(d *pages.CreateIn) { d.Name = "Signups" }, "name must be lower-case letters"},
		"a name with a slash":                  {func(d *pages.CreateIn) { d.Name = "a/b" }, "name must be"},
		"a name that starts with a hyphen":     {func(d *pages.CreateIn) { d.Name = "-a" }, "name must be"},
		"a long name":                          {func(d *pages.CreateIn) { d.Name = strings.Repeat("a", 64) }, "name must be"},
		"no agent":                             {func(d *pages.CreateIn) { d.Agent = " " }, "send agent: the name of the code or job that sends the page's data"},
		"an agent that names nobody":           {func(d *pages.CreateIn) { d.Agent = "Assistant" }, `agent "Assistant" doesn't say who made the page`},
		"an agent on two lines":                {func(d *pages.CreateIn) { d.Agent = "a\nb" }, "agent must be plain text"},
		"a long agent":                         {func(d *pages.CreateIn) { d.Agent = strings.Repeat("a", 61) }, "agent must be at most"},
		"no style":                             {func(d *pages.CreateIn) { d.Style = "" }, "style must be one of brief, report, monitor, records, decision, app"},
		"an unknown style":                     {func(d *pages.CreateIn) { d.Style = "classic" }, "style must be one of"},
		"a page that doesn't compile":          {func(d *pages.CreateIn) { d.Source = "export default (" }, "the page doesn't compile"},
		"an import the kit doesn't have": {func(d *pages.CreateIn) {
			d.Source = `import { max } from "d3"; export default () => <p>{max([1, 2])}</p>;`
		}, `import "d3" is not allowed`},
		"the browser's storage": {func(d *pages.CreateIn) {
			d.Source = strings.Replace(d.Source, "<p>", `<p ref={() => localStorage.setItem("k", "v")}>`, 1)
		}, "the page uses localStorage, which a sealed page doesn't have, so it would fail as it opens. Keep what the owner does on the page with usePageState"},
		"session storage and IndexedDB": {func(d *pages.CreateIn) {
			d.Source = strings.Replace(d.Source, "<p>", `<p ref={() => { sessionStorage.clear(); window.indexedDB.open("x"); }}>`, 1)
		}, "the page uses sessionStorage and indexedDB"},
		"no schema":                 {func(d *pages.CreateIn) { d.DataSchema = nil }, "data_schema is required"},
		"a sample that doesn't fit": {func(d *pages.CreateIn) { d.SampleData = json.RawMessage(`{"n":"many"}`) }, "sample_data doesn't match data_schema"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := draft(t)
			tc.change(&d)
			_, err := hub.Pages.Create(t.Context(), d)
			var in *pages.InputError
			if !errors.As(err, &in) || !strings.Contains(in.Msg, tc.want) {
				t.Errorf("want an input error containing %q, got %v", tc.want, err)
			}
		})
	}
	if out, _ := hub.Pages.List(t.Context()); len(out.Pages) != 0 {
		t.Errorf("a refused page was stored: %+v", out.Pages)
	}
}

// An agent that already has the page's data sends it with the page: one call, and the page
// shows it at once, to its owner and to a visitor.
func TestCreateWithData(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	const real = `{"headline":"57 people signed up this week, 15 more than last","n":57}`

	// Data alone: it's the page's data, and the hub keeps it as the sample too.
	d := draft(t)
	d.SampleData, d.Data, d.DataAsOf = nil, jsonOf(t, real), "now"
	out, err := hub.Pages.Create(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	if out.ShowsSample || out.Revision != 1 || len(out.Warnings) != 0 {
		t.Errorf("a page made with its data: %+v, warnings %v", out.PageRef, out.Warnings)
	}
	for _, want := range []string{"page_url", "shows the data you sent", "nothing more to push and nothing to read back", "send_data", "Only the owner can share"} {
		if !strings.Contains(out.Next, want) {
			t.Errorf("next should mention %q: %s", want, out.Next)
		}
	}
	if strings.Contains(out.Next, "sample") {
		t.Errorf("next speaks of a sample the agent never sent: %s", out.Next)
	}
	got, err := hub.Pages.Get(ctx, "weekly-signups")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Data) != real || string(got.SampleData) != real || got.DataAsOf == "" || got.ShowsSample {
		t.Errorf("get_page after a create with data: data %s, sample %s, as of %q", got.Data, got.SampleData, got.DataAsOf)
	}
	for _, owner := range []bool{true, false} {
		_, v, err := hub.Pages.ViewOf(ctx, "weekly-signups", owner)
		if err != nil || v.Sample || v.Delivery.Waiting || string(v.Delivery.Data) != real || v.Freshness == nil || v.DataRev != 1 {
			t.Errorf("the view (owner %v): %+v, %v", owner, v, err)
		}
	}
	// A later push replaces the data and leaves the kept sample as it was.
	if _, err := hub.Pages.Push(ctx, "weekly-signups", pages.PushIn{
		Data: jsonOf(t, `{"headline":"61 people signed up this week","n":61}`), DataAsOf: "now",
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := hub.Pages.Get(ctx, "weekly-signups"); string(got.SampleData) != real || !strings.Contains(string(got.Data), "61") {
		t.Errorf("after a push: data %s, sample %s", got.Data, got.SampleData)
	}

	// Both: the sample stays the agent's own, and the data is what the page shows.
	both := draft(t)
	both.Name, both.Data, both.DataAsOf = "both", jsonOf(t, real), "2026-11-16T09:00:00Z"
	out, err = hub.Pages.Create(ctx, both)
	if err != nil || out.ShowsSample {
		t.Fatalf("a sample and data together: %+v, %v", out.PageRef, err)
	}
	got, _ = hub.Pages.Get(ctx, "both")
	if string(got.SampleData) != testutil.StyledSample || string(got.Data) != real || got.DataAsOf != "2026-11-16T09:00:00Z" {
		t.Errorf("both kept apart: data %s, sample %s, as of %s", got.Data, got.SampleData, got.DataAsOf)
	}
	// Data dated days before it was sent is stored, and the answer asks whether that's
	// right. No edit to the page mends a date, so next doesn't send the agent to one.
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "data_as_of is") ||
		!strings.Contains(out.Next, "The warning about data_as_of") || strings.Contains(out.Next, "update_page") {
		t.Errorf("old data should warn, and next should say what the warning is about: %v / %s", out.Warnings, out.Next)
	}
	// With a warning about the layout as well, next says how to mend that one, and still
	// points at the date.
	plain := both
	plain.Name, plain.Source = "both-plain", testutil.PageSource
	out, err = hub.Pages.Create(ctx, plain)
	if err != nil || len(out.Warnings) < 2 || !strings.Contains(out.Next, "update_page") || !strings.Contains(out.Next, "The warning about data_as_of") {
		t.Errorf("a layout warning and an old date: %v / %s / %v", out.Warnings, out.Next, err)
	}

	// A null beside the one that's sent is a field left empty, not a value.
	for name, change := range map[string]func(*pages.CreateIn){
		"null-sample": func(d *pages.CreateIn) { d.SampleData, d.Data, d.DataAsOf = jsonOf(t, `null`), jsonOf(t, real), "now" },
		"null-data":   func(d *pages.CreateIn) { d.Data = jsonOf(t, `null`) },
	} {
		d := draft(t)
		d.Name = name
		change(&d)
		out, err := hub.Pages.Create(ctx, d)
		if err != nil || out.ShowsSample != (name == "null-data") {
			t.Errorf("%s: %+v, %v", name, out.PageRef, err)
		}
	}

	// An app made with its starting content is live for a visitor at once.
	app := draft(t)
	app.Name, app.Style, app.SampleData, app.Data, app.DataAsOf = "tip-split", "app", nil, jsonOf(t, real), "now"
	appOut, err := hub.Pages.Create(ctx, app)
	if err != nil || appOut.ShowsSample {
		t.Fatalf("an app with its content: %+v, %v", appOut.PageRef, err)
	}
	for _, want := range []string{"live with the content you sent", "Tell the owner which of that content you made up",
		"what a visitor does shows only on their own screen and is gone when they reload"} {
		if !strings.Contains(appOut.Next, want) {
			t.Errorf("an app's next should mention %q: %s", want, appOut.Next)
		}
	}
	if strings.Contains(appOut.Next, "push_data") {
		t.Errorf("an app made with its content has nothing to push: %s", appOut.Next)
	}
}

// What create_page refuses about the data sent with it, each said before the page is
// kept, and each beside the sample-only page that's still made.
func TestCreateWithDataRefuses(t *testing.T) {
	hub := testutil.New(t)
	const real = `{"headline":"57 people signed up this week","n":57}`
	big := `{"headline":"` + strings.Repeat("a", pages.MaxJSONBytes) + `","n":1}`
	cases := map[string]struct {
		change func(*pages.CreateIn)
		want   string
	}{
		"neither a sample nor data": {func(d *pages.CreateIn) { d.SampleData = nil }, "send what the page shows: data with data_as_of"},
		"a time with no data":       {func(d *pages.CreateIn) { d.DataAsOf = "now" }, "data_as_of says when data was true, and no data came with it"},
		"data with no time":         {func(d *pages.CreateIn) { d.Data = json.RawMessage(real) }, `data_as_of is required: "now"`},
		"a time that isn't one":     {func(d *pages.CreateIn) { d.Data, d.DataAsOf = json.RawMessage(real), "today" }, `or "now" for data that's true as you send it`},
		"data that doesn't fit": {func(d *pages.CreateIn) {
			d.SampleData, d.Data, d.DataAsOf = nil, json.RawMessage(`{"headline":"x","n":"many"}`), "now"
		}, "data doesn't match data_schema:\n- n"},
		"data that doesn't fit, beside a sample that does": {func(d *pages.CreateIn) {
			d.Data, d.DataAsOf = json.RawMessage(`{"n":1}`), "now"
		}, "data doesn't match data_schema:\n"},
		// The sample's repair isn't the data's: what's stored is what was sent, so data sent
		// as a string holding JSON is refused as the string it is.
		"data as a string holding JSON": {func(d *pages.CreateIn) {
			d.SampleData, d.Data, d.DataAsOf = nil, mustJSON(t, real), "now"
		}, "data doesn't match data_schema:\n"},
		"data over the limit": {func(d *pages.CreateIn) {
			d.SampleData, d.Data, d.DataAsOf = nil, json.RawMessage(big), "now"
		}, "data is over 1024 KB"},
		// Data that fits doesn't carry a sample that doesn't.
		"a sample that doesn't fit, beside data that does": {func(d *pages.CreateIn) {
			d.SampleData, d.Data, d.DataAsOf = json.RawMessage(`{"n":"many"}`), json.RawMessage(real), "now"
		}, "sample_data doesn't match data_schema"},
		"null for both": {func(d *pages.CreateIn) {
			d.SampleData, d.Data = json.RawMessage(`null`), json.RawMessage(`null`)
		}, "sample_data doesn't match data_schema"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := draft(t)
			tc.change(&d)
			_, err := hub.Pages.Create(t.Context(), d)
			var in *pages.InputError
			if !errors.As(err, &in) || !strings.Contains(in.Msg, tc.want) {
				t.Errorf("want an input error containing %q, got %v", tc.want, err)
			}
			if strings.HasPrefix(tc.want, "data doesn't match") && strings.Contains(in.Msg, "sample_data") {
				t.Errorf("the refusal blames a sample for the data: %s", in.Msg)
			}
		})
	}
	if out, _ := hub.Pages.List(t.Context()); len(out.Pages) != 0 {
		t.Errorf("a refused page was stored: %+v", out.Pages)
	}
	// The control: the same page with its sample alone is made, and a sample sent as a
	// string holding JSON is still repaired.
	d := draft(t)
	d.SampleData = mustJSON(t, testutil.StyledSample)
	if out, err := hub.Pages.Create(t.Context(), d); err != nil || !out.ShowsSample {
		t.Errorf("the page with its sample: %+v, %v", out.PageRef, err)
	}
}

// Storage named in words, in a string, as a data field or as an object's key isn't a use of it.
func TestCreateAllowsStorageInWords(t *testing.T) {
	hub := testutil.New(t)
	d := draft(t)
	d.Source = strings.Replace(d.Source, "<p>", `<p title="Not kept in localStorage" data-x={{ localStorage: 1 }.localStorage}>Saved in localStorage? No. {(d as any).sessionStorage}`, 1)
	if _, err := hub.Pages.Create(t.Context(), d); err != nil {
		t.Fatal(err)
	}
}

// Small models send JSON wrapped in a string. A schema is never a string, so it's always
// unwrapped; a sample only when the schema refuses it as sent.
func TestJSONSentInsideAString(t *testing.T) {
	hub := testutil.New(t)
	d := draft(t)
	d.DataSchema, d.SampleData = mustJSON(t, testutil.StyledSchema), mustJSON(t, testutil.StyledSample)
	if _, err := hub.Pages.Create(t.Context(), d); err != nil {
		t.Fatalf("a schema and sample sent as strings: %v", err)
	}
	got, err := hub.Pages.Get(t.Context(), "weekly-signups")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.SampleData) != testutil.StyledSample || string(got.DataSchema) != testutil.StyledSchema {
		t.Errorf("the sample and the schema should be stored as the JSON they held: %s %s", got.SampleData, got.DataSchema)
	}
}

func TestGetAndList(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	if out, err := hub.Pages.List(ctx); err != nil || out.Pages == nil || len(out.Pages) != 0 {
		t.Errorf("an empty hub lists no pages, as an empty list: %#v, %v", out.Pages, err)
	}
	hub.CreatePage(t, "first")
	hub.CreatePage(t, "second")

	got, err := hub.Pages.Get(ctx, "first")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "first" || got.Source != testutil.PageSource || got.Style != "brief" || !got.ShowsSample || got.Data != nil {
		t.Errorf("get_page: %+v", got)
	}
	for _, missing := range []string{"nope", "First", "", "../x", strings.Repeat("a", 500)} {
		_, err := hub.Pages.Get(ctx, missing)
		if !errors.Is(err, pages.ErrNotFound) || !strings.Contains(err.Error(), "list_pages") {
			t.Errorf("get_page %q: %v, want not found, saying what to do", missing, err)
		}
		if len(err.Error()) > 300 {
			t.Errorf("the error for a %d-character name is %d characters", len(missing), len(err.Error()))
		}
	}
	out, _ := hub.Pages.List(ctx)
	if len(out.Pages) != 2 {
		t.Fatalf("the list: %+v", out.Pages)
	}
}

// The owner sees the sample until data arrives. A visitor with a share link never does:
// they wait for the real thing.
func TestWhatAPageShows(t *testing.T) {
	hub := testutil.New(t)
	p := hub.CreatePage(t, "signups")

	_, owner, err := hub.Pages.ViewOf(t.Context(), "signups", true)
	if err != nil {
		t.Fatal(err)
	}
	if !owner.Sample || string(owner.Delivery.Data) != testutil.PageSample || owner.Delivery.Waiting || owner.Delivery.ReadOnly {
		t.Errorf("the owner's view: %+v", owner)
	}
	if owner.PageID != p.ID || owner.LayoutRev != 1 || owner.DataRev != 0 || owner.Freshness != nil {
		t.Errorf("the owner's stamp: %+v", owner)
	}
	_, visitor, err := hub.Pages.ViewOf(t.Context(), "signups", false)
	if err != nil {
		t.Fatal(err)
	}
	if visitor.Sample || visitor.Delivery.Data != nil || !visitor.Delivery.Waiting || !visitor.Delivery.ReadOnly {
		t.Errorf("a visitor's view: %+v", visitor)
	}
	if _, _, err := hub.Pages.ViewOf(t.Context(), "nope", true); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a missing page: %v", err)
	}
}

func TestBearerKey(t *testing.T) {
	for header, want := range map[string]string{
		"Bearer hk_abc":     "hk_abc",
		"bearer hk_abc":     "hk_abc", // the scheme's case doesn't matter
		"BEARER   hk_abc  ": "hk_abc",
		"Bearer hk_abc\r\n": "hk_abc", // a key pasted with its line break
		"  Bearer hk_abc":   "hk_abc",
		"":                  "",
		"hk_abc":            "",
		"Basic hk_abc":      "",
		"Bearer":            "",
		"Bearerhk_abc":      "",
	} {
		if got := pages.BearerKey(header); got != want {
			t.Errorf("BearerKey(%q) = %q, want %q", header, got, want)
		}
	}
}

// The validator has no guard of its own against a schema that applies itself to the same
// piece of data for ever, and a loop there would take the whole hub down. Every keyword
// that applies a schema in place is checked, the older "dependencies" among them.
func TestSchemasThatNeverReachTheDataAreRefused(t *testing.T) {
	hub := testutil.New(t)
	for name, schema := range map[string]string{
		"a ref to itself":          `{"$ref":"#"}`,
		"through allOf":            `{"$defs":{"a":{"allOf":[{"$ref":"#/$defs/a"}]}},"$ref":"#/$defs/a"}`,
		"through dependentSchemas": `{"$defs":{"a":{"dependentSchemas":{"x":{"$ref":"#/$defs/a"}}}},"$ref":"#/$defs/a"}`,
		"through dependencies":     `{"$defs":{"a":{"dependencies":{"x":{"$ref":"#/$defs/a"}}}},"$ref":"#/$defs/a"}`,
	} {
		t.Run(name, func(t *testing.T) {
			d := draft(t)
			d.DataSchema = jsonOf(t, schema)
			_, err := hub.Pages.Create(t.Context(), d)
			var in *pages.InputError
			if !errors.As(err, &in) || !strings.Contains(in.Msg, "loop") {
				t.Errorf("want a refusal naming the loop, got %v", err)
			}
		})
	}
	// A loop through the data's own nesting stops when the data does, and a dependency that
	// only names other fields is no schema at all.
	for name, schema := range map[string]string{
		"a tree":                `{"$defs":{"n":{"type":"object","properties":{"kids":{"type":"array","items":{"$ref":"#/$defs/n"}}}}},"$ref":"#/$defs/n"}`,
		"dependencies as names": `{"type":"object","dependencies":{"headline":["n"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			d := draft(t)
			d.Name, d.DataSchema = "", jsonOf(t, schema)
			d.Title = name
			if _, err := hub.Pages.Create(t.Context(), d); err != nil {
				t.Errorf("a schema that's fine was refused: %v", err)
			}
		})
	}
}

// The database reads each page's headline out of its data and stops at 1,000 levels of
// nesting, failing every list of pages past that. Data that deep is refused at the door.
func TestDataNestedTooDeeplyIsRefused(t *testing.T) {
	hub := testutil.New(t)
	nest := func(levels int) any {
		var v any = "x"
		for range levels {
			v = []any{v}
		}
		return map[string]any{"headline": "h", "n": 1, "deep": v}
	}
	d := draft(t)
	d.DataSchema = jsonOf(t, `{"type":"object"}`)
	d.SampleData = mustJSON(t, nest(pages.MaxJSONDepth))
	_, err := hub.Pages.Create(t.Context(), d)
	var in *pages.InputError
	if !errors.As(err, &in) || !strings.Contains(in.Msg, "nested more than 100 levels") {
		t.Errorf("a sample nested too deeply: %v", err)
	}
	// Brackets inside text aren't nesting.
	d.SampleData = mustJSON(t, map[string]any{"headline": strings.Repeat("[{", 500) + `\"`, "n": 1})
	if _, err := hub.Pages.Create(t.Context(), d); err != nil {
		t.Errorf("a sample with brackets in its text: %v", err)
	}
	d.Name, d.SampleData = "almost-too-deep", mustJSON(t, nest(pages.MaxJSONDepth-2))
	if _, err := hub.Pages.Create(t.Context(), d); err != nil {
		t.Errorf("a sample just inside the limit: %v", err)
	}
	if _, err := hub.Pages.List(t.Context()); err != nil {
		t.Errorf("listing pages with deep samples: %v", err)
	}
}

// A page's data is kept as the text that was sent: its keys in the agent's order, which is
// a table's column order, and every digit of its numbers, which are often ids.
func TestLargeNumbersKeepEveryDigit(t *testing.T) {
	hub := testutil.New(t)
	raw := `{"agent":"museum","title":"Ids","style":"brief","source":` + string(mustJSON(t, testutil.StyledSource)) + `,
		"data_schema":{"type":"object"},"sample_data":{"zeta":1,"headline":"h","alpha":2,"id":9007199254740993,"price":0.10}}`
	var in pages.CreateIn
	if err := pages.DecodeJSON([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Pages.Create(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	p, err := hub.Store.PageByName(t.Context(), "ids")
	const sent = `{"zeta":1,"headline":"h","alpha":2,"id":9007199254740993,"price":0.10}`
	if err != nil || string(p.SampleData) != sent {
		t.Errorf("the stored sample: %s, %v; want it as sent", p.SampleData, err)
	}
	got, err := hub.Pages.Get(t.Context(), "ids")
	if err != nil {
		t.Fatal(err)
	}
	if out := string(mustJSON(t, got)); !strings.Contains(out, `"sample_data":`+sent) {
		t.Errorf("get_page's answer should carry the sample as sent: %s", out)
	}
}

func TestDecodeJSON(t *testing.T) {
	var in pages.CreateIn
	for name, raw := range map[string]string{
		"a misspelled field":       `{"titel":"x"}`,
		"not JSON":                 `{`,
		"something after the JSON": `{"title":"x"} {"title":"y"}`,
		"a list":                   `[]`,
	} {
		err := pages.DecodeJSON([]byte(raw), &in)
		var ie *pages.InputError
		if !errors.As(err, &ie) {
			t.Errorf("%s: %v, want an input error", name, err)
		}
	}
}

// What isn't a page's name is never repeated back: it's whatever was pasted there, and
// errors are logged.
func TestAMissingPageNeverEchoesWhatIsNotAName(t *testing.T) {
	hub := testutil.New(t)
	// The hub's own key, as an assistant might paste it by mistake.
	_, err := hub.Pages.Get(t.Context(), hub.Key)
	if !errors.Is(err, pages.ErrNotFound) || strings.Contains(err.Error(), hub.Key) || !strings.Contains(err.Error(), "list_pages") {
		t.Errorf("a key where a name goes: %v", err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// An import the page can't have but never uses is dropped as the page compiles, so the
// page works; a warning says the source still names it.
func TestUnusedUnallowedImportWarns(t *testing.T) {
	hub := testutil.New(t)
	d := draft(t)
	d.Source = `import x from "https://example.com/x.js";` + "\n" + testutil.StyledSource
	out, err := hub.Pages.Create(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	want := `The page imports "https://example.com/x.js", which pages can't import. It isn't used`
	if !slices.ContainsFunc(out.Warnings, func(w string) bool { return strings.HasPrefix(w, want) }) {
		t.Errorf("warnings %q should say %q", out.Warnings, want)
	}
	got, err := hub.Pages.Get(t.Context(), out.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Warnings, out.Warnings) {
		t.Errorf("get_page's warnings %q differ from create_page's %q", got.Warnings, out.Warnings)
	}
}
