package hitokoma

import (
	"os"
	"strings"
	"testing"
)

// The steps in each app are written twice: in the skill's connect.md, which an assistant
// follows offline from the copy setup installed, and in docs/cloud.md, for a person. Both
// say the same between their app-steps markers.
func TestTheAppStepsAreTheSameInBothGuides(t *testing.T) {
	steps := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path) //nolint:gosec // one of the two paths below, in this repository
		if err != nil {
			t.Fatal(err)
		}
		_, after, ok := strings.Cut(string(b), "<!-- app-steps -->")
		block, _, closed := strings.Cut(after, "<!-- /app-steps -->")
		if !ok || !closed || strings.TrimSpace(block) == "" {
			t.Fatalf("%s has no app-steps block", path)
		}
		return block
	}
	if a, b := steps("SKILLS/hitokoma/references/connect.md"), steps("docs/cloud.md"); a != b {
		t.Errorf("the app steps differ; make them the same.\nconnect.md:\n%s\ndocs/cloud.md:\n%s", a, b)
	}
}
