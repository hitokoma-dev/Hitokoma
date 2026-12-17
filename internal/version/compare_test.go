package version

import "testing"

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.4.1", "0.4.0", true}, {"0.4.0", "0.4.1", false}, {"0.10.0", "0.9.9", true}, {"1.0.0", "0.99.0", true},
		{"0.4.1", "0.4.1", false}, {"v0.4.1", "0.4.0", true},
		{"0.4.1", "0.4.1-rc.1", true}, {"0.4.1-rc.1", "0.4.1", false}, {"0.4.1-rc.1", "0.4.0", true}, {"0.4.1-rc.2", "0.4.1-rc.1", false},
		{"dev", "0.4.0", false}, {"0.4.0", "dev", false}, {"0.4", "0.3.0", false}, {"", "0.3.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) is %t", c.a, c.b, got)
		}
	}
}
