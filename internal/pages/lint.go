package pages

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// Headlines: the guide asks for under MaxHeadline characters, and Lint warns only past
// LongHeadline, so a headline a few characters over isn't sent back for a rewrite.
const (
	MaxHeadline  = 90
	LongHeadline = 120
)

// Lint returns what a reader would notice about a page's layout, one line each, worded so a
// model can fix it. Warnings never block: a page with them is stored like any other.
//
// It reads the compiled module, not the TSX: esbuild drops comments, TypeScript types and
// unused imports, so an import there means the page uses the name. Every check stays
// quiet on the guide's examples (internal/mcp/guide_test.go).
func Lint(v store.Layout) []string {
	code := stripComments(v.CompiledJS)
	imports := importsOf(code)
	literals := literalsOf(code)
	fields, known := schemaFields(v.DataSchema)

	var out []string
	// An app is used, not read: it may need no data from the agent, and its headline is the
	// state of play the page works out, not one the agent writes. A freeform page has a
	// look of its own: the house look's checks (headline, blocks, colours set by hand)
	// aren't for it, and it may need no data either.
	app := v.Style == "app"
	freeform := v.Style == "freeform"
	readsData := imports.uses(code, "hitokoma", "usePageData")
	if !readsData && !app && !freeform {
		out = append(out, "The page never calls usePageData, so the data the agent's code sends won't show: "+
			"read it with usePageData and render it.")
	}
	usesBlocks := imports.from("hitokoma/blocks")
	noHeadline := false // already reported, so not listed again as unread
	switch {
	case app, freeform:
	case known && !slices.Contains(fields, "headline"):
		out = append(out, "data_schema has no headline. A page opens with its conclusion: add a required "+
			"headline string to the data and render it with Headline from hitokoma/blocks.")
	case usesBlocks && !imports.uses(code, "hitokoma/blocks", "Headline"):
		out = append(out, "The page doesn't render Headline. A page opens with its conclusion: render "+
			"data.headline with Headline from hitokoma/blocks.")
		noHeadline = true
	}
	if h, ok := sampleHeadline(v.SampleData); ok && !freeform {
		if n := utf8.RuneCountInString(h); n > LongHeadline {
			out = append(out, fmt.Sprintf("The sample's headline is %d characters, too long to read at a "+
				"glance: keep it under %d, about 12 words, with the detail in Headline's lead.", n, MaxHeadline))
		}
		if strings.EqualFold(strings.TrimSpace(h), strings.TrimSpace(v.Title)) {
			out = append(out, "The sample's headline repeats the title. Make it this run's conclusion, with a "+
				`number in it, such as "4 incidents are open and 1 is critical".`)
		}
	}
	if !usesBlocks && !freeform {
		out = append(out, "The page uses nothing from hitokoma/blocks, so it won't take its style: build it "+
			"from Page, Headline, Section and the other blocks in page_guide.")
	}
	if found := handSet(code, literals); len(found) > 0 && !freeform {
		out = append(out, fmt.Sprintf("Colours or sizes set by hand (%s) break dark mode and the style: "+
			"use the blocks, Status tones and the theme names in page_guide, such as "+
			"text-muted-foreground and var(--chart-1).", strings.Join(found, ", ")))
	}
	calls, called := network(code)
	if len(calls) > 0 {
		out = append(out, fmt.Sprintf("The page calls %s, which the sealed frame blocks: a page reaches nothing, "+
			"so the call fails in the reader's browser. Put what it would fetch in the page's data (in data_schema "+
			"and sample_data, sent by the agent's code), or remove the call.", strings.Join(calls, ", ")))
	}
	// Refused at create and update (prepare); a page stored before that still says why it
	// fails to open.
	if found := storage(code); len(found) > 0 {
		out = append(out, fmt.Sprintf("The page uses %s, which a sealed page doesn't have: the code fails as it "+
			"opens. Keep what the owner does on the page with usePageState from \"hitokoma\" instead: it survives "+
			"a reload and shows in their other tabs.", strings.Join(found, " and ")))
	}
	// Monitors and reports watch numbers; one that only lists them misses what the reader
	// would see at a glance. Briefs (one big figure), records, decisions and apps differ.
	if (v.Style == "monitor" || v.Style == "report") && usesBlocks && showsFigures(code, imports) &&
		!draws(code, imports) {
		out = append(out, "The page shows its numbers only as figures and tables. Draw the ones that fit "+
			"(see \"Show numbers as shapes\" in page_guide): a Meter for a count of a total, such as 2 of 5 "+
			"rolled back, a Breakdown for parts of a whole, RankedBars for the worst few, a spark or Trend "+
			"for a history. A drawing takes the place of the figures it repeats. Leave it if none fits.")
	}
	if found := drawnTwice(code, imports); found != "" {
		out = append(out, fmt.Sprintf("A spark and a Trend both draw %s. Keep the Trend, where the history is "+
			"the evidence, and drop the spark (see \"Say each thing once\" in page_guide). Leave it if they "+
			"draw different series.", found))
	}
	if found := sampleWords(literals); len(found) > 0 {
		out = append(out, fmt.Sprintf("The page's own words call its data a sample (%s). The hub marks the "+
			"sample itself and drops the mark when real data arrives, but words in the code stay on every "+
			"push: remove them. While the page shows its sample, say so in your reply to the owner instead. "+
			"Leave it if the word means something else here.", strings.Join(found, ", ")))
	}
	if found := addresses(literals, called); len(found) > 0 {
		out = append(out, fmt.Sprintf("Links written in the page's code (%s) open only if the data happens "+
			"to carry the same address. Put each address in the data as a whole https value, in "+
			"data_schema and sample_data, and read it from there, or remove the link.", strings.Join(found, ", ")))
	}
	if readsData && known && !readsGenerically(code, imports) {
		var unread []string
		for _, f := range fields {
			// esbuild writes names outside ASCII as escapes, so they can't be found as written.
			if !isASCII(f) {
				continue
			}
			if !mentions(code, f) && (f != "headline" || !noHeadline) {
				unread = append(unread, f)
			}
		}
		if len(unread) > 0 {
			shown := unread[:min(len(unread), 5)]
			more := ""
			if len(unread) > 5 {
				more = fmt.Sprintf(" and %d more", len(unread)-5)
			}
			out = append(out, fmt.Sprintf("The page never reads %s%s from its data. Show them, or drop them "+
				"from data_schema if the page doesn't need them.", strings.Join(shown, ", "), more))
		}
	}
	return out
}

var (
	// esbuild keeps only a few comments: the file's name, legal comments and pure
	// annotations. Comments can't hide in strings here: this runs on esbuild's output.
	lineComment  = regexp.MustCompile(`(?m)^[ \t]*//.*$`)
	blockComment = regexp.MustCompile(`(?s)/\*(?:!|\*|\s*@__PURE__|[^*]*@(?:license|preserve)).*?\*/`)
	// literalRe finds string and template literals. A template keeps its ${…} parts,
	// which is fine for the checks below.
	literalRe = regexp.MustCompile("\"(?:[^\"\\\\\\n]|\\\\.)*\"|'(?:[^'\\\\\\n]|\\\\.)*'|`(?:[^`\\\\]|\\\\.)*`")
	importRe  = regexp.MustCompile(`import\s*(?:(\w+)\s*,\s*)?(?:\{([^}]*)\}|\*\s*as\s+(\w+))?\s*from\s*"([^"]+)"`)
)

// literal is a string or template literal in the module, whether it's a JSX child's text
// (words shown on the page, not a link or a style), and whether it's what a string method
// looks for, such as the prefix in url.replace("https://github.com/", ""): text, not a
// link's destination.
type literal struct {
	text    string
	shown   bool
	pattern bool
}

var (
	childText = regexp.MustCompile(`children:\s*$`)
	// searchArg and replaceArg find what a string method looks for. replace takes a second
	// argument; with one, it's location.replace(address), which goes to the address.
	searchArg  = regexp.MustCompile(`\.(?:startsWith|endsWith|includes|indexOf|lastIndexOf|split)\(\s*$`)
	replaceArg = regexp.MustCompile(`\.(?:replace|replaceAll)\(\s*$`)
	nextArg    = regexp.MustCompile(`^\s*,`)
)

func literalsOf(code string) []literal {
	var out []literal
	for _, at := range literalRe.FindAllStringIndex(code, -1) {
		before := code[max(0, at[0]-40):at[0]]
		pattern := searchArg.MatchString(before) || replaceArg.MatchString(before) && nextArg.MatchString(code[at[1]:])
		out = append(out, literal{code[at[0]:at[1]], childText.MatchString(before), pattern})
	}
	return out
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// readsGenerically reports whether the page reads its data without naming the fields:
// Object.keys(data), {...data} or data[key]. Then an unnamed field may still be shown.
func readsGenerically(code string, im imports) bool {
	local := im["hitokoma"]["usePageData"]
	if local == "" {
		local = "usePageData"
	}
	vars := regexp.MustCompile(`(\w+)\s*=\s*(?:\w+\.)?`+regexp.QuoteMeta(local)+`\(`).FindAllStringSubmatch(code, -1)
	for _, m := range vars {
		v := regexp.QuoteMeta(m[1])
		if regexp.MustCompile(`Object\.\w+\(\s*` + v + `\b|\.\.\.` + v + `\b|\b` + v + `\[`).MatchString(code) {
			return true
		}
	}
	return false
}

func stripComments(js string) string {
	return lineComment.ReplaceAllString(blockComment.ReplaceAllString(js, ""), "")
}

// imports maps each module a page imports to the names it imports from it. A namespace
// import (import * as b) is kept under "*" with its local name.
type imports map[string]map[string]string

func importsOf(code string) imports {
	im := imports{}
	for _, m := range importRe.FindAllStringSubmatch(code, -1) {
		names := im[m[4]]
		if names == nil {
			names = map[string]string{}
			im[m[4]] = names
		}
		if m[1] != "" {
			names["default"] = m[1]
		}
		for part := range strings.SplitSeq(m[2], ",") {
			name, local, _ := strings.Cut(strings.TrimSpace(part), " as ")
			if name = strings.TrimSpace(name); name != "" {
				names[name] = strings.TrimSpace(local)
			}
		}
		if m[3] != "" {
			names["*"] = m[3]
		}
	}
	return im
}

func (im imports) from(module string) bool { return len(im[module]) > 0 }

// uses reports whether the page uses name from module: imported by name (esbuild keeps
// only used imports), or through a namespace import, as b.Headline or destructured.
func (im imports) uses(code, module, name string) bool {
	names := im[module]
	if _, ok := names[name]; ok {
		return true
	}
	_, ok := names["*"]
	return ok && mentions(code, name)
}

// schemaFields returns the top-level properties of a data schema, sorted, and whether the
// schema lists them there. One built from $ref or allOf doesn't, so its fields are unknown.
// Item fields are left out: blocks read them inside the kit, where the page's code doesn't
// name them.
func schemaFields(raw json.RawMessage) ([]string, bool) {
	var sch struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(raw, &sch) != nil || sch.Properties == nil {
		return nil, false
	}
	fields := make([]string, 0, len(sch.Properties))
	for f := range sch.Properties {
		fields = append(fields, f)
	}
	slices.Sort(fields)
	return fields, true
}

func sampleHeadline(raw json.RawMessage) (string, bool) {
	var s struct {
		Headline *string `json:"headline"`
	}
	if json.Unmarshal(raw, &s) != nil || s.Headline == nil {
		return "", false
	}
	return *s.Headline, true
}

// mentions reports whether the module names a field: as a property (data.owner), a
// destructured name, or a string ("owner" in a column's key).
func mentions(code, field string) bool {
	re, err := regexp.Compile(`(?:^|[^\w$])` + regexp.QuoteMeta(field) + `(?:[^\w$]|$)`)
	return err == nil && re.MatchString(code)
}

var (
	hexColour   = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	colourFunc  = regexp.MustCompile(`\b(?:rgba?|hsla?|oklch|oklab|lab|lch|hwb)\(`)
	borderHex   = regexp.MustCompile(`\b(?:solid|dashed|dotted)\s+#[0-9a-fA-F]{3,8}\b`)
	paletteHues = `slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose`
	paletteRe   = regexp.MustCompile(`^(?:[\w-]+:)*!?(?:text|bg|border|border-[trblxy]|fill|stroke|from|via|to|ring|outline|decoration|divide|accent|caret|placeholder|shadow)-` +
		`(?:(?:` + paletteHues + `)-\d{2,3}|white|black|\[(?:#|rgb|hsl|oklch)[^\]]*\])(?:/\d+)?$`)
	textSizeRe   = regexp.MustCompile(`^(?:[\w-]+:)*!?text-\[\d*\.?\d+(?:px|rem|em|pt)\]$`)
	namedColour  = regexp.MustCompile(`\b(?:fill|stroke|color|background|backgroundColor|borderColor|stopColor)\s*:\s*"(red|green|blue|white|black|gray|grey|orange|yellow|purple|pink)"`)
	inlineTypeRe = regexp.MustCompile(`\bstyle\s*:\s*\{[^{}]*\b(fontSize|fontFamily)\s*:`)
	// Recharts' own default colours: the kit's CSS replaces them, so they do no harm.
	rechartsDefaults = []string{"#8884d8", "#3182bd"}
)

// ticketLike is "#123" or "#2041": a ticket or issue number more often than a colour.
var ticketLike = regexp.MustCompile(`^#\d{3,4}$`)

// handSet finds colours and type sizes a page sets itself, up to three. Text shown on the
// page isn't checked.
func handSet(code string, literals []literal) []string {
	var found []string
	add := func(s string) {
		if len(found) < 3 && !slices.Contains(found, s) {
			found = append(found, s)
		}
	}
	for _, lit := range literals {
		if lit.shown {
			continue
		}
		body := lit.text[1 : len(lit.text)-1]
		switch {
		case hexColour.MatchString(body) && !ticketLike.MatchString(body):
			if !slices.Contains(rechartsDefaults, strings.ToLower(body)) {
				add(body)
			}
			continue
		case colourFunc.MatchString(body):
			if len(body) <= 40 {
				add(body) // hsl(var(--border)) says what to fix; Graphite's tokens aren't HSL
			} else {
				add(colourFunc.FindString(body) + "…)")
			}
			continue
		case borderHex.MatchString(body):
			add(borderHex.FindString(body))
			continue
		}
		for _, tok := range strings.FieldsFunc(body, func(r rune) bool {
			return r == ' ' || r == '\t' || r == '\n' || r == '"' || r == '\'' || r == '`' || r == '{' || r == '}' || r == '$'
		}) {
			if paletteRe.MatchString(tok) || textSizeRe.MatchString(tok) {
				add(tok)
			}
		}
	}
	for _, m := range namedColour.FindAllStringSubmatch(code, -1) {
		add(m[1])
	}
	for _, m := range inlineTypeRe.FindAllStringSubmatch(code, -1) {
		add(m[1])
	}
	return found
}

// networkRe finds a call that would reach the network, once the module's literals are
// blanked out: fetch(…), navigator.sendBeacon(…), new WebSocket(…) and the like.
var networkRe = regexp.MustCompile(`(?:^|[^\w$])(fetch|sendBeacon|XMLHttpRequest|WebSocket|EventSource)\s*\(`)

// network finds the calls a page makes to reach the network, which the sealed frame
// blocks, and the literals written as their first argument: an address there is no link,
// so it isn't reported as one. Words in strings ("fetch() the data") aren't calls.
func network(code string) (calls []string, args map[string]bool) {
	blank := literalRe.ReplaceAllStringFunc(code, func(l string) string {
		return l[:1] + strings.Repeat(" ", len(l)-2) + l[len(l)-1:]
	})
	args = map[string]bool{}
	for _, m := range networkRe.FindAllStringSubmatchIndex(blank, -1) {
		if name := blank[m[2]:m[3]]; !slices.Contains(calls, name) {
			calls = append(calls, name)
		}
		rest := strings.TrimLeft(code[m[1]:], " \t\n")
		if at := literalRe.FindStringIndex(rest); at != nil && at[0] == 0 {
			args[rest[:at[1]]] = true
		}
	}
	return calls, args
}

// drawingRe and tableRe find elements in the compiled module, as jsx("svg", …) or
// createElement("svg", …): an svg, progress or meter element draws; a table lists.
var (
	drawingRe = regexp.MustCompile(`\(\s*"(?:svg|progress|meter)"\s*,`)
	tableRe   = regexp.MustCompile(`\(\s*"table"\s*,`)
)

// showsFigures reports whether the page shows numbers as figures or a table.
func showsFigures(code string, im imports) bool {
	for _, name := range []string{"Stats", "BigNumber", "DataTable"} {
		if im.uses(code, "hitokoma/blocks", name) {
			return true
		}
	}
	return im.from("@/components/ui/table") || im.from("@tanstack/react-table") ||
		tableRe.MatchString(code)
}

// draws reports whether the page draws its numbers: a block that draws, a spark on a
// figure, a map, a Recharts chart, its own SVG or a progress bar.
func draws(code string, im imports) bool {
	for _, name := range []string{"Meter", "Breakdown", "RankedBars", "Trend", "Schedule", "Sparkline"} {
		if im.uses(code, "hitokoma/blocks", name) {
			return true
		}
	}
	return len(sparkStarts(code)) > 0 || im.from("hitokoma/map") || im.from("recharts") || drawingRe.MatchString(code)
}

var (
	// sparkProp finds a spark given to a figure, not the word in a label: spark: followed
	// by what it draws, or the shorthand { spark } that esbuild writes for spark={spark}.
	sparkProp = regexp.MustCompile(`[{,]\s*(spark)\s*(?:(:)\s*|[,}])`)
	// unpacking is the start of a line that unpacks names from an object so far, as in
	// const { spark } = data: a name being set, not a prop being given.
	unpacking = regexp.MustCompile(`\b(?:const|let|var)\s*\{[^}]*$`)
	// pathAt reads what an expression draws: a path such as data.daily, and an opening
	// bracket when the path ends in a method (data.daily.map(…)).
	pathAt = regexp.MustCompile(`^([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*)\s*(\()?`)
	// dataProp finds a Trend's data prop, written either way, as sparkProp does a spark.
	dataProp = regexp.MustCompile(`(?:^|[{,\s])(data)\s*(?:(:)\s*|[,}])`)
)

// sparkStarts returns where each spark's expression starts in the module: after spark:,
// or at the name spark itself in the shorthand.
func sparkStarts(code string) []int {
	var starts []int
	for _, at := range sparkProp.FindAllStringSubmatchIndex(code, -1) {
		line := code[strings.LastIndexByte(code[:at[0]], '\n')+1 : at[0]+1]
		if unpacking.MatchString(line) {
			continue
		}
		if at[4] >= 0 {
			starts = append(starts, at[1])
		} else {
			starts = append(starts, at[2])
		}
	}
	return starts
}

// lastSet returns where the value starts in the last statement in code that sets name,
// as const name = … or as a later name in one (const a = …, name = …), or -1.
func lastSet(code, name string) int {
	set := regexp.MustCompile(`(?:\b(?:const|let|var)\s+|,\s*)` + regexp.QuoteMeta(name) + `\s*=\s*`)
	all := set.FindAllStringIndex(code, -1)
	for k := len(all) - 1; k >= 0; k-- {
		// name == x and name => x don't set it.
		if end := all[k][1]; end < len(code) && code[end] != '=' && code[end] != '>' {
			return end
		}
	}
	return -1
}

// drawnFrom is the rows a path draws, given the path and whether a bracket follows it:
// data.daily.map( and data.daily.slice( both draw data.daily.
func drawnFrom(m []string) string {
	if m[1] != "" {
		if i := strings.LastIndex(m[0], "."); i > 0 {
			return m[0][:i]
		}
	}
	return m[0]
}

var (
	// mapField finds the measure a mapped spark draws, returned as it is:
	// .map((d) => d.current) draws current.
	mapField = regexp.MustCompile(`^\.map\(\s*\(?\s*([A-Za-z_$][\w$]*)\s*\)?\s*=>\s*([A-Za-z_$][\w$]*)\.([A-Za-z_$][\w$]*)\s*\)`)
	// trendField finds the measures a Trend draws: y: "failures", or a series' key.
	trendField = regexp.MustCompile(`(?:^|[{,\s])(?:y|key)\s*:\s*"([A-Za-z_$][\w$]*)"`)
)

// spark is what a spark draws: its rows, and the measure it picks from them when that can
// be read. A computed one, such as .map((r) => r.errors / r.requests), draws a measure of
// its own, which no Trend draws.
type spark struct {
	rows, field string
	computed    bool
}

// sparkAt reads what the expression at i draws: data.daily.map((d) => d.n) draws n from
// data.daily. Its rows are "" when it isn't a path, such as a list written out. name is
// the expression when it's a bare name, which a const may set.
func sparkAt(code string, i int) (sp spark, name string) {
	m := pathAt.FindStringSubmatch(code[i:])
	if m == nil {
		return spark{}, ""
	}
	sp.rows = drawnFrom(m[1:])
	// The expression: up to the end of its line, where esbuild ends a prop or a const.
	expr := code[i:min(len(code), i+200)]
	if j := strings.IndexByte(expr, '\n'); j >= 0 {
		expr = expr[:j]
	}
	if j := strings.Index(expr, ".map("); j >= 0 {
		if f := mapField.FindStringSubmatch(expr[j:]); f != nil && f[1] == f[2] {
			sp.field = f[3]
		} else {
			sp.computed = true
		}
	}
	if m[2] == "" && !strings.Contains(m[1], ".") {
		name = m[1]
	}
	return sp, name
}

// drawnTwice says what a spark and a Trend both draw, such as "current from data.daily",
// or returns "". The guide draws a series once: a spark when its history is a footnote, a
// Trend when it's the evidence. Two measures of the same rows (errors in a spark, latency
// in the Trend) aren't the same series; when either measure can't be read, the rows decide.
func drawnTwice(code string, im imports) string {
	if !im.uses(code, "hitokoma/blocks", "Trend") {
		return ""
	}
	var sparks []spark
	for _, start := range sparkStarts(code) {
		sp, name := sparkAt(code, start)
		// One step back: a spark drawn from a name set before it, as in
		// const spark = data.daily.map(…), draws what that sets.
		if name != "" {
			if set := lastSet(code[:start], name); set >= 0 {
				sp, _ = sparkAt(code, set)
			}
		}
		if sp.rows != "" && !sp.computed {
			sparks = append(sparks, sp)
		}
	}
	if len(sparks) == 0 {
		return ""
	}
	local := im["hitokoma/blocks"]["Trend"]
	if local == "" {
		local = "Trend"
	}
	// Braces inside strings don't count when finding the end of the Trend's props. The blanked
	// copy keeps every offset, so the props' strings are read from the code itself.
	blank := literalRe.ReplaceAllStringFunc(code, func(l string) string {
		return l[:1] + strings.Repeat(" ", len(l)-2) + l[len(l)-1:]
	})
	trend := regexp.MustCompile(`\(\s*(?:[\w$]+\.)?` + regexp.QuoteMeta(local) + `\s*,\s*\{`)
	for _, at := range trend.FindAllStringIndex(blank, -1) {
		props := at[1] - 1
		end := closing(blank, props)
		d := dataProp.FindStringSubmatchIndex(blank[props:end])
		if d == nil {
			continue
		}
		start := props + d[1] // after data:
		if d[4] < 0 {
			start = props + d[2] // the shorthand { data }: the name data itself
		}
		m := pathAt.FindStringSubmatch(code[start:])
		if m == nil {
			continue
		}
		rows := drawnFrom(m[1:])
		fields := map[string]bool{}
		for _, f := range trendField.FindAllStringSubmatch(code[props:end], -1) {
			fields[f[1]] = true
		}
		for _, sp := range sparks {
			if sp.rows != rows {
				continue
			}
			switch {
			case sp.field != "" && fields[sp.field]:
				return sp.field + " from " + rows
			case sp.field == "" || len(fields) == 0:
				return rows
			}
		}
	}
	return ""
}

// closing returns the index just after the brace that closes the one at open, or the end
// of s when it's never closed.
func closing(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

var (
	// sampleRe finds words that call a page's data a sample or made up. The hub marks the
	// sample itself; the page's own words would stay after real data arrives.
	sampleRe = regexp.MustCompile(`(?i)\b(?:samples?|illustrative|invented|made-up|demo data|not actual|not real data)\b`)
	// notSample is a sample in another sense: a survey's sample size, an audio sample rate.
	notSample = regexp.MustCompile(`(?i)\bsample (?:sizes?|rates?)\b`)
	// templateCode is a template literal's ${…}: code, not words on the page.
	templateCode = regexp.MustCompile(`\$\{[^}]*\}`)
)

// sampleWords finds up to two of the page's own texts that call its data a sample. Props
// such as lead and caption are words on the page too, so every literal is read.
func sampleWords(literals []literal) []string {
	var found []string
	for _, lit := range literals {
		body := lit.text[1 : len(lit.text)-1]
		words := notSample.ReplaceAllString(templateCode.ReplaceAllString(body, " "), " ")
		if !sampleRe.MatchString(words) {
			continue
		}
		if i := strings.Index(body, "${"); i > 0 {
			body = body[:i] + "…"
		}
		if r := []rune(body); len(r) > 40 {
			body = strings.TrimRight(string(r[:40]), " ") + "…"
		}
		if q := strconv.Quote(body); !slices.Contains(found, q) {
			found = append(found, q)
		}
		if len(found) == 2 {
			break
		}
	}
	return found
}

// storageRe finds the browser's own storage, used outside the module's literals: the name
// alone or on window, globalThis or self, and not a property of something else
// (data.localStorage) or an object's key ({ localStorage: … }, checked in storage).
var storageRe = regexp.MustCompile(`(?:^|[^\w$.]|\b(?:window|globalThis|self)\.)(localStorage|sessionStorage|indexedDB)\b`)

// storage finds the browser storage a page uses, which a sealed frame has none of.
func storage(code string) []string {
	blank := literalRe.ReplaceAllStringFunc(code, func(l string) string {
		return l[:1] + strings.Repeat(" ", len(l)-2) + l[len(l)-1:]
	})
	var found []string
	for _, m := range storageRe.FindAllStringSubmatchIndex(blank, -1) {
		name := blank[m[2]:m[3]]
		if strings.HasPrefix(strings.TrimLeft(blank[m[1]:], " \t\n"), ":") {
			continue // a key in an object literal
		}
		if !slices.Contains(found, name) {
			found = append(found, name)
		}
	}
	return found
}

// addresses finds string literals that are a link's destination written into the code:
// they start with the address. Prose that mentions one, an address shown as text, a
// prefix a string method looks for, and an address a network call is given (skip) aren't
// counted.
func addresses(literals []literal, skip map[string]bool) []string {
	var found []string
	for _, lit := range literals {
		if lit.shown || lit.pattern || skip[lit.text] {
			continue
		}
		body := lit.text[1 : len(lit.text)-1]
		if strings.HasPrefix(body, "https://") || strings.HasPrefix(body, "http://") {
			if i := strings.Index(body, "${"); i > 0 {
				body = body[:i] + "…"
			}
			if len(found) < 3 && !slices.Contains(found, body) {
				found = append(found, body)
			}
		}
	}
	return found
}
