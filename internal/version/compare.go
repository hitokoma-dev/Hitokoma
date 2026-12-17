package version

import (
	"math"
	"regexp"
	"strconv"
)

// ordered is a version with a place among the others: a release, or a test of one.
var ordered = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-rc\.(\d+))?$`)

// Newer says whether version a is newer than b, as 0.4.1 is than 0.4.1-rc.1. A build from a
// checkout, dev or v0.4.0-4-g47aa84b, is neither newer nor older than anything.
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

// parse is a version's three numbers, and its test's, which a release is past.
func parse(v string) (parts [4]int, ok bool) {
	found := ordered.FindStringSubmatch(v)
	if found == nil {
		return parts, false
	}
	for i, n := range found[1:] {
		if n == "" {
			parts[i] = math.MaxInt
			continue
		}
		var err error
		if parts[i], err = strconv.Atoi(n); err != nil {
			return parts, false
		}
	}
	return parts, true
}
