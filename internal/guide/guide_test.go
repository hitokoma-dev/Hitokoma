package guide

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/compile"
	"github.com/hitokoma-dev/hitokoma/internal/kit"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// builtKit is the committed kit. It's always there, so a test that needs it fails without
// it and never skips.
func builtKit(t *testing.T) *kit.Kit {
	t.Helper()
	k, err := kit.Load()
	if err != nil {
		t.Fatalf("the kit: %v (internal/kit/dist is committed: run make kit and commit it)", err)
	}
	return k
}

// Models copy a style's example closely, so each must compile against the real kit.
func TestGuideExamplesCompile(t *testing.T) {
	c := compile.New(builtKit(t).Exports())
	for _, style := range pages.Styles {
		t.Run(style, func(t *testing.T) {
			m := regexp.MustCompile("(?s)```tsx\n(.*?)```").FindStringSubmatch(Read(style))
			if m == nil {
				t.Fatal("the style's guide has no tsx example")
			}
			if _, err := c.Compile(m[1]); err != nil {
				t.Fatalf("the example doesn't compile:\n%v", err)
			}
		})
	}
}

// Models copy the examples, so a warning on one would teach every model to ignore
// warnings. Each example is linted as the guide shows it: its source, its documented
// sample unchanged, and a schema with that sample's fields.
func TestGuideExamplesRaiseNoWarnings(t *testing.T) {
	c := compile.New(builtKit(t).Exports())
	for _, style := range pages.Styles {
		t.Run(style, func(t *testing.T) {
			text := Read(style)
			src := regexp.MustCompile("(?s)```tsx\n(.*?)```").FindStringSubmatch(text)
			sample := regexp.MustCompile("(?s)```json\n(.*?)```").FindStringSubmatch(text)
			if src == nil || sample == nil {
				t.Fatal("the style's guide needs a tsx example and a json sample")
			}
			js, err := c.Compile(src[1])
			if err != nil {
				t.Fatalf("the example doesn't compile:\n%v", err)
			}
			var fields map[string]any
			if err := json.Unmarshal([]byte(sample[1]), &fields); err != nil {
				t.Fatalf("the sample isn't a JSON object: %v", err)
			}
			props := map[string]any{}
			for f := range fields {
				props[f] = map[string]any{}
			}
			schema, _ := json.Marshal(map[string]any{"type": "object", "properties": props})
			title := regexp.MustCompile(`(?m)^export default function (\w+)`).FindStringSubmatch(src[1])
			warnings := pages.Lint(store.Layout{
				Style: style, Title: title[1], Source: src[1], CompiledJS: js,
				DataSchema: schema, SampleData: json.RawMessage(sample[1]),
			})
			for _, w := range warnings {
				t.Errorf("warning: %s", w)
			}
		})
	}
}

// Every style a page can choose has a job to choose it by and a guide, and the guide for
// it carries the core with the kit's modules filled in.
func TestEveryStyleHasAGuide(t *testing.T) {
	g := Load([]string{"hitokoma", "hitokoma/blocks"})
	for _, style := range pages.Styles {
		if StyleJobs[style] == "" {
			t.Errorf("%s has no job in StyleJobs", style)
		}
		text := g.Text(style)
		for _, want := range []string{"## Style: " + style, "`hitokoma/blocks`", "the guide for `" + style + "`"} {
			if !strings.Contains(text, want) {
				t.Errorf("the %s guide doesn't contain %q", style, want)
			}
		}
		for _, left := range []string{"IMPORTS", "STYLES", "`STYLE`"} {
			if strings.Contains(text, left) {
				t.Errorf("the %s guide still has the placeholder %s", style, left)
			}
		}
	}
	// With no style it's a short list to choose from, so the long guide is read once.
	chooser := g.Text("")
	if !strings.Contains(chooser, "Call page_guide again with `style`") {
		t.Error("the guide without a style doesn't say how to get one")
	}
	for _, style := range pages.Styles {
		if !strings.Contains(chooser, "**"+style+":** "+StyleJobs[style]) {
			t.Errorf("the chooser doesn't say what %s is for", style)
		}
	}
	if len(chooser) > 1500 || len(chooser)*5 > len(g.Text("brief")) {
		t.Errorf("the chooser is %d bytes, beside a guide of %d: it should be a fraction of it", len(chooser), len(g.Text("brief")))
	}
	if g.Text("nonsense") != g.Text("") {
		t.Error("an unknown style should get the guide without a style")
	}
}

// The guide describes the hub as it is: nothing in it names a step or a module the hub no
// longer has.
func TestTheGuideNamesNothingThatIsGone(t *testing.T) {
	g := Load([]string{"hitokoma"})
	gone := regexp.MustCompile(`(?i)\b(review_url|who_reviews|notes_on_latest|base_version|latest_version|` +
		`page_id|approv\w*|reviewers?|company login)\b`)
	for _, style := range append([]string{""}, pages.Styles...) {
		if found := gone.FindAllString(g.Text(style), -1); len(found) > 0 {
			t.Errorf("the %q guide still says %q", style, found)
		}
	}
}

// A freeform page has a look of its own: its guide leaves out the house look, every
// section of it and the words core.md marks for it, and the house styles' guides leave out
// freeform's.
func TestTheHouseLookIsLeftOutOfFreeform(t *testing.T) {
	g := Load([]string{"hitokoma", "hitokoma/blocks"})
	heading := regexp.MustCompile(`(?m)^## .+$`)
	house, free := heading.FindAllString(Read("house"), -1), heading.FindAllString(Read("freeform-look"), -1)
	if len(house) < 5 || len(free) < 2 {
		t.Fatalf("the looks' sections: %q, %q", house, free)
	}
	for _, style := range pages.Styles {
		text := g.Text(style)
		own, other := house, free
		if style == Freeform {
			own, other = free, house
		}
		for _, h := range own {
			if !strings.Contains(text, h+"\n") {
				t.Errorf("the %s guide is missing %q", style, h)
			}
		}
		for _, h := range other {
			if strings.Contains(text, h+"\n") {
				t.Errorf("the %s guide has %q, from the other look", style, h)
			}
		}
	}
	for _, words := range []string{"including `headline`", "a colour set by hand", "smaller than `text-sm`", "`Findings`"} {
		if strings.Contains(g.Text(Freeform), words) {
			t.Errorf("the freeform guide says %q, which is for the house look", words)
		}
		if !strings.Contains(g.Text("brief"), words) {
			t.Errorf("the brief guide no longer says %q", words)
		}
	}
	if !strings.Contains(g.Text(Freeform), "nothing is sent") || strings.Contains(g.Text("brief"), "This form is a preview") {
		t.Error("the words marked for freeform went to the wrong guide")
	}
}
