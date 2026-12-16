// Package testutil sets up a hub for tests: a store in a temporary directory, the hub's
// key, and a page service with a small fake kit.
package testutil

import (
	"encoding/json"
	"testing"
	"testing/fstest"

	"github.com/hitokoma-dev/hitokoma/internal/compile"
	"github.com/hitokoma-dev/hitokoma/internal/kit"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// PublicURL is the public URL test hubs use.
const PublicURL = "http://127.0.0.1:8080"

// KitExports is the fake kit's modules and their export names.
var KitExports = map[string][]string{
	"react":             {"default", "useMemo", "useState"},
	"react/jsx-runtime": {"Fragment", "jsx", "jsxs"},
	"hitokoma":          {"Markdown", "answer", "mount", "usePageData", "usePageState", "useReadOnly"},
	"hitokoma/blocks":   {"AnswerButton", "BigNumber", "DataTable", "Headline", "Meter", "Page", "Section", "Stats", "Trend"},
	"lucide-react":      {"ChartBar", "TrendingUp"},
}

// Page is a small valid page and data shape.
const (
	PageSource = `import { usePageData } from "hitokoma";
export default function Page() { const d = usePageData<{ n: number }>(); return <p>{d.n}</p>; }`
	PageSchema = `{"type":"object","properties":{"n":{"type":"number"}},"required":["n"]}`
	PageSample = `{"n":42}`
)

// A page that raises no warnings: it reads its data, opens with its headline and is built
// from blocks.
const (
	StyledSource = `import { usePageData } from "hitokoma";
import { Headline, Page } from "hitokoma/blocks";

export default function Signups() {
  const d = usePageData<{ headline: string; n: number }>();
  return (
    <Page>
      <Headline title={d.headline} />
      <p>{d.n} signups</p>
    </Page>
  );
}
`
	StyledSchema = `{"type":"object","properties":{"headline":{"type":"string"},"n":{"type":"number"}},"required":["headline","n"]}`
	StyledSample = `{"headline":"42 people signed up this week, 8 more than last","n":42}`
)

// Hub is a test hub.
type Hub struct {
	Store *store.Store
	Pages *pages.Service
	Kit   *kit.Kit
	Key   string // the hub's key
}

// New returns a hub with its key made.
func New(t *testing.T) *Hub {
	t.Helper()
	st, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	exports, _ := json.Marshal(KitExports)
	imports := map[string]string{}
	for spec := range KitExports {
		imports[spec] = "/kit/v1/" + spec + ".js"
	}
	importMap, _ := json.Marshal(map[string]any{"imports": imports})
	k, err := kit.LoadFS(fstest.MapFS{
		"importmap.json": {Data: importMap},
		"exports.json":   {Data: exports},
		"theme.css":      {Data: []byte(":root{}")},
	})
	if err != nil {
		t.Fatal(err)
	}

	key, err := st.EnsureKey(t.Context())
	if err != nil || key == "" {
		t.Fatalf("the hub's key: %q, %v", key, err)
	}
	return &Hub{
		Store: st, Kit: k, Key: key,
		Pages: &pages.Service{Store: st, Compiler: compile.New(KitExports), KitHash: pages.Marker(k.Hash()), PublicURL: PublicURL},
	}
}

// CreatePage makes a page named name, showing its sample.
func (h *Hub) CreatePage(t *testing.T, name string) store.Page {
	t.Helper()
	if _, err := h.Pages.Create(t.Context(), pages.CreateIn{
		Name: name, Agent: "scanner", Title: "Test page", Style: "brief", Source: PageSource,
		DataSchema: json.RawMessage(PageSchema), SampleData: json.RawMessage(PageSample),
	}); err != nil {
		t.Fatal(err)
	}
	p, err := h.Store.PageByName(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
