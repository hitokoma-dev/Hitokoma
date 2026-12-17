package version

import (
	"strconv"
	"strings"
)

// Newer says whether version a is newer than b: by their numbers, and a release over its own
// test versions, 0.4.1 over 0.4.1-rc.1. Versions without an order, such as a build from a
// checkout or two tests of one release, are neither newer nor older.
func Newer(a, b string) bool {
	x, okA := parse(a)
	y, okB := parse(b)
	if !okA || !okB {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// parse is a version's three numbers, and 1 for a release or 0 for a test version.
func parse(v string) (parts [4]int, ok bool) {
	numbers, _, test := strings.Cut(strings.TrimPrefix(v, "v"), "-")
	fields := strings.Split(numbers, ".")
	if len(fields) != 3 {
		return parts, false
	}
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || n < 0 {
			return parts, false
		}
		parts[i] = n
	}
	if !test {
		parts[3] = 1
	}
	return parts, true
}
