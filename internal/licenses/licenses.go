// Package licenses carries the licences of everything the hitokoma program is made of,
// as their own texts, so they travel with every copy of it: `hitokoma licenses` prints
// them.
package licenses

import (
	_ "embed"
	"io"
	"io/fs"
	"sort"

	"github.com/hitokoma-dev/hitokoma/internal/kit"
	"github.com/hitokoma-dev/hitokoma/internal/ui"
)

// goModules is written by `make notices` (internal/licenses/gen).
//
//go:embed go.txt
var goModules string

const own = `Hitokoma is licensed under the Apache License, Version 2.0:
https://www.apache.org/licenses/LICENSE-2.0

It is distributed on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND.
Its source, with the licence's full text, is at https://github.com/hitokoma-dev/Hitokoma

What follows are the licences of the software and fonts it carries.
`

// Write prints Hitokoma's licence and those of everything it carries: the Go modules it
// links, what the page kit bundles, and the fonts of the hub's own screens.
func Write(w io.Writer) error {
	parts := []string{own, "\n", goModules}
	if text, err := kit.Licences(); err == nil {
		parts = append(parts, "\n\n", text)
	}
	fonts, err := fs.Glob(ui.Static(), "fonts/LICENSE-*.txt")
	if err != nil {
		return err
	}
	sort.Strings(fonts)
	for _, name := range fonts {
		text, err := fs.ReadFile(ui.Static(), name)
		if err != nil {
			return err
		}
		parts = append(parts, "\n\n", rule, "\nA font of the hub's own screens: ", name, "\n", rule, "\n\n", string(text))
	}
	for _, p := range parts {
		if _, err := io.WriteString(w, p); err != nil {
			return err
		}
	}
	return nil
}

const rule = "=============================================================================="
