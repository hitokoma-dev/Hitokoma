package ui

import (
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"testing"
)

// Every pair of text and ground the hub's screens use, by the names in static/hub.css.
// Add a pair here when a screen puts text on a new ground.
var pairs = [][2]string{
	{"ink", "ground"}, {"ink", "surface"}, {"ink", "paper-50"}, {"ink", "paper-100"}, {"ink", "warn"},
	{"ink", "violet-wash"},
	{"paper-500", "ground"}, {"paper-500", "surface"}, {"paper-500", "paper-50"}, {"paper-500", "paper-100"},
	{"paper-500", "violet-wash"},
	{"white", "magenta"}, {"on-ink", "ink"},
	{"error", "ground"}, {"error", "surface"}, {"error", "paper-50"},
}

// Lines that separate a control from its ground, or from its own fill, need 3:1: a key's
// line on its hover fill, and the magenta line of Ask held open around the surface.
var lines = [][2]string{
	{"paper-300", "ground"}, {"paper-300", "surface"}, {"paper-300", "paper-50"},
	{"paper-300", "paper-100"}, {"magenta", "surface"},
}

// A colour token is light-dark(#light, #dark), or one #colour for both.
var token = regexp.MustCompile(`--color-([a-z0-9-]+):\s*(?:light-dark\(#([0-9a-fA-F]{6}),\s*#([0-9a-fA-F]{6})\)|#([0-9a-fA-F]{6}));`)

// tokens reads hub.css's colours for one scheme: 0 for light, 1 for dark.
func tokens(t *testing.T, scheme int) map[string][3]float64 {
	t.Helper()
	css, err := fs.ReadFile(Static(), "hub.css")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][3]float64{}
	for _, m := range token.FindAllStringSubmatch(string(css), -1) {
		hex := m[4]
		if hex == "" {
			hex = m[2+scheme]
		}
		var rgb [3]float64
		for i := range 3 {
			n, _ := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
			rgb[i] = float64(n) / 255
		}
		out[m[1]] = rgb
	}
	return out
}

// luminance and contrast follow WCAG 2.
func luminance(c [3]float64) float64 {
	lin := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c[0]) + 0.7152*lin(c[1]) + 0.0722*lin(c[2])
}

func contrast(a, b [3]float64) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestTextIsReadableOnItsGround(t *testing.T) {
	for scheme, name := range []string{"light", "dark"} {
		tok := tokens(t, scheme)
		check := func(list [][2]string, least float64) {
			for _, p := range list {
				fg, okF := tok[p[0]]
				bg, okB := tok[p[1]]
				if !okF || !okB {
					t.Errorf("hub.css has no --color-%s or --color-%s", p[0], p[1])
					continue
				}
				if c := contrast(fg, bg); c < least {
					t.Errorf("in %s, %s on %s is %.2f:1, under %.1f:1", name, p[0], p[1], c, least)
				}
			}
		}
		check(pairs, 4.5)
		check(lines, 3)
	}
}

// Every colour the screens use has a value the test can read, light and dark: a colour
// written another way would slip past the checks above.
func TestEveryColourIsAToken(t *testing.T) {
	css, err := fs.ReadFile(Static(), "hub.css")
	if err != nil {
		t.Fatal(err)
	}
	declared := regexp.MustCompile(`--color-([a-z0-9-]+):`).FindAllStringSubmatch(string(css), -1)
	read := tokens(t, 0)
	for _, m := range declared {
		if _, ok := read[m[1]]; !ok {
			t.Errorf("--color-%s isn't light-dark(#light, #dark) or one #colour", m[1])
		}
	}
}
