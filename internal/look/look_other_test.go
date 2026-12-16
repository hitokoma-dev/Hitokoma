//go:build !linux

package look

import (
	"strings"
	"testing"
)

// Off Linux, the preview refuses until its network block has been shown to hold there.
func TestThePreviewRunsOnLinuxForNow(t *testing.T) {
	if err := New().Ready(); err == nil || !strings.Contains(err.Error(), "Linux") {
		t.Errorf("got %v", err)
	}
}
