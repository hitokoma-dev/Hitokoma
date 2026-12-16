package compile

import (
	"slices"
	"strings"
	"testing"
)

var kitExports = map[string][]string{
	"react":             {"default", "useMemo", "useState"},
	"react/jsx-runtime": {"Fragment", "jsx", "jsxs"},
	"hitokoma":          {"Markdown", "mount", "usePageData"},
	"lucide-react":      {"ChartBar", "ChartBarIcon", "TrendingUp", "TrendingUpIcon"},
}

func compile(t *testing.T, src string) (string, error) {
	t.Helper()
	return New(kitExports).Compile(src)
}

func TestKitImportsStayBare(t *testing.T) {
	out, err := compile(t, `
		import { useState } from "react";
		import { usePageData } from "hitokoma";
		import { TrendingUp } from "lucide-react";
		export default function Page() {
			const data = usePageData<{ n: number }>();
			const [x] = useState(data.n);
			return <p><TrendingUp /> {x}</p>;
		}`)
	if err != nil {
		t.Fatalf("should compile: %v", err)
	}
	for _, want := range []string{`from "react"`, `from "hitokoma"`, `from "lucide-react"`, `from "react/jsx-runtime"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output should keep %s as a bare import", want)
		}
	}
}

func TestTypeOnlyImportsAreIgnored(t *testing.T) {
	_, err := compile(t, `
		import type { NotARealExport } from "react";
		import { type AlsoNotReal } from "hitokoma";
		export default function Page(): null { const x: NotARealExport | AlsoNotReal | null = null; return x; }`)
	if err != nil {
		t.Fatalf("type-only imports shouldn't be checked: %v", err)
	}
}

func TestRejects(t *testing.T) {
	cases := map[string]struct{ src, want string }{
		"npm package": {
			`import _ from "lodash"; export default () => _.noop();`,
			`import "lodash" is not allowed`,
		},
		"url": {
			`import x from "https://evil.example/x.js"; export default () => x;`,
			"is not allowed",
		},
		"relative file": {
			`import x from "./secret"; export default () => x;`,
			"is not allowed",
		},
		"dynamic import of a url": {
			`export default () => { import("https://evil.example/x.js"); return null; };`,
			"is not allowed",
		},
		"node module": {
			`import { readFileSync } from "node:fs"; export default () => readFileSync("/etc/passwd");`,
			"is not allowed",
		},
		"unknown icon": {
			`import { ChartBars } from "lucide-react"; export default () => <ChartBars />;`,
			`"ChartBars" isn't exported by "lucide-react"; did you mean ChartBar`,
		},
		"no default export": {
			`export function Page() { return null; }`,
			"must `export default`",
		},
		"no exports at all": {
			`function Page() { return null; }`,
			"must `export default`",
		},
		"empty source": {
			``,
			"must `export default`",
		},
		"misspelled name through a namespace import": {
			`import * as icons from "lucide-react"; export default () => <icons.ChartBars />;`,
			"ChartBars",
		},
		"syntax error": {
			"export default () => {\n  return <p>{1 +}</p>;\n};",
			"page.tsx:2:",
		},
		"unclosed tag": {
			`export default () => <div>`,
			"at the end of the file",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := compile(t, tc.src)
			if err == nil {
				t.Fatal("expected the build to fail")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error should contain %q, got:\n%v", tc.want, err)
			}
		})
	}
}

func TestSourceSizeLimit(t *testing.T) {
	_, err := compile(t, "export default () => null;\n//"+strings.Repeat("x", MaxSourceBytes))
	if err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatalf("expected a size error, got %v", err)
	}
}

// An import the page never uses is dropped before Compile checks it, so Unallowed finds
// it for a warning. Imports of types alone load nothing and aren't listed, and neither is
// code the page only shows as text.
func TestUnallowedFindsUnusedImports(t *testing.T) {
	c := New(map[string][]string{"react": {"useState"}, "hitokoma": {"usePageData"}})
	src := `
		import x from "https://example.com/x.js";
		import { useState } from "react";
		import type { Schema } from "zod";
		import { type Thing } from "yup";
		import "./side-effect.css";
		import {
		  a,
		  b,
		} from "lodash";
		const shown = ` + "`\nimport widget from \"sample-package\";\n`" + `;
		export default function Page() { return <pre>{shown}{String(useState)}</pre>; }`
	got := c.Unallowed(src)
	want := []string{"https://example.com/x.js", "./side-effect.css", "lodash"}
	if !slices.Equal(got, want) {
		t.Errorf("Unallowed = %q, want %q", got, want)
	}
	if got := c.Unallowed(`import { useState } from "react"; export default () => null;`); len(got) != 0 {
		t.Errorf("an allowed import isn't listed: %q", got)
	}
}
