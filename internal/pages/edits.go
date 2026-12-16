package pages

import (
	"fmt"
	"slices"
	"strings"
)

// MaxEdits caps the exact replacements in one edit of a page.
const MaxEdits = 50

// Edit replaces one exact piece of a page's source.
type Edit struct {
	Old string
	New string
}

// ApplyEdits applies edits to source, all together or not at all. Every Old is matched in
// source itself, not in the result of earlier edits, so line numbers in errors are the
// ones the model read. Each must appear exactly once, and no two may overlap. revision
// names the source in errors.
func ApplyEdits(source string, edits []Edit, revision int) (string, error) {
	if len(edits) > MaxEdits {
		return "", inputErr("send at most %d edits; for a larger change, send the whole source", MaxEdits)
	}
	edits = slices.Clone(edits)
	type span struct{ at, end, edit int }
	spans := make([]span, 0, len(edits))
	for i, e := range edits {
		n := i + 1
		// A source written without \r gets edits in the same form, whatever line endings
		// the model's client sent.
		if !strings.Contains(source, "\r") {
			e.Old = strings.ReplaceAll(e.Old, "\r\n", "\n")
			e.New = strings.ReplaceAll(e.New, "\r\n", "\n")
			edits[i] = e
		}
		if e.Old == "" {
			return "", inputErr("edit %d: old is empty; copy the text to replace from get_page's source", n)
		}
		at := positions(source, e.Old)
		switch len(at) {
		case 0:
			msg := fmt.Sprintf("edit %d: its old text isn't in revision %d's source. Copy it exactly "+
				"from get_page's source, spaces and line breaks included", n, revision)
			if line := looseLine(source, e.Old); line > 0 {
				msg += fmt.Sprintf("; its first line looks like line %d: copy from there exactly", line)
			}
			return "", &InputError{Msg: msg}
		case 1:
			spans = append(spans, span{at[0], at[0] + len(e.Old), i})
		default:
			lines := make([]string, 0, len(at))
			for _, p := range at[:min(len(at), 5)] {
				lines = append(lines, fmt.Sprint(lineOf(source, p)))
			}
			return "", inputErr("edit %d: its old text appears %d times (lines %s); include a line "+
				"around it so it matches once", n, len(at), strings.Join(lines, ", "))
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return a.at - b.at })
	for i := 1; i < len(spans); i++ {
		if spans[i].at < spans[i-1].end {
			a, b := min(spans[i-1].edit, spans[i].edit)+1, max(spans[i-1].edit, spans[i].edit)+1
			return "", inputErr("edits %d and %d overlap; combine them into one edit", a, b)
		}
	}
	var b strings.Builder
	last := 0
	for _, s := range spans {
		b.WriteString(source[last:s.at])
		b.WriteString(edits[s.edit].New)
		last = s.end
	}
	b.WriteString(source[last:])
	return b.String(), nil
}

// positions returns where old starts in s, overlapping matches included: "aa" appears
// twice in "aaa".
func positions(s, old string) []int {
	var at []int
	for i := 0; ; {
		j := strings.Index(s[i:], old)
		if j < 0 {
			return at
		}
		at = append(at, i+j)
		i += j + 1
	}
}

// lineOf is the 1-based line of byte offset p in s.
func lineOf(s string, p int) int { return strings.Count(s[:p], "\n") + 1 }

// looseLine finds the line matching old's first non-blank line once spaces are ignored,
// when exactly one does: where the model most likely copied from. 0 when there's none.
func looseLine(source, old string) int {
	first := ""
	for l := range strings.SplitSeq(old, "\n") {
		if f := strings.Join(strings.Fields(l), ""); f != "" {
			first = f
			break
		}
	}
	if first == "" {
		return 0
	}
	found := 0
	for i, l := range strings.Split(source, "\n") {
		if strings.Join(strings.Fields(l), "") == first {
			if found > 0 {
				return 0
			}
			found = i + 1
		}
	}
	return found
}
