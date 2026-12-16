// Package guide is the page guide a model reads before it writes a page: text/core.md for
// every page and one file per style. MCP's page_guide tool and the HTTP API serve it.
package guide

import (
	"embed"
	"fmt"
	"strings"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
)

//go:embed text
var files embed.FS

// StyleJobs says, for each style, the job a page in it does: how a model chooses one. Every
// style in pages.Styles has an entry here and a guide in text/<style>.md.
var StyleJobs = map[string]string{
	"brief":    "explain one conclusion: what an analysis found, what an incident was, what changed this week and why it matters",
	"report":   "argue a case with evidence: a monthly or quarterly review with several findings, charts and the exact figures behind them",
	"monitor":  "watch something that changes: counts, trends and a list the agent refreshes on each run, such as open incidents or failing jobs",
	"records":  "work through a list one item at a time: accounts, tickets or findings to review, with search, filters and the selected item beside the list",
	"decision": "choose between options: compare vendors, plans or rollouts against the criteria that decide it, with the recommendation first",
	"app":      "be used rather than read: a game, a tool, a list the owner keeps or a calculator, which remembers what the owner does on it",
}

// Guides holds the page guide for each style: the core with the style's own part. With no
// style it's a short list to choose from, so the long guide is read once, for the style
// chosen, and not twice.
type Guides map[string]string

// Load reads text/*.md and fills in the kit's modules.
func Load(kitSpecs []string) Guides {
	var list strings.Builder
	for _, st := range pages.Styles {
		fmt.Fprintf(&list, "- **%s:** %s.\n", st, StyleJobs[st])
	}
	core := Read("core")
	core = strings.Replace(core, "IMPORTS", "`"+strings.Join(kitSpecs, "`, `")+"`", 1)
	g := Guides{"": "# Choose the page's style\n\nEvery Hitokoma page has a style: the hub applies its type, " +
		"colours, spacing and dark mode. Choose by what the reader should get from the page, not by what " +
		"the data looks like:\n\n" + list.String() +
		"\nCall page_guide again with `style` set to the one you chose: that's the guide to writing the " +
		"page, with a complete example.\n"}
	for _, st := range pages.Styles {
		g[st] = strings.Replace(core, "STYLE", st, 1) + "\n" + Read(st)
	}
	return g
}

// Read returns one of the guide's files as written: "core", or a style's name.
func Read(name string) string {
	b, err := files.ReadFile("text/" + name + ".md")
	if err != nil {
		panic(err) // embedded at build time; a test covers every style
	}
	return string(b)
}

// Text is the guide for a style, or the core with the list of styles for any other value.
func (g Guides) Text(style string) string {
	if t, ok := g[style]; ok {
		return t
	}
	return g[""]
}
