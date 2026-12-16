package pages_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
)

func TestApplyEdits(t *testing.T) {
	src := "line one\n  indented two\nthree\nthree\n"
	cases := map[string]struct {
		edits []pages.Edit
		want  string // the result, or the error's text when wantErr
		err   bool
	}{
		"applied together, matched in the original": {
			edits: []pages.Edit{{Old: "line one", New: "first"}, {Old: "indented two", New: "second"}},
			want:  "first\n  second\nthree\nthree\n",
		},
		"later edits don't see earlier ones": {
			edits: []pages.Edit{{Old: "line one", New: "indented two"}, {Old: "indented two", New: "x"}},
			want:  "indented two\n  x\nthree\nthree\n",
		},
		"empty new deletes": {
			edits: []pages.Edit{{Old: "line one\n", New: ""}},
			want:  "  indented two\nthree\nthree\n",
		},
		"CRLF from the client": {
			edits: []pages.Edit{{Old: "line one\r\n  indented two", New: "a\r\nb"}},
			want:  "a\nb\nthree\nthree\n",
		},
		"no match": {
			edits: []pages.Edit{{Old: "line four", New: "x"}},
			want:  "edit 1: its old text isn't in revision 3's source", err: true,
		},
		"no match, but the first line is there with other spaces": {
			edits: []pages.Edit{{Old: "\tindented   two\nfour", New: "x"}},
			want:  "its first line looks like line 2: copy from there exactly", err: true,
		},
		"several matches": {
			edits: []pages.Edit{{Old: "line one", New: "a"}, {Old: "three", New: "x"}},
			want:  "edit 2: its old text appears 2 times (lines 3, 4)", err: true,
		},
		"an empty old": {
			edits: []pages.Edit{{Old: "", New: "x"}},
			want:  "edit 1: old is empty", err: true,
		},
		"overlapping edits": {
			edits: []pages.Edit{{Old: "line one\n  indented", New: "a"}, {Old: "one\n", New: "b"}},
			want:  "edits 1 and 2 overlap", err: true,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := pages.ApplyEdits(src, tc.edits, 3)
			if tc.err {
				var ie *pages.InputError
				if !errors.As(err, &ie) || !strings.Contains(ie.Msg, tc.want) {
					t.Errorf("want an input error containing %q, got %v", tc.want, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}

	// Edits sent out of order, side by side, after text outside ASCII.
	if got, err := pages.ApplyEdits("日本 ab cd", []pages.Edit{{Old: "cd", New: "D"}, {Old: "ab ", New: "B"}}, 1); err != nil || got != "日本 BD" {
		t.Errorf("adjacent edits in reverse order: %q, %v", got, err)
	}
	// "aa" appears twice in "aaa", so it's ambiguous.
	if _, err := pages.ApplyEdits("aaa", []pages.Edit{{Old: "aa", New: "b"}}, 1); err == nil ||
		!strings.Contains(err.Error(), "appears 2 times") {
		t.Errorf("overlapping matches: %v", err)
	}
	// A source written with CRLF keeps it, and edits must match it exactly.
	if got, err := pages.ApplyEdits("a\r\nb", []pages.Edit{{Old: "a\r\nb", New: "c\r\nd"}}, 1); err != nil || got != "c\r\nd" {
		t.Errorf("a CRLF source: %q, %v", got, err)
	}
	many := make([]pages.Edit, pages.MaxEdits+1)
	if _, err := pages.ApplyEdits(src, many, 1); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("too many edits: %v", err)
	}
}
