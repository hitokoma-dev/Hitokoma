package pages_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// lintPage compiles a page with the fake kit and lints it.
func lintPage(t *testing.T, style, title, source, schema, sample string) []string {
	t.Helper()
	hub := testutil.New(t)
	js, err := hub.Pages.Compiler.Compile(source)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	return pages.Lint(store.Layout{
		Style: style, Title: title, Source: source, CompiledJS: js,
		DataSchema: json.RawMessage(schema), SampleData: json.RawMessage(sample),
	})
}

// plain is page with Stats, DataTable and Meter imported, for the check on pages that
// show numbers without drawing them.
func plain(body string) string {
	return strings.Replace(page(body), "import { Headline, Page }", "import { DataTable, Headline, Meter, Page, Stats }", 1)
}

// drawn is page with BigNumber and Trend imported, for the check on a history drawn twice.
func drawn(body string) string {
	return strings.Replace(page(body), "import { Headline, Page }", "import { BigNumber, Headline, Page, Trend }", 1)
}

// withConst is src with a line of its own before the component's return, such as a const.
func withConst(line, src string) string {
	return strings.Replace(src, "  return (", "  "+line+"\n  return (", 1)
}

// page is the clean styled page with one line of its body replaced.
func page(body string) string {
	return strings.Replace(testutil.StyledSource, "<p>{d.n} signups</p>", body, 1)
}

func TestLint(t *testing.T) {
	const schema, sample = testutil.StyledSchema, testutil.StyledSample
	cases := map[string]struct {
		style, source, schema, sample string
		want                          string // the one warning expected, or "" for none
	}{
		"a clean page": {"monitor", testutil.StyledSource, schema, sample, ""},
		"no usePageData": {"monitor", `import { Headline, Page } from "hitokoma/blocks";
export default () => <Page><Headline title="Signups" /></Page>;`, schema, sample, "never calls usePageData"},
		"no headline in the data": {"monitor", strings.Replace(testutil.StyledSource, "d.headline", `"Signups"`, 1),
			`{"type":"object","properties":{"n":{"type":"number"}}}`, `{"n":42}`, "data_schema has no headline"},
		"headline not rendered": {"monitor", `import { usePageData } from "hitokoma";
import { Page } from "hitokoma/blocks";
export default () => { const d = usePageData<{ n: number }>(); return <Page><p>{d.n}</p></Page>; };`,
			schema, sample, "doesn't render Headline"},
		"a long headline": {"monitor", testutil.StyledSource, schema,
			`{"headline":"` + strings.Repeat("word ", 25) + `","n":1}`, "headline is 125 characters, too long to read at a glance: keep it under 90"},
		"a headline a little over the guide's limit passes": {"monitor", testutil.StyledSource, schema,
			`{"headline":"` + strings.Repeat("word ", 22) + `","n":1}`, ""},
		"an HSL wrapper around a token": {"monitor", page(`<p style={{ backgroundColor: "hsl(var(--background))" }}>{d.n}</p>`),
			schema, sample, "(hsl(var(--background)))"},
		"a headline that repeats the title": {"monitor", testutil.StyledSource, schema,
			`{"headline":"signups","n":1}`, "repeats the title"},
		"no blocks": {"monitor", `import { usePageData } from "hitokoma";
export default () => { const d = usePageData<{ headline: string; n: number }>(); return <h1>{d.headline} {d.n}</h1>; };`,
			schema, sample, "uses nothing from hitokoma/blocks"},
		"palette classes": {"monitor", page(`<p className="mt-4 text-red-600 dark:bg-zinc-900">{d.n}</p>`), schema, sample,
			"(text-red-600, dark:bg-zinc-900) break dark mode"},
		"colour literals": {"monitor", page(`<p style={{ color: "#3b82f6", border: "1px solid #ddd" }}>{d.n}</p>`), schema, sample,
			"(#3b82f6, solid #ddd)"},
		"a named colour and inline type": {"monitor", page(`<p style={{ fill: "white", fontSize: 11 }}>{d.n}</p>`), schema, sample,
			"(white, fontSize)"},
		"an arbitrary text size": {"monitor", page(`<p className="text-[11px]">{d.n}</p>`), schema, sample, "(text-[11px])"},
		"theme colours pass": {"monitor", page(`<p className="text-muted-foreground bg-muted text-sm" style={{ color: "var(--chart-1)" }}>{d.n}</p>`),
			schema, sample, ""},
		"Recharts' default colours pass": {"monitor", page(`<p data-fill="#8884d8">{d.n}</p>`), schema, sample, ""},
		"an address in the code": {"monitor", page("<a href={`https://tickets.example.com/${d.n}`}>{d.n}</a>"), schema, sample,
			"Links written in the page's code (https://tickets.example.com/…)"},
		"an address in prose or a comment passes": {"monitor", page(`{/* see https://example.com */}<p title="See https://example.com">{d.n}</p>`),
			schema, sample, ""},
		"an address shown as text passes": {"monitor", page(`<p><code>https://docs.example.com/setup</code> {d.n}</p>`), schema, sample, ""},
		"a prefix cut from an address passes": {"monitor", page(`<a href={(d as any).repo}>{(d as any).repo.replace("https://github.com/", "")} {d.n}</a>`),
			schema, sample, ""},
		"an address's scheme checked passes": {"monitor", page(`<p>{(d as any).repo.startsWith("https://") ? "Secure" : "Plain"} {d.n}</p>`),
			schema, sample, ""},
		"an address the page goes to with location.replace": {"monitor", page(`<p onClick={() => location.replace("https://docs.example.com/")}>{d.n}</p>`),
			schema, sample, "Links written in the page's code (https://docs.example.com/)"},
		"a ticket number passes": {"monitor", page(`<p data-ticket="#2041">#123 {d.n}</p>`), schema, sample, ""},
		"a fetch, with its address": {"monitor", page(`<button onClick={() => fetch("https://example.com/quote")}>{d.n}</button>`),
			schema, sample, "The page calls fetch, which the sealed frame blocks"},
		"a socket and a beacon": {"monitor", page(`<p ref={() => { new WebSocket("wss://example.com"); navigator.sendBeacon("/x"); }}>{d.n}</p>`),
			schema, sample, "calls WebSocket, sendBeacon"},
		"fetch named in words passes": {"monitor", page(`<p title="fetch() the data">We fetch (nightly) {d.n}</p>`), schema, sample, ""},
		"the browser's storage, on a page stored before it was refused": {"monitor", page(`<p ref={() => window.localStorage.setItem("k", "v")}>{d.n}</p>`),
			schema, sample, "uses localStorage, which a sealed page doesn't have"},
		"storage named in words passes": {"monitor", page(`<p>Saved in localStorage? No {d.n}</p>`), schema, sample, ""},
		"a field or key named like storage passes": {"monitor", page(`<p data-x={{ localStorage: 1 }.localStorage}>{(d as any).localStorage ?? d.n}</p>`),
			schema, sample, ""},
		"spark in a label isn't a spark": {"monitor", plain(`<Stats items={[{ label: "spark jobs", value: d.n }]} />`),
			schema, sample, "shows its numbers only as figures and tables"},
		"figures with a progress bar pass": {"monitor", plain(`<Stats items={[{ label: "Signups", value: d.n }]} /><progress value={d.n} max={50} />`),
			schema, sample, ""},
		"a monitor of figures and a table": {"monitor", plain(`<Stats items={[{ label: "Signups", value: d.n }]} /><DataTable rows={[]} />`),
			schema, sample, "shows its numbers only as figures and tables"},
		"a report of a plain table": {"report", plain(`<table><tbody><tr><td>{d.n}</td></tr></tbody></table>`),
			schema, sample, "shows its numbers only as figures and tables"},
		"figures with a meter pass": {"monitor", plain(`<Stats items={[{ label: "Signups", value: d.n }]} /><Meter label="Done" value={d.n} max={50} />`),
			schema, sample, ""},
		"figures with a spark pass": {"monitor", plain(`<Stats items={[{ label: "Signups", value: d.n, spark: [1, 2, d.n] }]} />`),
			schema, sample, ""},
		"figures with a drawing of its own pass": {"monitor", plain(`<Stats items={[{ label: "Signups", value: d.n }]} /><svg viewBox="0 0 10 10"><rect width={d.n} height="2" /></svg>`),
			schema, sample, ""},
		"a brief of figures passes": {"brief", plain(`<Stats items={[{ label: "Signups", value: d.n }]} />`), schema, sample, ""},
		"a spark and a Trend of the same history": {"brief", drawn(`<BigNumber label="Signups" value={String(d.n)} spark={(d as any).daily.map((x) => x.n)} /><Trend data={(d as any).daily} x="day" y="n" />`),
			schema, sample, "A spark and a Trend both draw n from d.daily"},
		"the same history cut to a week": {"brief", drawn(`<BigNumber label="Signups" value={String(d.n)} spark={(d as any).daily.slice(-7).map((x) => x.n)} /><Trend data={(d as any).daily.slice(-7)} x="day" y="n" />`),
			schema, sample, "both draw n from d.daily"},
		"a spark of one measure and a Trend of another, over the same rows, pass": {"brief", drawn(`<BigNumber label="Errors" value={String(d.n)} spark={(d as any).daily.map((x) => x.errors)} /><Trend data={(d as any).daily} x="day" y="latency" />`),
			schema, sample, ""},
		"a spark of rows whose measure can't be read": {"brief", drawn(`<BigNumber label="Signups" value={String(d.n)} spark={(d as any).daily} /><Trend data={(d as any).daily} x="day" y="n" />`),
			schema, sample, "both draw d.daily."},
		"a spark and a Trend of different histories pass": {"brief", drawn(`<BigNumber label="Signups" value={String(d.n)} spark={(d as any).latency} /><Trend data={(d as any).daily} x="day" y="n" />`),
			schema, sample, ""},
		// spark={spark} compiles to the shorthand { spark }, and the const is followed once.
		"a spark set by a const, and a Trend of the same history": {"brief", withConst(`const spark = (d as any).daily.map((x) => x.n);`,
			drawn(`<BigNumber label="Signups" value={String(d.n)} spark={spark} /><Trend data={(d as any).daily} x="day" y="n" />`)),
			schema, sample, "both draw n from d.daily"},
		"a spark set by a const of another name": {"brief", withConst(`const weekly = (d as any).daily.map((x) => x.n);`,
			drawn(`<BigNumber label="Signups" value={String(d.n)} spark={weekly} /><Trend data={(d as any).daily} x="day" y="n" />`)),
			schema, sample, "both draw n from d.daily"},
		"a spark set by a const of another measure passes": {"brief", withConst(`const spark = (d as any).daily.map((x) => x.errors);`,
			drawn(`<BigNumber label="Errors" value={String(d.n)} spark={spark} /><Trend data={(d as any).daily} x="day" y="latency" />`)),
			schema, sample, ""},
		"a spark set by a later name in a const": {"brief", withConst(`const m = d.n, spark = (d as any).daily.map((x) => x.n);`,
			drawn(`<BigNumber label="Signups" value={String(m)} spark={spark} /><Trend data={(d as any).daily} x="day" y="n" />`)),
			schema, sample, "both draw n from d.daily"},
		"a Trend given its rows by the shorthand": {"brief", withConst("const data = (d as any).daily;\n  const spark = data.map((x) => x.n);",
			drawn(`<BigNumber label="Signups" value={String(d.n)} spark={spark} /><Trend data={data} x="day" y="n" />`)),
			schema, sample, "both draw n from data"},
		"a spark of a rate beside a Trend of its count passes": {"brief", withConst(`const spark = (d as any).daily.map((x) => x.errors / x.requests);`,
			drawn(`<BigNumber label="Error rate" value={String(d.n)} spark={spark} /><Trend data={(d as any).daily} x="day" y="errors" />`)),
			schema, sample, ""},
		// The name is followed to where it was last set before the spark, not to another
		// component's const of the same name.
		"a spark named like another component's const passes": {"brief", strings.Replace(
			withConst(`const spark = (d as any).weekly.map((x) => x.n);`,
				drawn(`<Peak d={d} /><BigNumber label="Signups" value={String(d.n)} spark={spark} /><Trend data={(d as any).daily} x="day" y="n" />`)),
			"export default", "function Peak({ d }: { d: any }) {\n  const spark = d.daily.map((x) => x.n);\n  return <p>{Math.max(...spark)}</p>;\n}\n\nexport default", 1),
			schema, sample, ""},
		"a name unpacked from the data isn't a spark": {"brief", withConst(`const { spark } = d as any;`,
			drawn(`<p>{d.n}</p><Trend data={spark} x="day" y="n" />`)),
			schema, sample, ""},
		"figures with a spark set by a const pass": {"monitor", withConst(`const spark = [1, 2, d.n];`,
			plain(`<Stats items={[{ label: "Signups", value: d.n, spark }]} />`)), schema, sample, ""},
		"words that call the data a sample": {"monitor", page(`<p title="Illustrative data, not actual deployment records.">Sample figures: {d.n}</p>`),
			schema, sample, `call its data a sample ("Illustrative data, not actual deployment…", "Sample figures: ")`},
		"a sample in another sense is pointed out, with a way out": {"monitor", page(`<p>Blood sample {d.n}</p>`),
			schema, sample, "Leave it if the word means something else here"},
		"a survey's sample size passes": {"monitor", page(`<p>Sample size: {d.n}</p>`), schema, sample, ""},
		"a template's code isn't words": {"monitor", page("<p title={`ID ${(d as any).sample}`}>{d.n} signups</p>"), schema, sample, ""},
		"demo data, in a template's words": {"monitor", page("<p title={`Demo data for ${d.n} signups`}>{d.n}</p>"),
			schema, sample, `("Demo data for …")`},
		"words that name the sample's field pass": {"monitor", page(`<p data-k="sample_data">{d.n} signups</p>`), schema, sample, ""},
		"fields read without their names pass": {"monitor", page(`<ul>{Object.entries(d).map(([k, v]) => <li key={k}>{String(v)}</li>)}</ul>`),
			`{"type":"object","properties":{"headline":{"type":"string"},"n":{"type":"number"},"owner":{"type":"string"}}}`,
			sample, ""},
		"a schema built from $ref isn't second-guessed": {"monitor", testutil.StyledSource,
			`{"$ref":"#/$defs/d","$defs":{"d":{"type":"object","properties":{"headline":{"type":"string"},"n":{"type":"number"}}}}}`,
			sample, ""},
		"a field named outside ASCII isn't listed": {"monitor", testutil.StyledSource,
			`{"type":"object","properties":{"headline":{"type":"string"},"n":{"type":"number"},"東京":{"type":"number"}}}`,
			sample, ""},
		"a destructured namespace import counts": {"monitor", `import * as h from "hitokoma";
import * as b from "hitokoma/blocks";
const { usePageData } = h;
const { Headline, Page } = b;
export default () => { const d = usePageData<{ headline: string; n: number }>(); return <Page><Headline title={d.headline} />{d.n}</Page>; };`,
			schema, sample, ""},
		"fields never read": {"monitor", testutil.StyledSource,
			`{"type":"object","properties":{"headline":{"type":"string"},"n":{"type":"number"},"owner":{"type":"string"},"sla_hours":{"type":"number"}}}`,
			sample, "never reads owner, sla_hours from its data"},
		"a field named only in a type is unread": {"monitor", strings.Replace(testutil.StyledSource, "n: number }", "n: number; owner: string }", 1),
			`{"type":"object","properties":{"headline":{"type":"string"},"n":{"type":"number"},"owner":{"type":"string"}}}`,
			sample, "never reads owner"},
		"a field read as a column key passes": {"monitor", page(`<p data-key="owner">{d.n}</p>`),
			`{"type":"object","properties":{"headline":{"type":"string"},"n":{"type":"number"},"owner":{"type":"string"}}}`,
			sample, ""},
		"an app needs no data and writes its own headline": {"app", `import { usePageState } from "hitokoma";
import { Headline, Page } from "hitokoma/blocks";
export default () => { const [n, setN] = usePageState("n", 0); return <Page><Headline title={n + " clicks"} /><button onClick={() => setN(n + 1)}>+1</button></Page>; };`,
			`{"type":"object","properties":{}}`, `{}`, ""},
		"a freeform page styles itself, with no data and no headline": {"freeform", `import { usePageState } from "hitokoma";
export default function Site() { const [n, setN] = usePageState("n", 0); return <div className="min-h-screen bg-[#1b1b1f] text-[#f5f0e6]" style={{ color: "#f5f0e6", fontSize: 18 }}><h1>Welcome</h1><button onClick={() => setN(n + 1)}>{n}</button></div>; }`,
			`{"type":"object"}`, `{}`, ""},
		"a freeform page is still told what fails in the frame": {"freeform", `export default function Site() { fetch("/x"); return <div className="bg-[#1b1b1f]">Hi</div>; }`,
			`{"type":"object"}`, `{}`, "which the sealed frame blocks"},
		"a freeform page's headline may be its title": {"freeform", `import { usePageData } from "hitokoma";
export default function Site() { const d = usePageData<{ headline: string }>(); return <h1 className="text-[#f5f0e6]">{d.headline}</h1>; }`,
			`{"type":"object","properties":{"headline":{"type":"string"}}}`,
			`{"headline":"Signups"}`, ""},
		"a freeform page's long headline is its own": {"freeform", `import { usePageData } from "hitokoma";
export default function Site() { const d = usePageData<{ headline: string }>(); return <h1>{d.headline}</h1>; }`,
			`{"type":"object","properties":{"headline":{"type":"string"}}}`,
			`{"headline":"` + strings.Repeat("Slow mornings by the sea, wood-fired bowls and long tables ", 3) + `"}`, ""},
		"a freeform page is still told what it never reads": {"freeform", `import { usePageData } from "hitokoma";
export default function Site() { const d = usePageData<{ hours: string }>(); return <p>{d.hours}</p>; }`,
			`{"type":"object","properties":{"hours":{"type":"string"},"rooms":{"type":"array"}}}`, `{"hours":"9 to 5","rooms":[]}`, "never reads rooms"},
		"aliased imports count": {"monitor", `import { usePageData as data } from "hitokoma";
import { Headline as H, Page as P } from "hitokoma/blocks";
export default () => { const d = data<{ headline: string; n: number }>(); return <P><H title={d.headline} />{d.n}</P>; };`,
			schema, sample, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := lintPage(t, tc.style, "Signups", tc.source, tc.schema, tc.sample)
			switch {
			case tc.want == "" && len(got) > 0:
				t.Errorf("want no warnings, got %q", got)
			case tc.want != "" && (len(got) != 1 || !strings.Contains(got[0], tc.want)):
				t.Errorf("want one warning containing %q, got %q", tc.want, got)
			}
		})
	}
}
