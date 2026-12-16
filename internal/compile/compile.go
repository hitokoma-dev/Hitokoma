// Package compile turns a page's TSX into one ES module that runs in the sealed frame.
package compile

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// MaxSourceBytes caps a page's source.
const MaxSourceBytes = 256 << 10

// wrapper is the entry point: it imports the page and hands it to the kit to render.
const wrapper = `import Page from "virtual:page"; import { mount } from "hitokoma"; mount(Page);`

// Compiler compiles pages against one kit version.
// Revision names the code this compiler writes. Raise it when that changes in a way a
// page compiled before can't be left as it was: the hub then compiles every page again
// when it starts (see pages.Recompile).
const Revision = "1"

type Compiler struct {
	exports map[string][]string // bare specifier -> exported names
	specs   []string            // sorted specifiers, for messages
	stubs   map[string]string   // specifier -> stub module exporting the same names
}

// New returns a compiler for a kit whose modules export the given names.
func New(exports map[string][]string) *Compiler {
	c := &Compiler{exports: exports, stubs: make(map[string]string, len(exports))}
	for spec, names := range exports {
		c.specs = append(c.specs, spec)
		// A stub exports every name the real module does, so esbuild can check each
		// named import. String export names cover any name the real module uses.
		var b strings.Builder
		b.WriteString("const v = 0;\nexport {")
		for i, n := range names {
			if i > 0 {
				b.WriteString(",")
			}
			if n == "default" {
				b.WriteString(" v as default")
			} else {
				fmt.Fprintf(&b, " v as %q", n)
			}
		}
		b.WriteString(" };\n")
		c.stubs[spec] = b.String()
	}
	sort.Strings(c.specs)
	return c
}

// Error is a compile failure, worded for the model that wrote the page.
type Error struct{ Messages []string }

func (e *Error) Error() string { return strings.Join(e.Messages, "\n") }

// Compile checks and builds a page. Kit imports stay as bare imports for the frame's
// import map. Any other import, an unknown name from a kit module, a missing default
// export or a syntax error fails with an *Error.
func (c *Compiler) Compile(source string) (string, error) {
	if len(source) > MaxSourceBytes {
		return "", &Error{Messages: []string{fmt.Sprintf("the page source is over %d KB", MaxSourceBytes>>10)}}
	}
	// Pass 1: kit modules resolve to stubs, so every named import is checked.
	if _, err := c.build(source, false); err != nil {
		return "", err
	}
	// Pass 2: the real build, with kit modules left external.
	return c.build(source, true)
}

func (c *Compiler) build(source string, external bool) (string, error) {
	lines := strings.Count(source, "\n") + 1
	// The trailing export makes the page an ES module. Without any import or export,
	// esbuild treats it as CommonJS and the default-export check would pass vacuously.
	source += "\nexport {};\n"
	plugin := api.Plugin{
		Name: "hitokoma",
		Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `^virtual:page$`},
				func(api.OnResolveArgs) (api.OnResolveResult, error) {
					return api.OnResolveResult{Path: "page.tsx", Namespace: "page"}, nil
				})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "page"},
				func(api.OnLoadArgs) (api.OnLoadResult, error) {
					return api.OnLoadResult{Contents: &source, Loader: api.LoaderTSX}, nil
				})
			b.OnResolve(api.OnResolveOptions{Filter: `.*`},
				func(a api.OnResolveArgs) (api.OnResolveResult, error) {
					if _, ok := c.exports[a.Path]; !ok {
						return api.OnResolveResult{}, fmt.Errorf("import %q is not allowed; pages can import only: %s",
							a.Path, strings.Join(c.specs, ", "))
					}
					if external {
						return api.OnResolveResult{Path: a.Path, External: true}, nil
					}
					return api.OnResolveResult{Path: a.Path, Namespace: "kit"}, nil
				})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "kit"},
				func(a api.OnLoadArgs) (api.OnLoadResult, error) {
					stub := c.stubs[a.Path]
					return api.OnLoadResult{Contents: &stub, Loader: api.LoaderJS}, nil
				})
		},
	}

	res := api.Build(api.BuildOptions{
		Stdin:           &api.StdinOptions{Contents: wrapper, Loader: api.LoaderJS},
		Bundle:          true,
		Write:           false,
		Format:          api.FormatESModule,
		Platform:        api.PlatformBrowser,
		Target:          api.ES2022,
		JSX:             api.JSXAutomatic,
		JSXImportSource: "react",
		Plugins:         []api.Plugin{plugin},
		LogLevel:        api.LogLevelSilent,
	})
	errs := res.Errors
	// A missing name reached through a namespace import (icons.Misspelled) is only a
	// warning in esbuild, but it renders as undefined, so treat it as an error.
	for _, w := range res.Warnings {
		if w.ID == "import-is-undefined" {
			errs = append(errs, w)
		}
	}
	if len(errs) > 0 {
		return "", c.explain(errs, lines)
	}
	if len(res.OutputFiles) != 1 {
		return "", errors.New("compile: expected one output file")
	}
	return string(res.OutputFiles[0].Contents), nil
}

var noExport = regexp.MustCompile(`No matching export in "(\w+):([^"]+)" for import "([^"]+)"`)

// explain rewrites esbuild's messages into ones a model can act on. lines is the page's
// own line count; anything past it is the export the compiler appended.
func (c *Compiler) explain(msgs []api.Message, lines int) error {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		text := m.Text
		if g := noExport.FindStringSubmatch(text); g != nil {
			switch ns, mod, name := g[1], g[2], g[3]; {
			case ns == "page" && name == "default":
				text = "the page must `export default` a React component"
			case ns == "kit":
				text = fmt.Sprintf("%q isn't exported by %q", name, mod)
				if near := c.near(mod, name); len(near) > 0 {
					text += "; did you mean " + strings.Join(near, ", ") + "?"
				}
			}
		}
		// esbuild reports the page's location as file "page:page.tsx".
		if l := m.Location; l != nil && strings.HasPrefix(l.File, "page:") {
			if l.Line > lines {
				text = "page.tsx, at the end of the file: " + text
			} else {
				text = fmt.Sprintf("page.tsx:%d:%d: %s\n    %s", l.Line, l.Column+1, text, strings.TrimSpace(l.LineText))
			}
		}
		out = append(out, text)
	}
	return &Error{Messages: out}
}

// near suggests up to five exported names that look like the one asked for.
func (c *Compiler) near(mod, name string) []string {
	want := strings.ToLower(strings.TrimSuffix(name, "Icon"))
	var out []string
	for _, n := range c.exports[mod] {
		l := strings.ToLower(n)
		if strings.Contains(l, want) || (len(l) >= 4 && strings.Contains(want, l)) {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return len(a) - len(b) })
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

// Unallowed lists the modules a page imports that pages can't import, including imports it
// never uses: Compile's build drops those before it checks them, so the page works, but
// its source still says it imports them. This build keeps unused imports
// (preserveValueImports) and drops imports of types alone, and esbuild's parser finds
// them, so code a page only shows as text isn't taken for an import.
func (c *Compiler) Unallowed(source string) []string {
	var out []string
	api.Build(api.BuildOptions{
		Stdin:       &api.StdinOptions{Contents: source, Loader: api.LoaderTSX},
		Bundle:      true,
		Write:       false,
		Format:      api.FormatESModule,
		JSX:         api.JSXPreserve,
		TsconfigRaw: `{"compilerOptions":{"preserveValueImports":true}}`,
		LogLevel:    api.LogLevelSilent,
		Plugins: []api.Plugin{{Name: "imports", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
				if _, ok := c.exports[a.Path]; !ok && !slices.Contains(out, a.Path) {
					out = append(out, a.Path)
				}
				return api.OnResolveResult{Path: a.Path, External: true}, nil
			})
		}}},
	})
	return out
}
