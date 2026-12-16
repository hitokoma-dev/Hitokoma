package pages

import (
	"testing"
	"time"
)

// ShortenHolds makes a collected message wait again after d instead of HoldFor, for the
// rest of the test.
func ShortenHolds(t *testing.T, d time.Duration) {
	old := holdFor
	holdFor = d
	t.Cleanup(func() { holdFor = old })
}
