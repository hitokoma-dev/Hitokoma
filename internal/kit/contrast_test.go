package kit

import (
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"testing"
)

var (
	// The tokens every style shares, and each accent's own: ":root[data-style] {" and
	// ':root[data-style][data-accent="teal"] {', up to the block's closing brace.
	tokenBlock = regexp.MustCompile(`(?s):root\[data-style\](?:\[data-accent="(\w+)"\])? \{(.*?)\n\}`)
	pair       = regexp.MustCompile(`--([a-z0-9-]+): light-dark\(#([0-9a-f]{6}), #([0-9a-f]{6})\);`)
	ground     = regexp.MustCompile(`--(?:background|card): light-dark\(#([0-9a-f]{6}), #([0-9a-f]{6})\);`)
)

func rgb(hex string) [3]float64 {
	var c [3]float64
	for i := range 3 {
		n, _ := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
		c[i] = float64(n) / 255
	}
	return c
}

// contrast is WCAG 2's contrast ratio of two colours.
func contrast(a, b [3]float64) float64 {
	lum := func(c [3]float64) float64 {
		lin := func(v float64) float64 {
			if v <= 0.04045 {
				return v / 12.92
			}
			return math.Pow((v+0.055)/1.055, 2.4)
		}
		return 0.2126*lin(c[0]) + 0.7152*lin(c[1]) + 0.0722*lin(c[2])
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Every accent reads in light and in dark, on every ground a style sets (--background and
// --card): its text colour, --emphasis, at 4.5:1, and the marks, --chart-1 to --chart-5,
// at 3:1. So do the state colours, --positive, --warning and --negative, which Status
// dots, Meter fills and a Breakdown's toned parts draw as marks.
func TestAccentsAreReadable(t *testing.T) {
	k, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	css, err := fs.ReadFile(k.files, k.styles)
	if err != nil {
		t.Fatal(err)
	}
	var grounds [][2]string
	for _, m := range ground.FindAllStringSubmatch(string(css), -1) {
		grounds = append(grounds, [2]string{m[1], m[2]})
	}
	if len(grounds) < 3 {
		t.Fatalf("found %d grounds in the styles", len(grounds))
	}
	accents := map[string]bool{}
	states := map[string]bool{}
	for _, b := range tokenBlock.FindAllStringSubmatch(string(css), -1) {
		accent := b[1]
		if accent == "" {
			accent = "blue"
		}
		accents[accent] = true
		found := 0
		for _, m := range pair.FindAllStringSubmatch(b[2], -1) {
			name, light, dark := m[1], m[2], m[3]
			least := 0.0
			switch name {
			case "emphasis":
				least = 4.5
			case "chart-1", "chart-2", "chart-3", "chart-4", "chart-5":
				least = 3
			case "positive", "warning", "negative":
				least = 3
				states[name] = true
			default:
				continue
			}
			if !states[name] {
				found++
			}
			for _, g := range grounds {
				for i, c := range [2]string{light, dark} {
					if r := contrast(rgb(c), rgb(g[i])); r < least {
						t.Errorf("%s: --%s #%s on #%s is %.2f:1, under %.1f:1", accent, name, c, g[i], r, least)
					}
				}
			}
		}
		if found != 6 {
			t.Errorf("%s sets %d of --emphasis and --chart-1 to --chart-5", accent, found)
		}
	}
	if len(states) != 3 {
		t.Errorf("the styles set %d of --positive, --warning and --negative", len(states))
	}
	for _, a := range []string{"blue", "violet", "teal", "amber", "magenta"} {
		if !accents[a] {
			t.Errorf("the styles have no %s accent", a)
		}
	}
}
